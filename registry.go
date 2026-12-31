package quicklook

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"samuelks.com/quicklook/internal/settings"
)

var (
	// ErrNotSupported is returned when there's no handler for a content type, or the handler
	// doesn't provide what was requested.
	ErrNotSupported = errors.New("quicklook: not supported")
	// ErrTooLarge is returned when a file or image exceeds the [Limits].
	ErrTooLarge = errors.New("quicklook: too large")

	errNoPreview = errors.New("quicklook: handler returned no preview")
)

type limitsKey struct{}

// limitsFromContext returns the limits that apply to a running handler.
func limitsFromContext(ctx context.Context) Limits {
	l, _ := ctx.Value(limitsKey{}).(Limits)
	return l.withDefaults()
}

type registry struct {
	mu       sync.RWMutex
	handlers map[string]Handler
	settings []settings.Setting
	limits   Limits
	slots    *slots       // nil when there's no limit
	pixels   *pixelBudget // nil when there's no limit

	// onStuck is called when timed out handlers hold every slot, so no other handler can run.
	onStuck func()
	// loadSettings returns the values that the user chose. If it's nil then the defaults apply.
	loadSettings func() (map[string]string, error)
	// freeMemory is called after each handler, before another one can start.
	freeMemory func()
}

// slots limits the number of handlers that run at the same time.
type slots struct {
	sem chan struct{}

	mu    sync.Mutex
	stuck int // slots held by handlers that timed out
}

// slot is held by one handler. The zero value has no limit.
type slot struct {
	slots *slots
	state slotState // protected by slots.mu
}

type slotState int

const (
	slotRunning slotState = iota
	slotTimedOut
	slotReleased
)

// timeOut records that nothing waits for the handler. It returns true if that's so for every slot.
func (s *slot) timeOut() bool {
	if s.slots == nil {
		return false
	}
	s.slots.mu.Lock()
	defer s.slots.mu.Unlock()
	if s.state != slotRunning {
		return false
	}
	s.state = slotTimedOut
	s.slots.stuck++
	return s.slots.stuck == cap(s.slots.sem)
}

func (s *slot) release() {
	if s.slots == nil {
		return
	}
	s.slots.mu.Lock()
	if s.state == slotTimedOut {
		s.slots.stuck--
	}
	s.state = slotReleased
	s.slots.mu.Unlock()
	<-s.slots.sem
}

func newRegistry() *registry {
	r := &registry{handlers: make(map[string]Handler)}
	r.setLimits(Limits{})
	return r
}

func (r *registry) handle(contentType string, h Handler) {
	if contentType == "" {
		panic("quicklook: empty content type")
	}
	if h.Preview == nil && h.Thumbnail == nil {
		panic("quicklook: handler for " + contentType + " has no functions")
	}
	if h.Match != nil && h.Preview == nil {
		panic("quicklook: handler for " + contentType + " has Match without Preview")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.handlers[contentType]; ok {
		panic("quicklook: multiple handlers for " + contentType)
	}
	r.handlers[contentType] = h
}

func (r *registry) setLimits(l Limits) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.limits = l.withDefaults()
	r.slots, r.pixels = nil, nil
	if r.limits.Pixels > 0 {
		r.pixels = &pixelBudget{limit: r.limits.Pixels}
	}
	if r.limits.Concurrent > 0 {
		r.slots = &slots{sem: make(chan struct{}, r.limits.Concurrent)}
	}
}

func (r *registry) lookup(contentType string) Handler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.handlers[contentType]
}

func (r *registry) preview(ctx context.Context, req *Request) (Preview, error) {
	h := r.lookup(req.ContentType).Preview
	if h == nil {
		return nil, fmt.Errorf("%w: preview of %q", ErrNotSupported, req.ContentType)
	}
	return run(ctx, r, req, func(ctx context.Context) (Preview, error) {
		values := r.settingValues(ctx)
		ctx = context.WithValue(ctx, settingsKey{}, values)
		p, err := h(ctx, req)
		if err != nil {
			return nil, err
		}
		if p == nil {
			return nil, errNoPreview
		}
		if err := p.validate(); err != nil {
			return nil, err
		}
		switch p := p.(type) {
		case *AudioPreview:
			if p.Picture == nil {
				return p, nil
			}
			changed := *p
			if values[audioPictureSetting] == switchOff {
				changed.Picture = nil
			} else if limit := limitsFromContext(ctx).PreviewPixels; limit > 0 {
				changed.Picture = reduce(p.Picture, factorForPixels(p.Picture.Bounds(), limit))
			}
			return &changed, nil
		case *ImagePreview:
			scaled := *p
			choice := Enlarge(values[enlargeSetting])
			scaled.Image = enlarge(scaled.Image, choice.factor(scaled.Image.Bounds()))
			if limit := limitsFromContext(ctx).PreviewPixels; limit > 0 {
				scaled.Image = reduce(scaled.Image, factorForPixels(scaled.Image.Bounds(), limit))
			}
			if background := values[backgroundSetting]; background != "" && !opaque(scaled.Image) {
				recordSetting(ctx, backgroundSetting)
				scaled.Image = Background(background).draw(scaled.Image)
			}
			return &scaled, nil
		}
		return p, nil
	})
}

