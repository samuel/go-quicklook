package quicklook

import (
	"context"
	"fmt"
	"time"
)

// Limits bounds the work done for a file, since Quick Look opens files without the user asking.
// A zero field uses the default and a negative field means no limit.
type Limits struct {
	// FileSize is the largest file passed to a handler in bytes. The default is 256 MiB.
	FileSize int64
	// Pixels is the largest image to decode. The default is 100 million.
	Pixels int64
	// PreviewPixels is the size above which an image preview is reduced. The default is 24
	// million.
	PreviewPixels int64
	// Time is how long to wait for a handler. The default is 15 seconds.
	Time time.Duration
	// Concurrent is the number of handlers that run at the same time. The default is 4.
	Concurrent int
}

// CheckImageSize returns [ErrTooLarge] if an image exceeds the pixel limit. Handlers that create
// images from a file's contents should call it with their context before allocating the image.
// [ImageHandler] already does.
func CheckImageSize(ctx context.Context, width, height int) error {
	return limitsFromContext(ctx).checkPixels(width, height)
}

func (l Limits) withDefaults() Limits {
	if l.FileSize == 0 {
		l.FileSize = 256 << 20
	}
	if l.Pixels == 0 {
		l.Pixels = 100_000_000
	}
	if l.PreviewPixels == 0 {
		l.PreviewPixels = 24_000_000
	}
	if l.Time == 0 {
		l.Time = 15 * time.Second
	}
	if l.Concurrent == 0 {
		l.Concurrent = 4
	}
	return l
}

func (l Limits) checkPixels(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("quicklook: invalid image size %dx%d", width, height)
	}
	// Dividing avoids overflow.
	if l.Pixels > 0 && int64(width) > l.Pixels/int64(height) {
		return fmt.Errorf("%w: image is %dx%d", ErrTooLarge, width, height)
	}
	return nil
}
