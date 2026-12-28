package quicklook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"samuelks.com/quicklook/internal/settings"
)

func TestSettings(t *testing.T) {
	path := writeFile(t, "a", nil)
	r := newRegistry()
	palette := r.choice("palette", "Palette", "VGA", []string{"VGA", "Amiga"})
	grid := r.switchSetting("grid", "Show a grid", true)
	var chosen map[string]string
	loads := 0
	r.loadSettings = func() (map[string]string, error) {
		loads++
		return chosen, nil
	}
	describe := func(ctx context.Context) string {
		s := palette.Value(ctx)
		if grid.Value(ctx) {
			s += " grid"
		}
		return s
	}
	var thumbnail string
	r.handle(testType, Handler{
		Preview: func(ctx context.Context, _ *Request) (Preview, error) {
			return &DataPreview{ContentType: TypePlainText, Data: []byte(describe(ctx))}, nil
		},
		Thumbnail: func(ctx context.Context, _ *ThumbnailRequest) (image.Image, error) {
			thumbnail = describe(ctx)
			return image.NewGray(image.Rect(0, 0, 1, 1)), nil
		},
	})
	req := Request{Path: path, ContentType: testType}
	check := func(name string, ctx context.Context, want string) {
		t.Helper()
		p, err := r.preview(ctx, &req)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(p.(*DataPreview).Data); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}

	check("default", t.Context(), "VGA grid")
	if loads != 1 {
		t.Errorf("loaded the settings %d times", loads)
	}
	chosen = map[string]string{"palette": "Amiga", "grid": "off"}
	check("chosen", t.Context(), "Amiga")
	check("replaced", palette.With(t.Context(), "VGA"), "VGA")
	check("both replaced", grid.With(palette.With(t.Context(), "VGA"), true), "VGA grid")
	check("replaced twice", palette.With(palette.With(t.Context(), "VGA"), "Amiga"), "Amiga")
	if len(chosen) != 2 || chosen["palette"] != "Amiga" {
		t.Errorf("With changed the loaded values: %v", chosen)
	}
	chosen = map[string]string{"palette": "amiga", "grid": "true"}
	check("invalid", t.Context(), "VGA grid")

	chosen = map[string]string{"palette": "Amiga", "grid": "off"}
	if _, err := r.thumbnail(palette.With(t.Context(), "Amiga"), &ThumbnailRequest{Request: req, MaxWidth: 1, MaxHeight: 1}); err != nil {
		t.Fatal(err)
	}
	if thumbnail != "VGA grid" {
		t.Errorf("a thumbnail got %q instead of the defaults", thumbnail)
	}

	t.Run("command", func(t *testing.T) {
		var out bytes.Buffer
		if err := renderCommand(t.Context(), r, []string{"-settings"}, &out); err != nil {
			t.Fatal(err)
		}
		var list []settings.Setting
		if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list) != 2 || list[0].Switch || !list[1].Switch {
			t.Errorf("got %s, %v", &out, err)
		}

		file := filepath.Join(t.TempDir(), "out")
		args := []string{"-type", testType, "-o", file}
		if err := renderCommand(t.Context(), r, append(args, "-set", "palette=VGA", "-set", "grid=on", path), &out); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != "VGA grid" {
			t.Errorf("got %q, %v", b, err)
		}
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"-set", "palette=CGA"}, "use VGA, Amiga"},
			{[]string{"-set", "palette"}, "use VGA, Amiga"},
			{[]string{"-set", "other=VGA"}, `no setting named "other"`},
			{[]string{"-set", "palette=VGA", "-thumbnail", "16"}, "only change previews"},
		} {
			err := renderCommand(t.Context(), r, append(append(args, tc.args...), path), &out)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v: got %v, want %q", tc.args, err, tc.want)
			}
		}
	})
}

func TestInvalidSettings(t *testing.T) {
	for name, fn := range map[string]func(*registry){
		"enlarge default":    func(r *registry) { r.enlargeImages("3x") },
		"enlarge twice":      func(r *registry) { r.enlargeImages(EnlargeOff); r.enlargeImages(EnlargeOff) },
		"name of another":    func(r *registry) { r.enlargeImages(EnlargeOff); r.switchSetting("enlarge", "Enlarge", true) },
		"background default": func(r *registry) { r.imageBackground("red") },
		"empty name":         func(r *registry) { r.switchSetting("", "Grid", true) },
		"name like a flag":   func(r *registry) { r.switchSetting("-grid", "Grid", true) },
		"name with a space":  func(r *registry) { r.switchSetting("a grid", "Grid", true) },
		"empty description":  func(r *registry) { r.switchSetting("grid", "", true) },
		"default":            func(r *registry) { r.choice("a", "A", "z", []string{"x", "y"}) },
		"one value":          func(r *registry) { r.choice("a", "A", "x", []string{"x"}) },
		"empty value":        func(r *registry) { r.choice("a", "A", "x", []string{"x", ""}) },
		"repeated value":     func(r *registry) { r.choice("a", "A", "x", []string{"x", "y", "x"}) },
		"value with a line":  func(r *registry) { r.choice("a", "A", "x", []string{"x", "y\nz"}) },
		"value not in UTF-8": func(r *registry) { r.choice("a", "A", "x", []string{"x", "\xff"}) },
		"With another value": func(r *registry) { r.choice("a", "A", "x", []string{"x", "y"}).With(t.Context(), "z") },
		"value with spaces":  func(r *registry) { r.choice("a", "A", "x", []string{"x", " y"}) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			fn(newRegistry())
		})
	}
}

func TestOpenSettings(t *testing.T) {
	path := writeFile(t, "a", nil)
	r := newRegistry()
	r.enlargeImages(EnlargeAuto)
	r.imageBackground(BackgroundWhite)
	width := r.choice("width", "Width", "4", []string{"2", "4"})
	r.switchSetting("unused", "Unused", false)
	r.loadSettings = func() (map[string]string, error) { return map[string]string{"background": "black"}, nil }
	r.handle("opaque", Handler{Preview: func(context.Context, *Request) (Preview, error) {
		return &ImagePreview{Image: image.NewGray(image.Rect(0, 0, 3, 3))}, nil
	}})
	r.handle("transparent", Handler{Preview: func(ctx context.Context, _ *Request) (Preview, error) {
		n, err := strconv.Atoi(width.Value(ctx))
		return &ImagePreview{Image: image.NewRGBA(image.Rect(0, 0, n, 1))}, err
	}})
	r.handle("error", Handler{Preview: func(ctx context.Context, _ *Request) (Preview, error) {
		return nil, errors.New("width " + width.Value(ctx))
	}})
	for _, tc := range []struct {
		contentType string
		chosen      map[string]string
		want        string // the size of the image or the error, and the settings
	}{
		{"opaque", nil, "3"},
		{"transparent", nil, "4 width=4 background=black"},
		{"transparent", map[string]string{"width": "2"}, "2 width=2 background=black"},
		{"transparent", map[string]string{"background": "none"}, "4 width=4 background=none"},
		{"error", map[string]string{"width": "2"}, "width 2 width=2"},
	} {
		reply, used, err := app{registry: r}.Open(tc.contentType, path, tc.chosen)
		var got string
		if err != nil {
			got = err.Error()
		} else {
			got = strconv.Itoa(reply.Image.Width)
		}
		for _, s := range slices.Backward(used) {
			got += " " + s.Name + "=" + s.Value
		}
		if got != tc.want {
			t.Errorf("%s with %v: got %q, want %q", tc.contentType, tc.chosen, got, tc.want)
		}
	}
}
