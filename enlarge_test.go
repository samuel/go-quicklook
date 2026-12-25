package quicklook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"testing"

	"samuelks.com/quicklook/internal/settings"
)

func TestEnlargeFactor(t *testing.T) {
	for _, tc := range []struct {
		choice Enlarge
		w, h   int
		want   int
	}{
		{EnlargeOff, 16, 16, 1},
		{EnlargeAuto, 16, 16, 12}, // 192 is the first multiple of at least 180
		{EnlargeAuto, 1, 1, 180},
		{EnlargeAuto, 180, 90, 2},
		{EnlargeAuto, 100, 10, 4},
		{EnlargeAuto, 320, 200, 1},
		{EnlargeAuto, 360, 10, 1},
		{Enlarge4x, 320, 200, 4},
		{Enlarge8x, 320, 200, 4},
		{Enlarge4x, 640, 480, 2},
		{Enlarge2x, 2000, 100, 1},
		{Enlarge2x, 16, 16, 12},
	} {
		if got := tc.choice.factor(image.Rect(5, 5, 5+tc.w, 5+tc.h)); got != tc.want {
			t.Errorf("%s of %dx%d = %d, want %d", tc.choice, tc.w, tc.h, got, tc.want)
		}
	}
}

func TestEnlarge(t *testing.T) {
	fill := func(set func(x, y int, c color.Color)) {
		for y := range 8 {
			for x := range 8 {
				set(x, y, color.NRGBA{R: uint8(x * 30), G: uint8(y * 30), A: uint8(100 + x*y)})
			}
		}
	}
	bounds, part := image.Rect(0, 0, 8, 8), image.Rect(2, 3, 7, 6)
	nrgba, rgba := image.NewNRGBA(bounds), image.NewRGBA(bounds)
	paletted := image.NewPaletted(bounds, color.Palette{color.Black, color.White, color.Transparent})
	fill(nrgba.Set)
	fill(rgba.Set)
	fill(func(x, y int, _ color.Color) { paletted.SetColorIndex(x, y, uint8((x+y)%3)) })
	for _, m := range []image.Image{nrgba.SubImage(part), rgba.SubImage(part), paletted.SubImage(part)} {
		got := enlarge(m, 3)
		if want := image.Rect(0, 0, 15, 9); got.Bounds() != want {
			t.Fatalf("%T: bounds = %v, want %v", m, got.Bounds(), want)
		}
		for y := range 9 {
			for x := range 15 {
				r1, g1, b1, a1 := got.At(x, y).RGBA()
				r2, g2, b2, a2 := m.At(part.Min.X+x/3, part.Min.Y+y/3).RGBA()
				if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
					t.Fatalf("%T: pixel (%d, %d) = %v", m, x, y, got.At(x, y))
				}
			}
		}
	}
}

func TestEnlargeSetting(t *testing.T) {
	path := writeFile(t, "a", nil)
	r := previewOnly(func(context.Context, *Request) (Preview, error) {
		return &ImagePreview{Title: "title", Image: image.NewGray(image.Rect(0, 0, 64, 32))}, nil
	})
	check := func(name string, want int) {
		t.Helper()
		p, err := r.preview(t.Context(), &Request{Path: path, ContentType: testType})
		if err != nil {
			t.Fatal(err)
		}
		if ip := p.(*ImagePreview); ip.Image.Bounds().Dx() != want || ip.Title != "title" {
			t.Errorf("%s: got %v %q, want a width of %d", name, ip.Image.Bounds(), ip.Title, want)
		}
	}
	check("no setting", 64)
	r.enlargeImages(EnlargeAuto)
	check("default", 384)
	var chosen map[string]string
	var loadErr error
	r.loadSettings = func() (map[string]string, error) { return chosen, loadErr }
	check("nothing chosen", 384)
	chosen = map[string]string{"enlarge": "8x"}
	check("8x", 512)
	chosen = map[string]string{"enlarge": "off"}
	check("off", 64)
	chosen = map[string]string{"enlarge": "bad"}
	check("invalid", 384)
	chosen, loadErr = nil, errors.New("test")
	check("error", 384)

	var out bytes.Buffer
	if err := renderCommand(t.Context(), r, []string{"-settings"}, &out); err != nil {
		t.Fatal(err)
	}
	var list []settings.Setting
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list) != 1 || list[0].Default != "auto" {
		t.Errorf("got %s, %v", &out, err)
	}
}

func TestInvalidSettings(t *testing.T) {
	for name, fn := range map[string]func(*registry){
		"default":   func(r *registry) { r.enlargeImages("3x") },
		"duplicate": func(r *registry) { r.enlargeImages(EnlargeOff); r.enlargeImages(EnlargeOff) },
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
