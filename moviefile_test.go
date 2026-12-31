package quicklook

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"path/filepath"
	"slices"
	"testing"
)

// findAtoms returns the contents of the atoms with a type, including ones inside of other atoms.
func findAtoms(t *testing.T, b []byte, kind string) [][]byte {
	t.Helper()
	var found [][]byte
	for len(b) != 0 {
		if len(b) < 8 || int(binary.BigEndian.Uint32(b)) < 8 || int(binary.BigEndian.Uint32(b)) > len(b) {
			t.Fatalf("invalid atom %q", b[:min(len(b), 8)])
		}
		size := binary.BigEndian.Uint32(b)
		contents := b[8:size]
		switch name := string(b[4:8]); name {
		case kind:
			found = append(found, contents)
		case "moov", "trak", "mdia", "minf", "stbl":
			found = append(found, findAtoms(t, contents, kind)...)
		}
		b = b[size:]
	}
	return found
}

func numbers(b []byte) []uint32 {
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = binary.BigEndian.Uint32(b[i*4:])
	}
	return out
}

func TestWriteMovie(t *testing.T) {
	picture := image.NewRGBA(image.Rect(5, 5, 69, 37))
	draw.Draw(picture, picture.Rect, image.NewUniform(color.RGBA{R: 200, A: 255}), image.Point{}, draw.Src)
	gray := image.NewGray(image.Rect(0, 0, 33, 17))
	for name, tc := range map[string]struct {
		picture                image.Image
		rate, channels, length int
		seconds                int
	}{
		"short":         {picture, 8000, 1, 10, 1},
		"one second":    {picture, 100, 2, 100, 1},
		"whole seconds": {picture, 100, 2, 300, 3},
		"part":          {gray, 100, 1, 301, 4},
		"high rate":     {gray, 1_000_000, 1, 1_000_001, 2},
	} {
		t.Run(name, func(t *testing.T) {
			p := &AudioPreview{Picture: tc.picture, SampleRate: tc.rate, Channels: tc.channels}
			for i := range tc.length * tc.channels {
				p.Samples = append(p.Samples, int16(i*7))
			}
			var buf bytes.Buffer
			if err := writeMovie(&buf, p); err != nil {
				t.Fatal(err)
			}
			b := buf.Bytes()

			// The first track is the picture, and the second one the audio.
			offsets, sizes, chunks := findAtoms(t, b, "stco"), findAtoms(t, b, "stsz"), findAtoms(t, b, "stsc")
			if len(offsets) != 2 || len(sizes) != 2 || len(chunks) != 2 {
				t.Fatalf("got %d, %d, and %d tables, want 2", len(offsets), len(sizes), len(chunks))
			}
			for i, times := range findAtoms(t, b, "stts") {
				var total, count int
				for pair := range slices.Chunk(numbers(times)[2:], 2) {
					count += int(pair[0])
					total += int(pair[0] * pair[1])
				}
				if total != tc.length || count != int(numbers(sizes[i])[2]) {
					t.Errorf("track %d has %d samples with a length of %d, want %d", i+1, count, total, tc.length)
				}
			}

			frames := numbers(offsets[0])[2:]
			if len(frames) != tc.seconds {
				t.Errorf("picture has %d frames, want %d", len(frames), tc.seconds)
			}
			for _, offset := range frames {
				m, err := jpeg.Decode(bytes.NewReader(b[offset:][:numbers(sizes[0])[1]]))
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := m.(*image.YCbCr); !ok || m.Bounds().Size() != tc.picture.Bounds().Size() {
					t.Errorf("picture is %T with bounds %v", m, m.Bounds())
				}
				if want := tc.picture.At(10, 10); !similarColors(m.At(5, 5), want) {
					t.Errorf("color = %v, want %v", m.At(5, 5), want)
				}
			}

			var samples []int16
			runs := numbers(chunks[1])[2:]
			for i, offset := range numbers(offsets[1])[2:] {
				if len(runs) > 3 && runs[3] == uint32(i+1) {
					runs = runs[3:]
				}
				chunk := make([]int16, int(runs[1])*tc.channels)
				if err := binary.Read(bytes.NewReader(b[offset:]), binary.LittleEndian, chunk); err != nil {
					t.Fatal(err)
				}
				samples = append(samples, chunk...)
			}
			if !slices.Equal(samples, p.Samples) {
				t.Errorf("got %d different samples, want %d", len(samples), len(p.Samples))
			}
		})
	}
}

func similarColors(a, b color.Color) bool {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	near := func(a, b uint32) bool { return max(a, b)-min(a, b) <= 3<<8 }
	return near(ar, br) && near(ag, bg) && near(ab, bb)
}

func TestWriteMovieErrors(t *testing.T) {
	p := &AudioPreview{SampleRate: 1, Channels: 1, Samples: []int16{1}, Picture: image.NewGray(image.Rect(0, 0, 1, 1))}
	failure := errors.New("failure")
	if err := writeMovie(failingWriter{failure}, p); !errors.Is(err, failure) {
		t.Errorf("got %v, want %v", err, failure)
	}
	p.Picture = image.NewGray(image.Rect(0, 0, maxPictureSize+1, 1))
	if err := writeMovie(&bytes.Buffer{}, p); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v, want %v", err, ErrTooLarge)
	}
}

func TestAudioPicture(t *testing.T) {
	picture := image.NewRGBA(image.Rect(0, 0, 100, 50))
	original := &AudioPreview{SampleRate: 8000, Channels: 1, Samples: []int16{1}, Picture: picture}
	r := previewOnly(func(context.Context, *Request) (Preview, error) { return original, nil })
	req := &Request{Path: writeFile(t, "a", []byte("x")), ContentType: testType}
	show := func(ctx context.Context) image.Image {
		t.Helper()
		p, err := r.preview(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return p.(*AudioPreview).Picture
	}
	if show(t.Context()) == nil {
		t.Error("no picture without the setting")
	}
	r.audioPicture(false)
	if show(t.Context()) != nil {
		t.Error("shows a picture that's off by default")
	}
	if show(r.mustChoose(t.Context(), audioPictureSetting, switchOn)) == nil {
		t.Error("no picture after turning it on")
	}
	if original.Picture == nil {
		t.Error("changed the handler's preview")
	}

	a := app{registry: r, audio: &previewFiles{dir: t.TempDir()}}
	reply, used, err := a.Open(testType, req.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ext := filepath.Ext(reply.Path); ext != ".mov" || len(used) != 0 {
		t.Errorf("the app shows a %s file with the settings %v", ext, used)
	}

	r.setLimits(Limits{PreviewPixels: 2000})
	m := show(r.mustChoose(t.Context(), audioPictureSetting, switchOn))
	if got, want := m.Bounds().Size(), image.Pt(50, 25); got != want {
		t.Errorf("reduced picture is %v, want %v", got, want)
	}
}
