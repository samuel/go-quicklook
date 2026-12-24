package quicklook

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"os"
	"path/filepath"
)

// ImageHandler returns a handler for an image format. The title of the preview shows the size and
// color type of the image.
//
// decodeConfig is used to reject images that are too large before decoding them. If it's nil then
// the size is only checked after decoding.
func ImageHandler(
	decode func(io.Reader) (image.Image, error),
	decodeConfig func(io.Reader) (image.Config, error),
) Handler {
	load := func(ctx context.Context, path string) (_ image.Image, err error) {
		limits := limitsFromContext(ctx)
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close() //nolint:errcheck // nothing is written
		if decodeConfig != nil {
			cfg, err := decodeConfig(f)
			if err != nil {
				return nil, fmt.Errorf("decoding image config: %w", err)
			}
			if err := CheckImageSize(ctx, cfg.Width, cfg.Height); err != nil {
				return nil, err
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return nil, err
			}
		}
		m, err := decode(f)
		if err != nil {
			return nil, fmt.Errorf("decoding image: %w", err)
		}
		if err := validateImage(m); err != nil {
			return nil, err
		}
		if err := limits.checkPixels(m.Bounds().Dx(), m.Bounds().Dy()); err != nil {
			return nil, err
		}
		return m, nil
	}
	return Handler{
		Preview: func(ctx context.Context, req *Request) (Preview, error) {
			m, err := load(ctx, req.Path)
			if err != nil {
				return nil, err
			}
			return &ImagePreview{Title: imageTitle(m, req.Path), Image: m}, nil
		},
		Thumbnail: func(ctx context.Context, req *ThumbnailRequest) (image.Image, error) {
			return load(ctx, req.Path)
		},
	}
}

func imageTitle(m image.Image, path string) string {
	title := fmt.Sprintf("%d×%d", m.Bounds().Dx(), m.Bounds().Dy())
	if c := colorType(m); c != "" {
		title += " • " + c
	}
	return title + " • " + filepath.Base(path)
}

func colorType(m image.Image) string {
	if p, ok := m.(*image.Paletted); ok {
		return fmt.Sprintf("%d Color", len(p.Palette))
	}
	switch m.ColorModel() {
	case color.RGBAModel, color.NRGBAModel, color.RGBA64Model, color.NRGBA64Model:
		return "RGB"
	case color.GrayModel, color.Gray16Model:
		return "Gray"
	case color.YCbCrModel, color.NYCbCrAModel:
		return "YCbCr"
	case color.CMYKModel:
		return "CMYK"
	}
	return ""
}

// factorForSize returns the largest factor to reduce an image by that leaves it at least as large
// as it will be drawn to fit in the maximum size.
func factorForSize(b image.Rectangle, maxWidth, maxHeight int) int {
	return max(1, b.Dx()/maxWidth, b.Dy()/maxHeight)
}

// factorForPixels returns the smallest factor to reduce an image by to be within a number of
// pixels.
func factorForPixels(b image.Rectangle, pixels int64) int {
	n := 1
	for int64(ceilDiv(b.Dx(), n)) > pixels/int64(ceilDiv(b.Dy(), n)) {
		n++
	}
	return n
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }

// reduce shrinks an image by averaging blocks of n by n pixels. It converts one row at a time to
// avoid a full size copy.
func reduce(m image.Image, n int) image.Image {
	if n <= 1 {
		return m
	}
	b := m.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, ceilDiv(b.Dx(), n), ceilDiv(b.Dy(), n)))
	row := image.NewRGBA(image.Rect(0, 0, b.Dx(), 1))
	sums := make([]uint64, dst.Rect.Dx()*4)
	for dy := range dst.Rect.Dy() {
		clear(sums)
		rows := min(n, b.Dy()-dy*n)
		for y := range rows {
			draw.Draw(row, row.Rect, m, image.Pt(b.Min.X, b.Min.Y+dy*n+y), draw.Src)
			for dx := range dst.Rect.Dx() {
				var r, g, bl, a uint64
				block := row.Pix[dx*n*4 : min((dx+1)*n, b.Dx())*4]
				for ; len(block) >= 4; block = block[4:] {
					r += uint64(block[0])
					g += uint64(block[1])
					bl += uint64(block[2])
					a += uint64(block[3])
				}
				s := sums[dx*4 : dx*4+4]
				s[0] += r
				s[1] += g
				s[2] += bl
				s[3] += a
			}
		}
		out := dst.Pix[dy*dst.Stride:]
		for dx := range dst.Rect.Dx() {
			count := uint64(rows * min(n, b.Dx()-dx*n))
			for c := range 4 {
				out[dx*4+c] = uint8((sums[dx*4+c] + count/2) / count)
			}
		}
	}
	return dst
}
