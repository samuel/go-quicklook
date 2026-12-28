package quicklook

import (
	"image"
	"strconv"
	"strings"

	"samuelks.com/quicklook/internal/settings"
)

// Enlarge is how previews enlarge small images. They repeat whole pixels, so edges stay sharp.
type Enlarge string

const (
	// EnlargeOff doesn't change images. Quick Look stretches and blurs the ones that are smaller than its
	// smallest window.
	EnlargeOff Enlarge = "off"
	// EnlargeAuto enlarges images only as much as needed to fill Quick Look's smallest window.
	EnlargeAuto Enlarge = "auto"
	// The others enlarge images by a factor, or less if the result would be larger than 1280x960. Images that are
	// still smaller than the smallest window are enlarged like EnlargeAuto.
	Enlarge2x Enlarge = "2x"
	Enlarge4x Enlarge = "4x"
	Enlarge8x Enlarge = "8x"
)

const enlargeSetting = "enlarge"

// EnlargeImages lets the user choose how previews enlarge small images, in the app's window or with "goql settings".
// It applies to every [ImagePreview], but not to thumbnails or files opened in the app, which can zoom. It's meant for formats with pixel art, since photos
// would look blocky. Call it before [Main].
func EnlargeImages(initial Enlarge) {
	defaultRegistry.enlargeImages(initial)
}

func (r *registry) enlargeImages(initial Enlarge) {
	r.addSetting(settings.Setting{
		Name:        enlargeSetting,
		Description: "Enlarge small images in Quick Look",
		Default:     string(initial),
		Values: []string{
			string(EnlargeOff), string(EnlargeAuto), string(Enlarge2x), string(Enlarge4x), string(Enlarge8x),
		},
	})
}

const (
	// The size of an image in Quick Look's smallest window. It stretches an image that's smaller in both
	// directions.
	minWindowWidth, minWindowHeight = 360, 180
	// The largest result of enlarging an image by a chosen factor.
	maxEnlargedWidth, maxEnlargedHeight = 1280, 960
)

// factor returns how much to enlarge an image.
func (e Enlarge) factor(b image.Rectangle) int {
	if e == EnlargeOff || e == "" {
		return 1
	}
	auto := min(ceilDiv(minWindowWidth, b.Dx()), ceilDiv(minWindowHeight, b.Dy()))
	chosen, err := strconv.Atoi(strings.TrimSuffix(string(e), "x"))
	if err != nil {
		return auto
	}
	return max(auto, min(chosen, maxEnlargedWidth/b.Dx(), maxEnlargedHeight/b.Dy()))
}

// enlarge repeats each pixel n times in both directions.
func enlarge(m image.Image, n int) image.Image {
	if n <= 1 {
		return m
	}
	src := shimImage(m)
	rect := image.Rect(0, 0, src.Width*n, src.Height*n)
	stride := rect.Dx() * 4
	pix := make([]byte, 0, stride*rect.Dy())
	for y := range src.Height {
		start := len(pix)
		row := src.Pix[y*src.Stride:][:src.Width*4]
		for ; len(row) != 0; row = row[4:] {
			for range n {
				pix = append(pix, row[:4]...)
			}
		}
		for range n - 1 {
			pix = append(pix, pix[start:start+stride]...)
		}
	}
	if src.Premultiplied {
		return &image.RGBA{Pix: pix, Stride: stride, Rect: rect}
	}
	return &image.NRGBA{Pix: pix, Stride: stride, Rect: rect}
}
