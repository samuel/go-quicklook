package quicklook

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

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
