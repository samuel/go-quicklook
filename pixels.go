package quicklook

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"
)

// pixelBudget limits the pixels that all running handlers decode at the same time. Handlers get
// their share in the order that they ask for it.
type pixelBudget struct {
	limit int64

	mu      sync.Mutex
	used    int64
	waiting []*pixelWaiter
}

type pixelWaiter struct {
	pixels int64
	ready  chan struct{} // closed when the pixels are reserved
}

// acquire waits until the pixels fit in the budget. They must not exceed the limit.
func (b *pixelBudget) acquire(done <-chan struct{}, pixels int64) bool {
	b.mu.Lock()
	w := &pixelWaiter{pixels: pixels, ready: make(chan struct{})}
	b.waiting = append(b.waiting, w)
	b.admit()
	b.mu.Unlock()

	select {
	case <-w.ready:
		return true
	case <-done:
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if i := slices.Index(b.waiting, w); i >= 0 {
		b.waiting = slices.Delete(b.waiting, i, i+1)
	} else {
		b.used -= pixels
	}
	b.admit()
	return false
}

func (b *pixelBudget) release(pixels int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used -= pixels
	b.admit()
}

// admit reserves pixels for the handlers that have waited longest. The caller holds mu.
func (b *pixelBudget) admit() {
	for len(b.waiting) > 0 && b.used+b.waiting[0].pixels <= b.limit {
		b.used += b.waiting[0].pixels
		close(b.waiting[0].ready)
		b.waiting = slices.Delete(b.waiting, 0, 1)
	}
}

type reservationKey struct{}

// reservation is the share of the budget that one request holds.
type reservation struct {
	budget  *pixelBudget
	ctx     context.Context // of the request
	timer   *time.Timer     // ends the request, nil when there's no limit
	timeout time.Duration

	mu       sync.Mutex
	pixels   int64
	released bool
}

// reserve waits for a share of the budget. Only the first call for a request waits, since two
// requests that each hold a share and wait for more could block each other.
//
// The wait doesn't count toward the time limit. It ends because the requests ahead of this one release
// their shares when they time out.
func (r *reservation) reserve(pixels int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.released || r.pixels > 0 {
		return context.Cause(r.ctx)
	}
	if r.timer != nil && !r.timer.Stop() {
		return context.DeadlineExceeded
	}
	if !r.budget.acquire(r.ctx.Done(), pixels) {
		return fmt.Errorf("quicklook: waiting for other images: %w", context.Cause(r.ctx))
	}
	r.pixels = pixels
	if r.timer != nil {
		r.timer.Reset(r.timeout)
	}
	return nil
}

func (r *reservation) release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.released && r.pixels > 0 {
		r.budget.release(r.pixels)
	}
	r.released = true
}
