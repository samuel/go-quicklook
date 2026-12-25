package quicklook

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"time"

	"samuelks.com/quicklook/internal/shim"
)

const (
	// imageFileAge is how long the file of an image preview is kept. Quick Look opens it after the reply,
	// and doesn't say when.
	imageFileAge = 10 * time.Second

	// Small images are enlarged up to maxEnlarge times while they have at most enlargedPixels.
	maxEnlarge     = 8
	enlargedPixels = 4_100_000
)

// imageFiles creates the files for image previews. Quick Look changes the colors if it gets an
// image as data or draws it.
type imageFiles struct {
	dir     string
	profile []byte // ICC profile
	age     time.Duration
}

// create writes an image to a file that is removed later. The process can end before that, so removeOld has
// to remove what earlier processes left.
func (f *imageFiles) create(m *shim.Image) (path string, err error) {
	f.removeOld()
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(f.dir, "*.tiff")
	if err != nil {
		return "", err
	}
	defer func() {
		err = errors.Join(err, file.Close())
		if err != nil {
			f.remove(file.Name())
			return
		}
		time.AfterFunc(f.age, func() { f.remove(path) })
	}()
	return file.Name(), writeTIFF(file, m, enlargement(m.Width, m.Height), f.profile)
}

// removeOld removes files that are old enough, including the ones from other processes.
func (f *imageFiles) removeOld() {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Error("Failed to list the files of image previews", "err", err)
		}
		return
	}
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) >= f.age {
			f.remove(filepath.Join(f.dir, e.Name()))
		}
	}
}

func (f *imageFiles) remove(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Error("Failed to remove the file of an image preview", "err", err)
	}
}

// enlargement returns how many times to repeat the pixels of an image. Quick Look blurs a small image to
// fill the window, which this makes invisible.
func enlargement(width, height int) int {
	n := 1
	for n < maxEnlarge && int64(width)*int64(height)*int64((n+1)*(n+1)) <= enlargedPixels {
		n++
	}
	return n
}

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

// writeTIFF writes an uncompressed image with each pixel repeated n times in both directions. The resolution
// keeps its displayed size the same.
func writeTIFF(w io.Writer, m *shim.Image, n int, profile []byte) error {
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
	if int64(m.Width*n)*int64(m.Height*n)*4 > math.MaxUint32-int64(icc+len(profile)) {
		return fmt.Errorf("%w: image is %dx%d", ErrTooLarge, m.Width, m.Height)
	}
	width, height := uint32(m.Width*n), uint32(m.Height*n)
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
		[2]uint32{uint32(72 * n), 1},
		profile,
	} {
		if err := binary.Write(bw, binary.LittleEndian, v); err != nil {
			return err
		}
	}
	enlarged := make([]byte, 0, m.Width*n*4)
	for y := range m.Height {
		row := m.Pix[y*m.Stride:][:m.Width*4]
		if n > 1 {
			enlarged = enlarged[:0]
			for x := range m.Width {
				for range n {
					enlarged = append(enlarged, row[x*4:x*4+4]...)
				}
			}
			row = enlarged
		}
		for range n {
			if _, err := bw.Write(row); err != nil {
				return err
			}
		}
	}
	return bw.Flush()
}
