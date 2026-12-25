// Command quicklook is an app for testing extensions in Quick Look. The contents of a file select what
// its preview or thumbnail does.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"samuelks.com/quicklook"
)

type request struct {
	Action string
	// Path and Address are a file and a server that the sandbox has to block.
	Path, Address string
}

func main() {
	quicklook.Handle("com.descolada.goql-test.file", quicklook.Handler{
		Preview: func(_ context.Context, req *quicklook.Request) (quicklook.Preview, error) {
			r, err := parse(req.Path)
			if err != nil {
				return nil, err
			}
			return preview(r.Action)
		},
		Thumbnail: func(_ context.Context, req *quicklook.ThumbnailRequest) (image.Image, error) {
			r, err := parse(req.Path)
			if err != nil {
				return nil, err
			}
			switch r.Action {
			case "image":
				return quadrants(), nil
			case "sandbox":
				if err := checkSandbox(r); err != nil {
					return nil, err
				}
				return quadrants(), nil
			case "panic":
				panic("test")
			default:
				return nil, errors.New("test")
			}
		},
	})
	quicklook.Main()
}

func parse(path string) (request, error) {
	var r request
	b, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(b, &r)
}

func preview(action string) (quicklook.Preview, error) {
	switch action {
	case "image":
		return &quicklook.ImagePreview{Image: quadrants()}, nil
	case "photo-bitmap", "vector-photo":
		return &quicklook.ImagePreview{Title: action, Image: photo()}, nil
	case "photo-file":
		name := filepath.Join(os.TempDir(), action+".png")
		f, err := os.Create(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return &quicklook.FilePreview{Path: name}, (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, photo())
	case "crisp":
		// Shown at the same size as "vector", with 8 times the pixels.
		return &quicklook.ImagePreview{Title: "vector-crisp", Image: enlarge(quadrants())}, nil
	case "vector", "vector-none":
		return &quicklook.ImagePreview{Title: action, Image: quadrants()}, nil
	case "vector-large":
		return &quicklook.ImagePreview{Title: action, Image: enlarge(quadrants())}, nil
	case "filepng", "filepng-large":
		m := quadrants()
		if action == "filepng-large" {
			m = enlarge(m)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, m); err != nil {
			return nil, err
		}
		b := slices.Insert(buf.Bytes(), 33, 0, 0, 0, 1, 's', 'R', 'G', 'B', 0, 0xae, 0xce, 0x1c, 0xe9)
		name := filepath.Join(os.TempDir(), action+".png")
		return &quicklook.FilePreview{Path: name}, os.WriteFile(name, b, 0o600)
	case "text":
		return &quicklook.DataPreview{ContentType: quicklook.TypePlainText, Data: []byte("plain \u00fcnicode")}, nil
	case "html":
		m, err := quicklook.ImageAttachment(quadrants())
		return &quicklook.DataPreview{
			ContentType: quicklook.TypeHTML,
			Data:        []byte(`<!DOCTYPE html><body>a page<img src="cid:image">`),
			Attachments: map[string]quicklook.Attachment{"image": m},
		}, err
	case "pdf":
		return &quicklook.DataPreview{ContentType: quicklook.TypePDF, Data: []byte(pdf)}, nil
	case "file":
		name := filepath.Join(os.TempDir(), "goql-test.txt")
		return &quicklook.FilePreview{Path: name}, os.WriteFile(name, []byte("a file"), 0o600)
	case "invalid":
		return &quicklook.DataPreview{ContentType: quicklook.TypePDF, Data: []byte("not a PDF")}, nil
	case "panic":
		panic("test")
	default:
		return nil, errors.New("test")
	}
}

// pdf is a page with a red square. It has no cross-reference table, which readers rebuild.
const pdf = `%PDF-1.4
1 0 obj <</Type/Catalog/Pages 2 0 R>> endobj
2 0 obj <</Type/Pages/Kids[3 0 R]/Count 1>> endobj
3 0 obj <</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R>> endobj
4 0 obj <</Length 28>> stream
1 0 0 rg 50 50 100 100 re f
endstream endobj
trailer <</Root 1 0 R>>
`

// quadrants returns an image that shows whether it's flipped, stretched, or has the wrong colors. It's
// part of a larger image so that the rows aren't contiguous.
func quadrants() image.Image {
	m := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	draw.Draw(m, m.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	r := image.Rect(10, 20, 74, 52)
	mid := r.Min.Add(r.Size().Div(2))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := color.NRGBA{R: 200, A: 255}
			switch {
			case x >= mid.X && y >= mid.Y:
				c = color.NRGBA{}
			case x >= mid.X:
				c = color.NRGBA{G: 150, A: 255}
			case y >= mid.Y:
				c = color.NRGBA{B: 100, A: 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m.SubImage(r)
}

func checkSandbox(r request) error {
	name := filepath.Join(os.TempDir(), "goql-test")
	if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
		return fmt.Errorf("writing a temporary file: %w", err)
	}
	if err := os.Remove(name); err != nil {
		return err
	}
	if _, err := os.ReadFile(r.Path); !errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("reading another file: got %v, want a permission error", err)
	}
	conn, err := net.DialTimeout("tcp", r.Address, 2*time.Second)
	if err == nil {
		conn.Close() //nolint:errcheck // the connection is the failure
	}
	if !errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("connecting to a server: got %v, want a permission error", err)
	}
	return nil
}

func enlarge(m image.Image) image.Image {
	b := m.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx()*8, b.Dy()*8))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			out.Set(x, y, m.At(b.Min.X+x/8, b.Min.Y+y/8))
		}
	}
	return out
}

// photo is 6400 by 3200 pixels, with noise so that it compresses like a photo.
func photo() image.Image {
	q := quadrants()
	b := q.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx()*100, b.Dy()*100))
	n := uint32(1)
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			c := q.At(b.Min.X+x/100, b.Min.Y+y/100).(color.NRGBA)
			n = n*1664525 + 1013904223
			if c.A != 0 {
				c.R += uint8(n >> 24 & 7)
				c.G += uint8(n >> 27 & 7)
				c.B += uint8(n >> 20 & 7)
			}
			out.SetNRGBA(x, y, c)
		}
	}
	return out
}
