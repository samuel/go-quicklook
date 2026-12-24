package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"

	"samuelks.com/ansi"
	"samuelks.com/quicklook"
)

const maxANSIFileSize = 16 << 20

func previewANSI(ctx context.Context, req *quicklook.Request) (quicklook.Preview, error) {
	img, sauce, err := renderANSI(ctx, req.Path)
	if err != nil {
		return nil, err
	}
	return &quicklook.ImagePreview{Title: ansiTitle(sauce, req.Path), Image: img}, nil
}

// thumbnailANSI shows the top of the image because many are too tall to recognize when they're
// scaled to fit.
func thumbnailANSI(ctx context.Context, req *quicklook.ThumbnailRequest) (image.Image, error) {
	img, _, err := renderANSI(ctx, req.Path)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	b.Max.Y = min(b.Max.Y, b.Min.Y+b.Dx())
	return img.SubImage(b), nil
}

func ansiTitle(sauce *ansi.SAUCE, path string) string {
	parts := []string{filepath.Base(path)}
	if sauce != nil {
		if sauce.Title != "" {
			parts = append([]string{sauce.Title}, parts...)
		}
		if sauce.Author != "" {
			parts = append(parts, sauce.Author)
		}
	}
	return strings.Join(parts, " • ")
}

func renderANSI(ctx context.Context, path string) (*image.Paletted, *ansi.SAUCE, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if fi.Size() > maxANSIFileSize {
		return nil, nil, fmt.Errorf("%w: file is %d bytes", quicklook.ErrTooLarge, fi.Size())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	sauce, content := ansi.ParseSAUCE(b)
	if !sauce.IsText() {
		return nil, nil, ansi.ErrUnsupportedFormat
	}
	r := &contextReader{ctx: ctx, r: bytes.NewReader(content)}
	cells, err := ansi.RenderReader(r, sauce.Apply(ansi.RendererConfig{ScreenWidth: 80}))
	if err != nil {
		return nil, nil, ansiError(err)
	}
	if cells.Width == 0 || cells.Height == 0 {
		return nil, nil, errors.New("file has no text")
	}
	opts := sauce.ApplyImage(ansi.RenderImageOptions{Font: ansi.Font8x16})
	cellWidth := 8
	if opts.NineBit {
		cellWidth = 9
	}
	if err := quicklook.CheckImageSize(ctx, cells.Width*cellWidth, cells.Height*opts.Font.Height); err != nil {
		return nil, nil, err
	}
	img, err := ansi.RenderImage(cells, opts)
	if err != nil {
		return nil, nil, ansiError(err)
	}
	return img, sauce, nil
}

func ansiError(err error) error {
	if errors.Is(err, ansi.ErrImageTooLarge) {
		return fmt.Errorf("%w: %w", quicklook.ErrTooLarge, err)
	}
	return err
}

// contextReader stops rendering when the context is canceled.
type contextReader struct {
	ctx context.Context
	r   io.ByteReader
}

func (r *contextReader) ReadByte() (byte, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.ReadByte()
}
