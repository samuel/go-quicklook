// Command quicklook is an app for testing extensions in Quick Look. The contents of a file select what
// its thumbnail does.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"net"
	"os"
	"path/filepath"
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
		Preview: func(context.Context, *quicklook.Request) (quicklook.Preview, error) {
			return &quicklook.ImagePreview{Image: quadrants()}, nil
		},
		Thumbnail: func(_ context.Context, req *quicklook.ThumbnailRequest) (image.Image, error) {
			b, err := os.ReadFile(req.Path)
			if err != nil {
				return nil, err
			}
			var r request
			if err := json.Unmarshal(b, &r); err != nil {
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
