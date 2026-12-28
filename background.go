package quicklook

import (
	"image"
	"image/color"
	"image/draw"

	"samuelks.com/quicklook/internal/settings"
)

// Background is what previews show behind the transparent parts of images.
type Background string

const (
	// BackgroundNone keeps images transparent. Quick Look's window shows through, which is light or dark
	// depending on the appearance of macOS.
	BackgroundNone         Background = "none"
	BackgroundWhite        Background = "white"
	BackgroundBlack        Background = "black"
	BackgroundCheckerboard Background = "checkerboard"
)

const backgroundSetting = "background"

// ImageBackground lets the user choose what previews show behind the transparent parts of images, in the app's window
// or with "goql settings". It applies to every [ImagePreview], but not to thumbnails. It's only useful for formats
// that support transparency. Call it before [Main].
func ImageBackground(initial Background) {
	defaultRegistry.imageBackground(initial)
}

func (r *registry) imageBackground(initial Background) {
	r.addSetting(settings.Setting{
		Name:        backgroundSetting,
		Description: "Image background",
		Default:     string(initial),
		Values: []string{
			string(BackgroundNone), string(BackgroundWhite), string(BackgroundBlack), string(BackgroundCheckerboard),
		},
	})
}

var checkerColors = [2]color.RGBA{{R: 255, G: 255, B: 255, A: 255}, {R: 204, G: 204, B: 204, A: 255}}

// checkerSize returns the size of the squares of a checkerboard. Quick Look shrinks large images to fit the screen,
// so their squares are larger.
func checkerSize(width, height int) int { return max(8, max(width, height)/80) }

func opaque(m image.Image) bool {
	o, ok := m.(interface{ Opaque() bool })
	return ok && o.Opaque()
}

// draw returns the image in front of the background. It doesn't modify the image.
func (b Background) draw(m image.Image) image.Image {
	if b == BackgroundNone || b == "" {
		return m
	}
	if opaque(m) {
		return m
	}
	bounds := m.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	switch b {
	case BackgroundWhite:
		draw.Draw(dst, dst.Rect, image.White, image.Point{}, draw.Src)
	case BackgroundBlack:
		draw.Draw(dst, dst.Rect, image.Black, image.Point{}, draw.Src)
	case BackgroundCheckerboard:
		size := checkerSize(dst.Rect.Dx(), dst.Rect.Dy())
		for y := 0; y < dst.Rect.Dy(); y += size {
			for x := 0; x < dst.Rect.Dx(); x += size {
				c := checkerColors[(x/size+y/size)%2]
				draw.Draw(dst, image.Rect(x, y, x+size, y+size), image.NewUniform(c), image.Point{}, draw.Src)
			}
		}
	}
	draw.Draw(dst, dst.Rect, m, bounds.Min, draw.Over)
	return dst
}
