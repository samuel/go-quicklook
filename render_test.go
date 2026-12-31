package quicklook

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderCommand(t *testing.T) {
	r := newRegistry()
	r.handle("test.image", ImageHandler(png.Decode, png.DecodeConfig))
	r.handle("test.html", Handler{Preview: func(context.Context, *Request) (Preview, error) {
		return &DataPreview{
			ContentType: TypeHTML,
			Data:        []byte(`<img src="cid:a"><img src="cid:ab">`),
			Attachments: map[string]Attachment{
				"a":  {ContentType: "public.png", Data: []byte("1")},
				"ab": {ContentType: "other", Data: []byte("2")},
			},
		}, nil
	}})
	r.handle("test.audio", Handler{Preview: func(context.Context, *Request) (Preview, error) {
		return &AudioPreview{SampleRate: 8000, Channels: 1, Samples: []int16{0}}, nil
	}})
	r.handle("test.picture", Handler{Preview: func(context.Context, *Request) (Preview, error) {
		m := image.NewGray(image.Rect(0, 0, 10, 10))
		return &AudioPreview{SampleRate: 8000, Channels: 1, Samples: []int16{0}, Picture: m}, nil
	}})
	r.audioPicture(true)
	path := pngFile(t, image.NewGray(image.Rect(0, 0, 100, 100)))
	t.Chdir(t.TempDir())

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-type", "test.image", path}, "image.png.preview.png"},
		{[]string{"-type", "test.image", "-thumbnail", "50", path}, "image.png.thumbnail.png"},
		{[]string{"-type", "test.html", path}, "image.png.preview.html"},
		{[]string{"-type", "test.audio", path}, "image.png.preview.wav"},
		{[]string{"-type", "test.picture", path}, "image.png.preview.mov"},
		{[]string{"-type", "test.picture", "-set", "audio-picture=off", path}, "image.png.preview.wav"},
		{[]string{"-type", "test.image", "-o", "out.png", path}, "out.png"},
	} {
		var stdout bytes.Buffer
		if err := renderCommand(t.Context(), r, tc.args, &stdout); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(stdout.String()); got != tc.want {
			t.Errorf("%v wrote %q, want %q", tc.args, got, tc.want)
		}
	}

	f, err := os.Open("image.png.thumbnail.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // read-only
	if cfg, err := png.DecodeConfig(f); err != nil || cfg.Width != 50 {
		t.Errorf("thumbnail: %v, %v", cfg, err)
	}
	html, err := os.ReadFile(filepath.Join(".", "image.png.preview.html"))
	if err != nil {
		t.Fatal(err)
	}
	const want = `<img src="data:image/png;base64,MQ=="><img src="data:application/octet-stream;base64,Mg==">`
	if string(html) != want {
		t.Errorf("html = %s", html)
	}
}
