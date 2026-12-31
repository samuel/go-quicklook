package quicklook

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"math"
)

const (
	pictureQuality = 95 // keeps text sharp
	// maxPictureSize is the largest width or height in a movie's header and in a JPEG.
	maxPictureSize = math.MaxInt16
)

// Flags of a track.
const (
	trackEnabled = 1
	trackInMovie = 2
)

// fixed is a number with 16 bits after the point.
type fixed uint32

const fixedOne fixed = 1 << 16

// movieMatrix doesn't transform the picture.
var movieMatrix = [9]uint32{uint32(fixedOne), 0, 0, 0, uint32(fixedOne), 0, 0, 0, 1 << 30}

// atom returns a part of a QuickTime movie, which has a size and a type before its contents.
func atom(kind string, contents ...any) []byte {
	b := append(make([]byte, 4, 64), kind...)
	for _, v := range contents {
		switch v := v.(type) {
		case []byte:
			b = append(b, v...)
		case string:
			b = append(b, v...)
		default:
			var err error
			if b, err = binary.Append(b, binary.BigEndian, v); err != nil {
				panic(err) // the types are fixed
			}
		}
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

// writeMovie writes a QuickTime movie with the audio as uncompressed 16-bit PCM and the picture as a JPEG.
//
// The picture has a frame for every second, because Quick Look can only seek to the start of a frame. All of them
// refer to the same data in the file.
func writeMovie(w io.Writer, p *AudioPreview) error {
	picture, err := encodePicture(p.Picture)
	if err != nil {
		return err
	}
	const sampleSize = 2
	if int64(len(p.Samples)) > (math.MaxUint32-1<<20-int64(len(picture)))/sampleSize {
		return fmt.Errorf("%w: audio has %d samples", ErrTooLarge, len(p.Samples))
	}

	// The offsets don't change the size of the header.
	header := movieHeader(p, len(picture), 0)
	header = movieHeader(p, len(picture), len(header))

	// Errors are kept until Flush.
	bw := bufio.NewWriterSize(w, 1<<20)
	bw.Write(header)  //nolint:errcheck // returned by Flush
	bw.Write(picture) //nolint:errcheck // returned by Flush
	var sample [sampleSize]byte
	for _, s := range p.Samples {
		binary.LittleEndian.PutUint16(sample[:], uint16(s))
		bw.Write(sample[:]) //nolint:errcheck // returned by Flush
	}
	return bw.Flush()
}

// movieHeader returns everything before the picture and samples, which start at offset. All times are in samples per
// channel.
func movieHeader(p *AudioPreview, pictureSize, offset int) []byte {
	rate := uint32(p.SampleRate)
	frameSize := uint32(p.Channels * 2)
	length := uint32(len(p.Samples) / p.Channels)
	seconds := (length-1)/rate + 1
	lastSecond := length - (seconds-1)*rate
	size := p.Picture.Bounds().Size()

	// Each second of audio is a chunk, as is each frame of the picture.
	pictureOffsets, audioOffsets := make([]uint32, seconds), make([]uint32, seconds)
	for i := range seconds {
		pictureOffsets[i] = uint32(offset)
		audioOffsets[i] = uint32(offset+pictureSize) + i*rate*frameSize
	}

	video := movieTrack{
		id: 1, length: length, rate: rate,
		width: uint16(size.X), height: uint16(size.Y),
		handler: "vide",
		header:  atom("vmhd", uint32(1), [4]uint16{}),
		description: atom("jpeg", [6]byte{}, uint16(1), // the data is in this file
			[4]uint32{}, uint16(size.X), uint16(size.Y),
			[2]fixed{72 * fixedOne, 72 * fixedOne}, uint32(0),
			uint16(1), [32]byte{}, uint16(24), int16(-1), // one frame per sample, no name, 24 bits, and no color table
			// JPEG files have sRGB colors, and the matrix of BT.601.
			atom("colr", "nclc", uint16(1), uint16(13), uint16(6))),
		// Pairs of a number of frames and how long they are.
		times:   [][2]uint32{{seconds - 1, rate}, {1, lastSecond}},
		chunks:  [][3]uint32{{1, 1, 1}},
		size:    uint32(pictureSize),
		count:   seconds,
		offsets: pictureOffsets,
	}
	audio := movieTrack{
		id: 2, length: length, rate: rate,
		volume:  1 << 8,
		handler: "soun",
		header:  atom("smhd", uint32(0), uint32(0)),
		// Version 2 supports every sample rate.
		description: atom("lpcm", [6]byte{}, uint16(1),
			uint16(2), uint16(0), uint32(0), uint16(3), uint16(16), int16(-2), uint16(0), fixedOne,
			uint32(72), float64(p.SampleRate), uint32(p.Channels), uint32(0x7f000000),
			uint32(16), uint32(4|8), // signed and packed little-endian integers
			frameSize, uint32(1)),
		times:   [][2]uint32{{length, 1}},
		chunks:  [][3]uint32{{1, rate, 1}, {seconds, lastSecond, 1}},
		size:    frameSize,
		count:   length,
		offsets: audioOffsets,
	}
	if seconds == 1 {
		video.times, audio.chunks = video.times[1:], audio.chunks[1:]
	}

	b := atom("ftyp", "qt  ", uint32(0), "qt  ")
	b = append(b, atom("moov",
		atom("mvhd", uint32(0), [2]uint32{}, rate, length, fixedOne, uint16(1<<8), [10]byte{}, movieMatrix,
			[6]uint32{}, uint32(3)), // the next track
		video.atom(), audio.atom())...)
	b = binary.BigEndian.AppendUint32(b, 8+uint32(pictureSize)+length*frameSize)
	return append(b, "mdat"...)
}

// movieTrack is the picture or audio of a movie.
type movieTrack struct {
	id, length, rate uint32
	width, height    uint16
	volume           uint16
	handler          string
	header           []byte
	description      []byte

	times   [][2]uint32 // number of samples, duration
	chunks  [][3]uint32 // first chunk, samples in each, description
	size    uint32      // of each sample
	count   uint32
	offsets []uint32 // of the chunks
}

func (t *movieTrack) atom() []byte {
	return atom("trak",
		atom("tkhd", uint32(trackEnabled|trackInMovie), [2]uint32{}, t.id, uint32(0), t.length, [2]uint32{},
			[2]uint16{}, t.volume, uint16(0), movieMatrix, fixed(t.width)*fixedOne, fixed(t.height)*fixedOne),
		atom("mdia",
			atom("mdhd", uint32(0), [2]uint32{}, t.rate, t.length, uint32(0)),
			atom("hdlr", uint32(0), "mhlr", t.handler, [3]uint32{}, uint8(0)),
			atom("minf",
				t.header,
				atom("hdlr", uint32(0), "dhlr", "url ", [3]uint32{}, uint8(0)),
				atom("dinf", atom("dref", uint32(0), uint32(1), atom("url ", uint32(1)))), // in this file
				atom("stbl",
					atom("stsd", uint32(0), uint32(1), t.description),
					atom("stts", uint32(0), uint32(len(t.times)), t.times),
					atom("stsc", uint32(0), uint32(len(t.chunks)), t.chunks),
					atom("stsz", uint32(0), t.size, t.count),
					atom("stco", uint32(0), uint32(len(t.offsets)), t.offsets)))))
}

func encodePicture(m image.Image) ([]byte, error) {
	if size := m.Bounds().Size(); size.X > maxPictureSize || size.Y > maxPictureSize {
		return nil, fmt.Errorf("%w: picture is %dx%d", ErrTooLarge, size.X, size.Y)
	}
	// It would be a JPEG without colors, which doesn't match the description of the track.
	if gray, ok := m.(*image.Gray); ok {
		rgba := image.NewRGBA(gray.Rect)
		draw.Draw(rgba, rgba.Rect, gray, gray.Rect.Min, draw.Src)
		m = rgba
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, m, &jpeg.Options{Quality: pictureQuality})
	return b.Bytes(), err
}
