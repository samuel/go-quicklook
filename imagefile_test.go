package quicklook

import (
	"bytes"
	"encoding/binary"
	"image"
	"io"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"samuelks.com/quicklook/internal/shim"
)

func TestWriteTIFF(t *testing.T) {
	// A stride that's longer than the row.
	m := &shim.Image{Width: 2, Height: 2, Stride: 12, Premultiplied: true, Pix: []byte{
		1, 1, 1, 255, 2, 2, 2, 255, 9, 9, 9, 9,
		3, 3, 3, 255, 4, 4, 4, 255, 9, 9, 9, 9,
	}}
	profile := []byte("odd")
	var buf bytes.Buffer
	if err := writeTIFF(&buf, m, 2, profile); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if got := string(b[:4]); got != "II*\x00" {
		t.Fatalf("header = %q", got)
	}
	r := bytes.NewReader(b[binary.LittleEndian.Uint32(b[4:]):])
	var count uint16
	if err := binary.Read(r, binary.LittleEndian, &count); err != nil {
		t.Fatal(err)
	}
	fields := make([]tiffField, count)
	if err := binary.Read(r, binary.LittleEndian, fields); err != nil {
		t.Fatal(err)
	}
	values := make(map[uint16]tiffField)
	last := uint16(0)
	for _, f := range fields {
		if f.Tag <= last {
			t.Errorf("tag %d follows %d", f.Tag, last)
		}
		last = f.Tag
		values[f.Tag] = f
	}
	for tag, want := range map[uint16]uint32{
		tiffWidth: 4, tiffHeight: 4, tiffRowsPerStrip: 4, tiffStripByteCounts: 64, tiffExtraSamples: 1,
	} {
		if got := values[tag].Value; got != want {
			t.Errorf("tag %d = %d, want %d", tag, got, want)
		}
	}
	if got := binary.LittleEndian.Uint32(b[values[tiffXResolution].Value:]); got != 144 {
		t.Errorf("resolution = %d, want 144", got)
	}
	icc := values[tiffICCProfile]
	if got := b[icc.Value:][:icc.Count]; !bytes.HasPrefix(got, profile) {
		t.Errorf("profile = %q", got)
	}
	var want []byte
	for _, v := range []byte{1, 1, 2, 2, 1, 1, 2, 2, 3, 3, 4, 4, 3, 3, 4, 4} {
		want = append(want, v, v, v, 255)
	}
	if got := b[values[tiffStripOffsets].Value:]; !bytes.Equal(got, want) {
		t.Errorf("pixels = %v, want %v", got, want)
	}

	if err := writeTIFF(io.Discard, &shim.Image{Width: math.MaxInt32, Height: 1}, 1, nil); err == nil {
		t.Error("no error for an image that's too large for the format")
	}
}

func TestEnlargement(t *testing.T) {
	for _, tc := range []struct{ width, height, want int }{
		{1, 1, 8},
		{320, 200, 8},
		{640, 480, 3},
		{1920, 1080, 1},
		{10000, 10000, 1},
	} {
		if got := enlargement(tc.width, tc.height); got != tc.want {
			t.Errorf("%dx%d: got %d, want %d", tc.width, tc.height, got, tc.want)
		}
	}
}

func TestImageFiles(t *testing.T) {
	small := shimImage(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	large := shimImage(image.NewRGBA(image.Rect(0, 0, 100, 100)))
	create := func(t *testing.T, f *imageFiles, m *shim.Image) string {
		t.Helper()
		path, err := f.create(m)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	check := func(t *testing.T, dir string, want ...string) {
		t.Helper()
		got, err := filepath.Glob(filepath.Join(dir, "*"))
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("files = %v, want %v", got, want)
		}
	}
	t.Run("keeps the latest", func(t *testing.T) {
		f := &imageFiles{dir: filepath.Join(t.TempDir(), "images"), maxSize: 100_000}
		a, b, c := create(t, f, small), create(t, f, small), create(t, f, small)
		check(t, f.dir, a, b, c)
		d := create(t, f, large) // over the maximum by itself
		check(t, f.dir, c, d)
		e := create(t, f, small)
		check(t, f.dir, d, e)
	})
	t.Run("removes abandoned files", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("requires macOS")
		}
		ended := &imageFiles{dir: t.TempDir(), maxSize: math.MaxInt64}
		running := &imageFiles{dir: ended.dir, maxSize: math.MaxInt64}
		create(t, ended, small)
		a := create(t, running, small)
		if err := ended.files[0].file.Close(); err != nil { // releases the lock
			t.Fatal(err)
		}
		(&imageFiles{dir: ended.dir}).removeAbandoned()
		check(t, ended.dir, a)
	})
	t.Run("leaves nothing after a failure", func(t *testing.T) {
		f := &imageFiles{dir: t.TempDir()}
		if _, err := f.create(&shim.Image{Width: math.MaxInt32, Height: 1}); err == nil {
			t.Error("expected an error")
		}
		check(t, f.dir)
	})
}
