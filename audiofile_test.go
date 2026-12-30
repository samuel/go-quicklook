package quicklook

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteWAV(t *testing.T) {
	var buf bytes.Buffer
	p := &AudioPreview{SampleRate: 11025, Channels: 2, Samples: []int16{0, 1, -1, -32768}}
	if err := writeWAV(&buf, p); err != nil {
		t.Fatal(err)
	}
	const want = "RIFF\x2c\x00\x00\x00WAVE" +
		"fmt \x10\x00\x00\x00\x01\x00\x02\x00\x11\x2b\x00\x00\x44\xac\x00\x00\x04\x00\x10\x00" +
		"data\x08\x00\x00\x00\x00\x00\x01\x00\xff\xff\x00\x80"
	if got := buf.String(); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}

	failure := errors.New("failure")
	if err := writeWAV(failingWriter{failure}, p); !errors.Is(err, failure) {
		t.Errorf("got %v, want %v", err, failure)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestAudioReply(t *testing.T) {
	files := &previewFiles{dir: t.TempDir(), ext: ".wav"}
	for title, want := range map[string]string{"": "a.voc", "title": "title"} {
		p := &AudioPreview{Title: title, SampleRate: 8000, Channels: 1, Samples: []int16{1}}
		reply, err := audioReply(files, p, filepath.Join("dir", "a.voc"))
		if err != nil {
			t.Fatal(err)
		}
		if reply.Title != want {
			t.Errorf("title = %q, want %q", reply.Title, want)
		}
		if b, err := os.ReadFile(reply.Path); err != nil || len(b) != 46 {
			t.Errorf("file has %d bytes, %v", len(b), err)
		}
	}
}
