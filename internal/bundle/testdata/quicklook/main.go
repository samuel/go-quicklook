// Command quicklook is an app for testing extensions in Quick Look. The contents of a file select what
// its preview or thumbnail does.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"samuelks.com/quicklook"
)

type request struct {
	Action string
	// Path and Address are a file and a server that the sandbox has to block.
	Path, Address string
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "encode" {
		if err := writeTIFF(os.Stdout, enlarge(quadrants()), 8, true); err != nil {
			panic(err)
		}
		return
	}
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
	case "photo-bitmap":
		return &quicklook.ImagePreview{Image: photo()}, nil
	case "tall-bitmap":
		return &quicklook.ImagePreview{Image: transpose(photo())}, nil
	case "tiff-photo", "tiff-photo-delnow":
		return tiffPreview(action, photo(), 1, true)
	case "tiff-tall":
		return tiffPreview(action, transpose(photo()), 1, true)
	case "tiff-small", "tiff-small-delnow", "tiff-small-dellater":
		return tiffPreview(action, quadrants(), 1, true)
	case "tiff-notag":
		return tiffPreview(action, quadrants(), 1, false)
	case "tiff-crisp":
		return tiffPreview(action, enlarge(quadrants()), 8, true)
	case "tiff-data":
		var buf bytes.Buffer
		err := writeTIFF(&buf, quadrants(), 1, true)
		return &quicklook.DataPreview{ContentType: "public.tiff", Data: buf.Bytes()}, err
	case "list":
		out := "deleted:"
		mu.Lock()
		defer mu.Unlock()
		out += strings.Join(deleted, ",") + " files:"
		files, err := os.ReadDir(os.TempDir())
		for _, f := range files {
			if i, err := f.Info(); err == nil {
				out += fmt.Sprintf(" %s=%d", f.Name(), i.Size())
			}
		}
		return &quicklook.DataPreview{ContentType: quicklook.TypePlainText, Data: []byte(out)}, err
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

var (
	mu      sync.Mutex
	deleted []string
)

func tiffPreview(action string, m image.Image, scale int, tag bool) (quicklook.Preview, error) {
	start := time.Now()
	name := filepath.Join(os.TempDir(), action+".tiff")
	f, err := os.Create(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := writeTIFF(f, m, scale, tag); err != nil {
		return nil, err
	}
	wrote := time.Since(start)
	if strings.HasSuffix(action, "dellater") {
		time.AfterFunc(2*time.Second, func() {
			err := os.Remove(name)
			mu.Lock()
			defer mu.Unlock()
			deleted = append(deleted, fmt.Sprintf("%s after %.1fs %v", action, time.Since(start).Seconds(), err))
		})
	}
	mu.Lock()
	defer mu.Unlock()
	deleted = append(deleted, fmt.Sprintf("%s written in %dms", action, wrote.Milliseconds()))
	return &quicklook.FilePreview{Path: name}, nil
}

// writeTIFF writes an uncompressed image. It's shown at 1/scale of its size.
func writeTIFF(w io.Writer, m image.Image, scale int, tag bool) error {
	src := m.(*image.NRGBA)
	b := src.Rect
	var icc []byte
	if tag {
		var err error
		if icc, err = os.ReadFile("/System/Library/ColorSync/Profiles/sRGB Profile.icc"); err != nil {
			return err
		}
	}
	type entry struct {
		tag, typ     uint16
		count, value uint32
	}
	n := 13
	if tag {
		n++
	}
	extra := uint32(8 + 2 + n*12 + 4)
	pix := extra + 8 + 8 + uint32(len(icc)+len(icc)%2)
	width, height := uint32(b.Dx()), uint32(b.Dy())
	entries := []entry{
		{256, 4, 1, width}, {257, 4, 1, height}, {258, 3, 4, extra}, {259, 3, 1, 1}, {262, 3, 1, 2},
		{273, 4, 1, pix}, {277, 3, 1, 4}, {278, 4, 1, height}, {279, 4, 1, width * height * 4},
		{282, 5, 1, extra + 8}, {283, 5, 1, extra + 8}, {296, 3, 1, 2}, {338, 3, 1, 2},
	}
	if tag {
		entries = append(entries, entry{34675, 7, uint32(len(icc)), extra + 16})
	}
	var h bytes.Buffer
	h.WriteString("II*\x00")
	for _, v := range []any{uint32(8), uint16(n), entries, uint32(0), [4]uint16{8, 8, 8, 8}, uint32(72 * scale), uint32(1), icc} {
		if err := binary.Write(&h, binary.LittleEndian, v); err != nil {
			return err
		}
	}
	h.Write(make([]byte, len(icc)%2))
	if _, err := w.Write(h.Bytes()); err != nil {
		return err
	}
	if src.Stride == 4*b.Dx() {
		_, err := w.Write(src.Pix)
		return err
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		i := src.PixOffset(b.Min.X, y)
		if _, err := w.Write(src.Pix[i : i+4*b.Dx()]); err != nil {
			return err
		}
	}
	return nil
}

// transpose swaps the axes, so green and blue change places.
func transpose(m image.Image) image.Image {
	src := m.(*image.NRGBA)
	out := image.NewNRGBA(image.Rect(0, 0, src.Rect.Dy(), src.Rect.Dx()))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			out.SetNRGBA(x, y, src.NRGBAAt(y, x))
		}
	}
	return out
}
