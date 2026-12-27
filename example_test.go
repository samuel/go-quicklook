package quicklook_test

import (
	"context"
	"encoding/binary"
	"image"
	"image/png"
	"io"
	"os"

	"samuelks.com/quicklook"
)

func Example() {
	quicklook.Handle("com.example.png", quicklook.ImageHandler(png.Decode, png.DecodeConfig))
	quicklook.Main()
}

// An HTML preview refers to its attachments with "cid:" URLs.
func ExampleDataPreview() {
	preview := func(ctx context.Context, req *quicklook.Request) (quicklook.Preview, error) {
		chart := image.NewGray(image.Rect(0, 0, 200, 100)) // draw the contents of req.Path here
		attachment, err := quicklook.ImageAttachment(chart)
		if err != nil {
			return nil, err
		}
		return &quicklook.DataPreview{
			ContentType: quicklook.TypeHTML,
			Data:        []byte(`<!DOCTYPE html><h1>Chart</h1><img src="cid:chart">`),
			Attachments: map[string]quicklook.Attachment{"chart": attachment},
		}, nil
	}
	quicklook.Handle("com.example.chart", quicklook.Handler{Preview: preview})
	quicklook.Main()
}

// The user can choose a value in the app's window or with "goql settings".
func ExampleChoiceSetting() {
	units := quicklook.ChoiceSetting("units", "Units", "metric", "metric", "imperial")
	preview := func(ctx context.Context, req *quicklook.Request) (quicklook.Preview, error) {
		text := "1.0 km"
		if units.Value(ctx) == "imperial" {
			text = "0.6 mi"
		}
		return &quicklook.DataPreview{ContentType: quicklook.TypePlainText, Data: []byte(text)}, nil
	}
	quicklook.Handle("com.example.distance", quicklook.Handler{Preview: preview})
	quicklook.Main()
}

// A handler that creates an image checks its size before allocating it, since the size comes from a
// file that can't be trusted.
func ExampleCheckImageSize() {
	// The format is a width and height followed by one byte per pixel.
	thumbnail := func(ctx context.Context, req *quicklook.ThumbnailRequest) (image.Image, error) {
		f, err := os.Open(req.Path)
		if err != nil {
			return nil, err
		}
		defer f.Close() //nolint:errcheck // nothing is written
		var size struct{ Width, Height uint32 }
		if err := binary.Read(f, binary.LittleEndian, &size); err != nil {
			return nil, err
		}
		if err := quicklook.CheckImageSize(ctx, int(size.Width), int(size.Height)); err != nil {
			return nil, err
		}
		m := image.NewGray(image.Rect(0, 0, int(size.Width), int(size.Height)))
		if _, err := io.ReadFull(f, m.Pix); err != nil {
			return nil, err
		}
		return m, nil
	}
	quicklook.Handle("com.example.gray", quicklook.Handler{Thumbnail: thumbnail})
	quicklook.Main()
}