// match returns the content type of the first handler that recognizes a file by its contents, or an empty string.
func (r *registry) match(ctx context.Context, path string) string {
	for _, contentType := range r.contentTypes() {
		match := r.lookup(contentType).Match
		if match == nil {
			continue
		}
		req := &Request{Path: path, ContentType: contentType}
		ok, err := run(ctx, r, req, func(ctx context.Context) (bool, error) { return match(ctx, req), nil })
		if err != nil {
			slog.Error("Recognizing a file failed", "contentType", contentType, "err", err)
		}
		if ok {
			return contentType
		}
	}
	return ""
}

func (r *registry) thumbnail(ctx context.Context, req *ThumbnailRequest) (image.Image, error) {
	h := r.lookup(req.ContentType).Thumbnail
	if h == nil {
		return nil, fmt.Errorf("%w: thumbnail of %q", ErrNotSupported, req.ContentType)
	}
	if req.MaxWidth <= 0 || req.MaxHeight <= 0 {
		return nil, fmt.Errorf("quicklook: invalid thumbnail size %dx%d", req.MaxWidth, req.MaxHeight)
	}
	return run(ctx, r, &req.Request, func(ctx context.Context) (image.Image, error) {
		m, err := h(ctx, req)
		if err != nil {
			return nil, err
		}
		if err := validateImage(m); err != nil {
			return nil, err
		}
		return reduce(m, factorForSize(m.Bounds(), req.MaxWidth, req.MaxHeight)), nil
	})
}

// run calls fn with the limits applied and converts a panic to an error.
func run[T any](ctx context.Context, r *registry, req *Request, fn func(context.Context) (T, error)) (T, error) {
	r.mu.RLock()
	limits, slots, pixels := r.limits, r.slots, r.pixels
	r.mu.RUnlock()

	var zero T
	fi, err := os.Stat(req.Path)
	if err != nil {
		return zero, fmt.Errorf("quicklook: %w", err)
	}
	// The size of a directory says nothing about the size of a package's contents.
	if limits.FileSize > 0 && !fi.IsDir() && fi.Size() > limits.FileSize {
		return zero, fmt.Errorf("%w: file is %d bytes", ErrTooLarge, fi.Size())
	}

	ctx = context.WithValue(ctx, limitsKey{}, limits)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// A timer can start over after waiting for other handlers, unlike the deadline of a context.
	var timer *time.Timer
	if limits.Time > 0 {
		timer = time.AfterFunc(limits.Time, func() { cancel(context.DeadlineExceeded) })
		defer timer.Stop()
	}

	if slots != nil {
		select {
		case slots.sem <- struct{}{}:
		case <-ctx.Done():
			return zero, fmt.Errorf("quicklook: waiting for other files: %w", context.Cause(ctx))
		}
		if timer != nil && timer.Stop() {
			timer.Reset(limits.Time)
		}
	}

	held := &slot{slots: slots}
	reserved := &reservation{budget: pixels, ctx: ctx, timer: timer, timeout: limits.Time}
	if pixels != nil {
		ctx = context.WithValue(ctx, reservationKey{}, reserved)
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		// The slot is held until the handler returns, even after a timeout, to bound memory.
		defer held.release()
		defer reserved.release()
		var res result
		defer func() {
			if p := recover(); p != nil {
				slog.Error("Handler panicked", "contentType", req.ContentType, "panic", p, "stack", string(debug.Stack()))
				res = result{err: fmt.Errorf("quicklook: handler panicked: %v", p)}
			}
			if r.freeMemory != nil {
				r.freeMemory()
			}
			done <- res
		}()
		res.value, res.err = fn(ctx)
	}()

	select {
	case res := <-done:
		if res.err != nil && ctx.Err() != nil {
			return zero, fmt.Errorf("quicklook: waiting for handler: %w", context.Cause(ctx))
		}
		return res.value, res.err
	case <-ctx.Done():
		// Otherwise a stuck handler would keep others from decoding.
		reserved.release()
		if held.timeOut() && r.onStuck != nil {
			r.onStuck()
		}
		return zero, fmt.Errorf("quicklook: waiting for handler: %w", context.Cause(ctx))
	}
}
