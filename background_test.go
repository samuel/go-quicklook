package quicklook

import (
	"context"
	"image"
	"image/color"
	"slices"
	"testing"
)

func TestBackground(t *testing.T) {
	// The image has a transparent, translucent, and opaque pixel, repeated in both directions.
	bounds := image.Rect(5, 7, 5+30, 7+30)
	colors := []color.NRGBA{{R: 255}, {R: 255, A: 51}, {R: 255, A: 255}}
	nrgba, rgba := image.NewNRGBA(bounds), image.NewRGBA(bounds)
	paletted := image.NewPaletted(bounds, color.Palette{colors[0], colors[1], colors[2]})
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			i := (x + y) % 3
			nrgba.SetNRGBA(x, y, colors[i])
			rgba.Set(x, y, colors[i])
			paletted.SetColorIndex(x, y, uint8(i))
		}
	}
	original := slices.Clone(nrgba.Pix)
	for _, b := range []Background{BackgroundWhite, BackgroundBlack, BackgroundCheckerboard} {
		for _, m := range []image.Image{nrgba, rgba, paletted} {
			got := b.draw(m)
			if got.Bounds() != image.Rect(0, 0, 30, 30) {
				t.Fatalf("%s: bounds = %v", b, got.Bounds())
			}
			for y := range 30 {
				for x := range 30 {
					level := map[Background]int{BackgroundWhite: 255, BackgroundCheckerboard: 255}[b]
					if b == BackgroundCheckerboard && (x/8+y/8)%2 == 1 {
						level = 204
					}
					a := int(colors[(x+5+y+7)%3].A)
					want := [4]int{(255*a + level*(255-a)) / 255, level * (255 - a) / 255, level * (255 - a) / 255, 255}
					c := got.At(x, y).(color.RGBA)
					for i, v := range [4]uint8{c.R, c.G, c.B, c.A} {
						if d := int(v) - want[i]; d < -1 || d > 1 {
							t.Fatalf("%s behind %T: pixel (%d, %d) = %v, want %v", b, m, x, y, c, want)
						}
					}
				}
			}
		}
	}
	if !slices.Equal(nrgba.Pix, original) {
		t.Error("the image was modified")
	}
	if m := image.Image(nrgba); BackgroundNone.draw(m) != m {
		t.Error("none changed the image")
	}
	if m := image.Image(image.NewGray(bounds)); BackgroundBlack.draw(m) != m {
		t.Error("an opaque image was copied")
	}
}

func TestCheckerSize(t *testing.T) {
	for _, tc := range []struct{ w, h, want int }{{1, 1, 8}, {640, 480, 8}, {100, 4000, 50}} {
		if got := checkerSize(tc.w, tc.h); got != tc.want {
			t.Errorf("%dx%d: got %d, want %d", tc.w, tc.h, got, tc.want)
		}
	}
}

func TestBackgroundSetting(t *testing.T) {
	path := writeFile(t, "a", nil)
	r := previewOnly(func(context.Context, *Request) (Preview, error) {
		return &ImagePreview{Image: image.NewNRGBA(image.Rect(0, 0, 100, 100))}, nil
	})
	r.enlargeImages(EnlargeAuto)
	r.imageBackground(BackgroundCheckerboard)
	at := func(ctx context.Context, x, y int) color.Color {
		t.Helper()
		p, err := r.preview(ctx, &Request{Path: path, ContentType: testType})
		if err != nil {
			t.Fatal(err)
		}
		m := p.(*ImagePreview).Image
		if m.Bounds().Dx() != 200 {
			t.Fatalf("bounds = %v", m.Bounds())
		}
		return color.RGBAModel.Convert(m.At(x, y))
	}
	// The squares aren't enlarged with the image.
	if first, second := at(t.Context(), 7, 0), at(t.Context(), 8, 0); first != checkerColors[0] || second != checkerColors[1] {
		t.Errorf("default: got %v and %v", first, second)
	}
	for value, want := range map[Background]color.RGBA{BackgroundNone: {}, BackgroundBlack: {A: 255}} {
		if got := at(r.mustChoose(t.Context(), "background", string(value)), 0, 0); got != want {
			t.Errorf("%s: got %v, want %v", value, got, want)
		}
	}
}
