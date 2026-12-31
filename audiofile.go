package quicklook

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

const audioPictureSetting = "audio-picture"

// AudioPicture lets the user choose whether Quick Look shows [AudioPreview.Picture], in the app's window or with
// "goql settings". Without the picture, Quick Look only shows its controls for audio. It doesn't apply to files opened
// in the app, which always shows the picture. Call it before [Main].
func AudioPicture(initial bool) {
	defaultRegistry.audioPicture(initial)
}

func (r *registry) audioPicture(initial bool) {
	r.switchSetting(audioPictureSetting, "Show a picture with audio in Quick Look", initial)
}

// audioFileExt returns the extension of the file that writeAudio writes.
func audioFileExt(p *AudioPreview) string {
	if p.Picture != nil {
		return ".mov"
	}
	return ".wav"
}

func writeAudio(w io.Writer, p *AudioPreview) error {
	if p.Picture != nil {
		return writeMovie(w, p)
	}
	return writeWAV(w, p)
}

// writeWAV writes the audio as uncompressed 16-bit PCM.
func writeWAV(w io.Writer, p *AudioPreview) error {
	const (
		headerSize  = 44
		sampleSize  = 2
		formatPCM   = 1
		formatBytes = 16
	)
	if int64(len(p.Samples)) > (math.MaxUint32-headerSize)/sampleSize {
		return fmt.Errorf("%w: audio has %d samples", ErrTooLarge, len(p.Samples))
	}
	size := uint32(len(p.Samples) * sampleSize)
	frameSize := uint16(p.Channels * sampleSize)

	b := make([]byte, 0, headerSize)
	b = append(b, "RIFF"...)
	b = binary.LittleEndian.AppendUint32(b, headerSize-8+size)
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, formatBytes)
	b = binary.LittleEndian.AppendUint16(b, formatPCM)
	b = binary.LittleEndian.AppendUint16(b, uint16(p.Channels))
	b = binary.LittleEndian.AppendUint32(b, uint32(p.SampleRate))
	b = binary.LittleEndian.AppendUint32(b, uint32(p.SampleRate)*uint32(frameSize))
	b = binary.LittleEndian.AppendUint16(b, frameSize)
	b = binary.LittleEndian.AppendUint16(b, sampleSize*8)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, size)

	// Errors are kept until Flush.
	bw := bufio.NewWriterSize(w, 1<<20)
	bw.Write(b) //nolint:errcheck // returned by Flush
	var sample [sampleSize]byte
	for _, s := range p.Samples {
		binary.LittleEndian.PutUint16(sample[:], uint16(s))
		bw.Write(sample[:]) //nolint:errcheck // returned by Flush
	}
	return bw.Flush()
}
