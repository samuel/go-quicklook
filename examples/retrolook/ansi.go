package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"samuelks.com/ansi"
	"samuelks.com/quicklook"
)

const (
	maxANSIFileSize = 16 << 20
	maxANSICells    = 16 << 20
)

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
	cfg := sauce.Apply(ansi.RendererConfig{ScreenWidth: 80})
	seq, err := ansi.NewParser(bytes.NewReader(content), ansi.ParserConfig{}).ParseAll()
	if err != nil {
		return nil, nil, err
	}
	// The renderer allocates every row up to the lowest one that's drawn.
	if rows := lastRow(seq, cfg.ScreenWidth); rows > maxANSICells/cfg.ScreenWidth {
		return nil, nil, fmt.Errorf("%w: %d rows", quicklook.ErrTooLarge, rows)
	}
	cells, err := ansi.RenderSequence(seq, cfg)
	if err != nil {
		return nil, nil, err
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
	return ansi.RenderImage(cells, opts), sauce, nil
}

// lastRow returns the lowest row that the cursor reaches on a screen with a width.
func lastRow(seq []ansi.Sequence, width int) int {
	type position struct{ row, col int }
	cur := position{1, 1}
	var saved *position
	last := 1
	for _, s := range seq {
		switch s := s.(type) {
		case ansi.Character:
			switch s.C {
			case '\n':
				cur.row++
			case '\r':
				cur.col = 1
			default:
				if cur.col++; cur.col > width {
					cur = position{cur.row + 1, 1}
				}
			}
		case ansi.CursorUp:
			cur.row -= s.N
		case ansi.CursorDown:
			cur.row += s.N
		case ansi.CursorForward:
			cur.col += s.N
		case ansi.CursorBackward:
			cur.col -= s.N
		case ansi.CursorNextLine:
			cur = position{cur.row + s.N, 1}
		case ansi.CursorPreviousLine:
			cur = position{cur.row - s.N, 1}
		case ansi.CursorColumn:
			cur.col = s.Col
		case ansi.MoveCursorTo:
			cur = position{s.Row, s.Col}
		case ansi.SaveCursorPosition:
			p := cur
			saved = &p
		case ansi.RestoreCursorPosition:
			if saved != nil {
				cur = *saved
			}
		}
		cur.row = max(cur.row, 1)
		cur.col = min(max(cur.col, 1), width)
		last = max(last, cur.row)
	}
	return last
}
