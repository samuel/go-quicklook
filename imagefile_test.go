package quicklook

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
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
	if err := writeTIFF(&buf, m, profile); err != nil {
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
		tiffWidth: 2, tiffHeight: 2, tiffRowsPerStrip: 2, tiffStripByteCounts: 16, tiffExtraSamples: 1,
	} {
		if got := values[tag].Value; got != want {
			t.Errorf("tag %d = %d, want %d", tag, got, want)
		}
	}
	if got := binary.LittleEndian.Uint32(b[values[tiffXResolution].Value:]); got != 72 {
		t.Errorf("resolution = %d, want 72", got)
	}
	icc := values[tiffICCProfile]
	if got := b[icc.Value:][:icc.Count]; !bytes.HasPrefix(got, profile) {
		t.Errorf("profile = %q", got)
	}
	var want []byte
	for _, v := range []byte{1, 2, 3, 4} {
		want = append(want, v, v, v, 255)
	}
	if got := b[values[tiffStripOffsets].Value:]; !bytes.Equal(got, want) {
		t.Errorf("pixels = %v, want %v", got, want)
	}

	if err := writeTIFF(io.Discard, &shim.Image{Width: math.MaxInt32, Height: 1}, nil); err == nil {
		t.Error("no error for an image that's too large for the format")
	}
}
