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

var (
	palette = quicklook.ChoiceSetting("palette", "Palette", "VGA", "VGA", "Amiga", "gray")
	grid    = quicklook.SwitchSetting("grid", "Show a grid", false)
)

func main() {
	quicklook.EnlargeImages(quicklook.EnlargeAuto)
	quicklook.ImageBackground(quicklook.BackgroundNone)
	// AppKit would open the arguments as files without the hyphens.
	if len(os.Args) == 3 && os.Args[1] == "-choose" {
		chooseSetting(os.Args[2])
	} else if len(os.Args) == 3 && os.Args[1] == "-view" {
		viewFiles(os.Args[2])
	}
	quicklook.Handle("com.descolada.goql-test.file", quicklook.Handler{
		Match: func(_ context.Context, req *quicklook.Request) bool {
			r, err := parse(req.Path)
			return err == nil && r.Action == "image"
		},
		Preview: func(ctx context.Context, req *quicklook.Request) (quicklook.Preview, error) {
			r, err := parse(req.Path)
			if err != nil {
				return nil, err
			}
			return preview(ctx, r.Action)
		},
		Thumbnail: func(_ context.Context, req *quicklook.ThumbnailRequest) (image.Image, error) {
			r, err := parse(req.Path)
			if err != nil {
				return nil, err
			}
			switch r.Action {
			case "image":
				return quadrants(1), nil
			case "sandbox":
				if err := checkSandbox(r); err != nil {
					return nil, err
				}
				return quadrants(1), nil
			case "panic":
				panic("test")
			default:
				return nil, errors.New("test")
			}
		},
	})
	quicklook.Handle("com.descolada.goql-test.app", quicklook.Handler{
		Preview: func(ctx context.Context, _ *quicklook.Request) (quicklook.Preview, error) {
			return preview(ctx, "text")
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

func preview(ctx context.Context, action string) (quicklook.Preview, error) {
	switch action {
	case "image":
		// Larger than the minimum size of Quick Look's window. It would blur a small image.
		return &quicklook.ImagePreview{Image: quadrants(8)}, nil
	case "small":
		return &quicklook.ImagePreview{Image: quadrants(1)}, nil
	case "text":
		return &quicklook.DataPreview{ContentType: quicklook.TypePlainText, Data: []byte("plain \u00fcnicode")}, nil
	case "settings":
		return &quicklook.DataPreview{
			ContentType: quicklook.TypePlainText,
			Data:        fmt.Appendf(nil, "palette %s, grid %t", palette.Value(ctx), grid.Value(ctx)),
		}, nil
	case "html":
		m, err := quicklook.ImageAttachment(quadrants(1))
		return &quicklook.DataPreview{
			ContentType: quicklook.TypeHTML,
			Data:        []byte(`<!DOCTYPE html><body>a page<img src="cid:image">`),
			Attachments: map[string]quicklook.Attachment{"image": m},
		}, err
	case "pdf":
		return &quicklook.DataPreview{ContentType: quicklook.TypePDF, Data: []byte(pdf)}, nil
	case "rtf":
		return &quicklook.DataPreview{ContentType: quicklook.TypeRTF, Data: []byte(`{\rtf1\ansi rich {\b text}}`)}, nil
	case "audio":
		// A quarter of a second of silence.
		return &quicklook.AudioPreview{SampleRate: 8000, Channels: 1, Samples: make([]int16, 2000)}, nil
	case "audio-picture":
		// Long enough for a picture of the window.
		return &quicklook.AudioPreview{
			SampleRate: 8000, Channels: 1, Samples: make([]int16, 20*8000), Picture: quadrants(8),
		}, nil
	case "audio-file":
		// A quarter of a second of silence.
		wav := []byte("RIFF\xf4\x07\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data\xd0\x07\x00\x00")
		name := filepath.Join(os.TempDir(), "goql-test.wav")
		return &quicklook.FilePreview{Path: name}, os.WriteFile(name, append(wav, bytes.Repeat([]byte{128}, 2000)...), 0o600)
	case "file":
		name := filepath.Join(os.TempDir(), "goql-test.txt")
		return &quicklook.FilePreview{Path: name}, os.WriteFile(name, []byte("a file"), 0o600)
	case "files":
		// The files of earlier image and audio previews.
		var data []byte
		for _, kind := range []string{"images", "audio"} {
			files, err := os.ReadDir(filepath.Join(os.TempDir(), "quicklook-"+kind))
			if err != nil {
				return nil, err
			}
			data = fmt.Appendf(data, "%d %s ", len(files), kind)
		}
		return &quicklook.DataPreview{ContentType: quicklook.TypePlainText, Data: bytes.TrimSpace(data)}, nil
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

// quadrants returns an image that shows whether it's flipped, stretched, or has the wrong colors. Its size is
// 64x32 multiplied by scale. It's part of a larger image so that the rows aren't contiguous.
func quadrants(scale int) image.Image {
	m := image.NewNRGBA(image.Rect(0, 0, 100*scale, 100*scale))
	draw.Draw(m, m.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	r := image.Rect(10*scale, 20*scale, 74*scale, 52*scale)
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
