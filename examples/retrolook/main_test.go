package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"samuelks.com/quicklook"
)

var update = flag.Bool("update", false, "update golden files")

// typeForFile returns the content type that the manifest declares for a file.
func typeForFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("quicklook.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Types []struct {
			ID         string
			Extensions []string
		}
	}
	if err := json.Unmarshal(b, &manifest); err != nil {
		t.Fatal(err)
	}
	for _, typ := range manifest.Types {
		if slices.Contains(typ.Extensions, strings.TrimPrefix(filepath.Ext(name), ".")) {
			return typ.ID
		}
	}
	t.Fatalf("no type for %s", name)
	return ""
}

func TestSamples(t *testing.T) {
	for name, title := range map[string]string{
		"image.pcx":      "64×48 • 16 Color • image.pcx",
		"image.psp":      "80×80 • 128 Color • image.psp",
		"image.pspimage": "80×80 • 128 Color • image.pspimage",
		"image.mac":      "576×720 • 2 Color • image.mac",
		"image.ans":      "Test Image • image.ans • Example",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", name)
			contentType := typeForFile(t, name)
			p, err := quicklook.Render(t.Context(), path, contentType)
			if err != nil {
				t.Fatal(err)
			}
			ip := p.(*quicklook.ImagePreview)
			if ip.Title != title {
				t.Errorf("title = %q, want %q", ip.Title, title)
			}
			checkGolden(t, ip.Image, path+".png")
			if _, err := quicklook.RenderThumbnail(t.Context(), path, contentType, 64, 64); err != nil {
				t.Errorf("thumbnail: %v", err)
			}
		})
	}
}

func checkGolden(t *testing.T, got image.Image, path string) {
	t.Helper()
	if *update {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(png.Encode(f, got), f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // read-only
	want, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	gb, wb := got.Bounds(), want.Bounds()
	if gb.Size() != wb.Size() {
		t.Fatalf("size = %v, want %v", gb.Size(), wb.Size())
	}
	for y := range gb.Dy() {
		for x := range gb.Dx() {
			g := color.NRGBAModel.Convert(got.At(gb.Min.X+x, gb.Min.Y+y))
			w := color.NRGBAModel.Convert(want.At(wb.Min.X+x, wb.Min.Y+y))
			if g != w {
				t.Fatalf("pixel (%d, %d) = %v, want %v", x, y, g, w)
			}
		}
	}
}

func renderText(t *testing.T, text string) (quicklook.Preview, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.ans")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return quicklook.Render(t.Context(), path, typeForFile(t, path))
}

func TestANSITooLarge(t *testing.T) {
	for name, text := range map[string]string{
		"cells":       strings.Repeat("\x1b[65535B", 1000) + "x",
		"pixels":      "\x1b[60000;1Hx" + strings.Repeat("y", 79),
		"line breaks": strings.Repeat("\n", 300_000) + "x",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := renderText(t, text); !errors.Is(err, quicklook.ErrTooLarge) {
				t.Errorf("got %v", err)
			}
		})
	}
	if _, err := renderText(t, "\x1b[0m"); err == nil {
		t.Error("expected an error for a file without text")
	}
	for name, text := range map[string]string{
		"moving up and down": strings.Repeat("\x1b[500B\x1b[500A", 1000) + "x",
		"saved position":     "\x1b[s" + strings.Repeat("\x1b[65535B", 10) + "\x1b[ux",
	} {
		if _, err := renderText(t, text); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestANSICanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := renderANSI(ctx, "testdata/image.ans"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}
