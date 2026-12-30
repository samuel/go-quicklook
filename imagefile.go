package quicklook

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"samuelks.com/quicklook/internal/shim"
)

// Tags and types of TIFF fields.
const (
	tiffWidth           = 256
	tiffHeight          = 257
	tiffBitsPerSample   = 258
	tiffCompression     = 259
	tiffPhotometric     = 262
	tiffStripOffsets    = 273
	tiffSamplesPerPixel = 277
	tiffRowsPerStrip    = 278
	tiffStripByteCounts = 279
	tiffXResolution     = 282
	tiffYResolution     = 283
	tiffResolutionUnit  = 296
	tiffExtraSamples    = 338
	tiffICCProfile      = 34675

	tiffShort     = 3
	tiffLong      = 4
	tiffRational  = 5
	tiffUndefined = 7
)

// tiffField is an entry of the image file directory. Value is the offset of values over 4 bytes.
type tiffField struct {
	Tag, Type    uint16
	Count, Value uint32
}

// writeTIFF writes an uncompressed image. Quick Look ignores its resolution, and opens a window with one point
// per pixel.
func writeTIFF(w io.Writer, m *shim.Image, profile []byte) error {
	const (
		headerSize = 8
		fieldCount = 14
		bits       = headerSize + 2 + fieldCount*12 + 4 // offset of the bits per sample
		resolution = bits + 4*2
		icc        = resolution + 2*4
	)
	if len(profile)%2 != 0 {
		profile = append(profile[:len(profile):len(profile)], 0) // offsets have to be even
	}
	if int64(m.Width)*int64(m.Height)*4 > math.MaxUint32-int64(icc+len(profile)) {
		return fmt.Errorf("%w: image is %dx%d", ErrTooLarge, m.Width, m.Height)
	}
	width, height := uint32(m.Width), uint32(m.Height)
	alpha := uint32(2)
	if m.Premultiplied {
		alpha = 1
	}
	bw := bufio.NewWriterSize(w, 1<<20)
	for _, v := range []any{
		[4]byte{'I', 'I', 42, 0},
		uint32(headerSize),
		uint16(fieldCount),
		[fieldCount]tiffField{
			{tiffWidth, tiffLong, 1, width},
			{tiffHeight, tiffLong, 1, height},
			{tiffBitsPerSample, tiffShort, 4, bits},
			{tiffCompression, tiffShort, 1, 1},
			{tiffPhotometric, tiffShort, 1, 2}, // RGB
			{tiffStripOffsets, tiffLong, 1, uint32(icc + len(profile))},
			{tiffSamplesPerPixel, tiffShort, 1, 4},
			{tiffRowsPerStrip, tiffLong, 1, height},
			{tiffStripByteCounts, tiffLong, 1, width * height * 4},
			{tiffXResolution, tiffRational, 1, resolution},
			{tiffYResolution, tiffRational, 1, resolution},
			{tiffResolutionUnit, tiffShort, 1, 2}, // inch
			{tiffExtraSamples, tiffShort, 1, alpha},
			{tiffICCProfile, tiffUndefined, uint32(len(profile)), icc},
		},
		uint32(0), // no other images
		[4]uint16{8, 8, 8, 8},
		[2]uint32{72, 1},
		profile,
	} {
		if err := binary.Write(bw, binary.LittleEndian, v); err != nil {
			return err
		}
	}
	for y := range m.Height {
		if _, err := bw.Write(m.Pix[y*m.Stride:][:m.Width*4]); err != nil {
			return err
		}
	}
	return bw.Flush()
}
