package quicklook

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"samuelks.com/quicklook/internal/shim"
)

const testType = "com.example.test"

func writeFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func pngFile(t *testing.T, m image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, m); err != nil {
		t.Fatal(err)
	}
	return writeFile(t, "image.png", buf.Bytes())
}

func previewOnly(fn func(context.Context, *Request) (Preview, error)) *registry {
	r := newRegistry()
	r.handle(testType, Handler{Preview: fn})
	return r
}

func TestImageHandler(t *testing.T) {
	r := newRegistry()
	r.handle(testType, ImageHandler(png.Decode, png.DecodeConfig))
	path := pngFile(t, image.NewGray(image.Rect(0, 0, 1000, 500)))

	p, err := r.preview(t.Context(), &Request{Path: path, ContentType: testType})
	if err != nil {
		t.Fatal(err)
	}
	ip, ok := p.(*ImagePreview)
	if !ok {
		t.Fatalf("got %T", p)
	}
	if want := "1000×500 • Gray • image.png"; ip.Title != want {
		t.Errorf("title = %q, want %q", ip.Title, want)
	}
	if got := ip.Image.Bounds().Size(); got != image.Pt(1000, 500) {
		t.Errorf("preview size = %v", got)
	}

	m, err := r.thumbnail(t.Context(), &ThumbnailRequest{
		Request: Request{Path: path, ContentType: testType}, MaxWidth: 300, MaxHeight: 300,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Bounds().Size(); got != image.Pt(334, 167) {
		t.Errorf("thumbnail size = %v", got)
	}
}

func TestImageLimits(t *testing.T) {
	path := pngFile(t, image.NewGray(image.Rect(0, 0, 100, 100)))
	req := &Request{Path: path, ContentType: testType}

	r := newRegistry()
	r.handle(testType, ImageHandler(png.Decode, png.DecodeConfig))
	r.setLimits(Limits{Pixels: 9999})
	if _, err := r.preview(t.Context(), req); !errors.Is(err, ErrTooLarge) {
		t.Errorf("pixel limit: got %v", err)
	}
	r.setLimits(Limits{FileSize: 10})
	if _, err := r.preview(t.Context(), req); !errors.Is(err, ErrTooLarge) {
		t.Errorf("file size limit: got %v", err)
	}
	r.setLimits(Limits{Pixels: -1, FileSize: -1, PreviewPixels: 2500})
	p, err := r.preview(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	ip := p.(*ImagePreview)
	if got := ip.Image.Bounds().Size(); got != image.Pt(50, 50) {
		t.Errorf("reduced preview size = %v", got)
	}
	if !strings.HasPrefix(ip.Title, "100×100") {
		t.Errorf("title = %q, want the original size", ip.Title)
	}
}

func TestCheckPixelsOverflow(t *testing.T) {
	const huge = 1<<62 - 1
	if err := (Limits{}).withDefaults().checkPixels(huge, huge); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v", err)
	}
}

func TestHandlerFailures(t *testing.T) {
	path := writeFile(t, "a", []byte("x"))
	failure := errors.New("failure")
	var nilImage *ImagePreview
	for name, tc := range map[string]struct {
		preview Preview
		err     error
		want    string
	}{
		"error":       {err: failure, want: "failure"},
		"nil":         {want: "no preview"},
		"typed nil":   {preview: nilImage, want: "no preview"},
		"no image":    {preview: &ImagePreview{}, want: "no image"},
		"empty image": {preview: &ImagePreview{Image: &image.RGBA{}}, want: "empty"},
		"no rate":     {preview: &AudioPreview{Channels: 1, Samples: []int16{0}}, want: "sample rate"},
		"high rate":   {preview: &AudioPreview{SampleRate: 1e6 + 1, Channels: 1, Samples: []int16{0}}, want: "sample rate"},
		"channels":    {preview: &AudioPreview{SampleRate: 1, Channels: 3, Samples: []int16{0, 0, 0}}, want: "3 channels"},
		"no samples":  {preview: &AudioPreview{SampleRate: 1, Channels: 1}, want: "audio is empty"},
		"partial":     {preview: &AudioPreview{SampleRate: 1, Channels: 2, Samples: []int16{0}}, want: "partial frame"},
		"empty picture": {
			preview: &AudioPreview{SampleRate: 1, Channels: 1, Samples: []int16{0}, Picture: &image.RGBA{}},
			want:    "image is empty",
		},
		"no type": {preview: &DataPreview{}, want: "content type"},
		"no path": {preview: &FilePreview{}, want: "no path"},
	} {
		t.Run(name, func(t *testing.T) {
			r := previewOnly(func(context.Context, *Request) (Preview, error) { return tc.preview, tc.err })
			_, err := r.preview(t.Context(), &Request{Path: path, ContentType: testType})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPanicReleasesSlot(t *testing.T) {
	path := writeFile(t, "a", []byte("x"))
	r := previewOnly(func(context.Context, *Request) (Preview, error) { panic("oops") })
	r.setLimits(Limits{Concurrent: 1, Time: 5 * time.Second})
	for range 3 {
		_, err := r.preview(t.Context(), &Request{Path: path, ContentType: testType})
		if err == nil || !strings.Contains(err.Error(), "oops") {
			t.Fatalf("got %v", err)
		}
	}
}

func TestTimeoutAndConcurrency(t *testing.T) {
	path := writeFile(t, "a", []byte("x"))
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		r := previewOnly(func(context.Context, *Request) (Preview, error) {
			calls.Add(1)
			time.Sleep(3 * time.Second) // ignores the context
			return &DataPreview{ContentType: TypePlainText}, nil
		})
		r.setLimits(Limits{Concurrent: 1, Time: time.Second})
		req := &Request{Path: path, ContentType: testType}
		for range 2 {
			if _, err := r.preview(t.Context(), req); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("got %v", err)
			}
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("%d handlers ran, want 1 because the first still holds the slot", n)
		}
		time.Sleep(2 * time.Second)
		r.setLimits(Limits{Concurrent: 1, Time: 5 * time.Second})
		if _, err := r.preview(t.Context(), req); err != nil {
			t.Error(err)
		}
	})
}

func TestPixelBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		r := newRegistry()
		r.setLimits(Limits{Pixels: 100, Time: time.Minute})
		var decoding, most, freed int
		var mu sync.Mutex
		r.freeMemory = func() {
			mu.Lock()
			defer mu.Unlock()
			freed++
		}
		r.handle("test", Handler{Thumbnail: func(ctx context.Context, req *ThumbnailRequest) (image.Image, error) {
			// The second call must not wait for more.
			for range 2 {
				if err := CheckImageSize(ctx, req.MaxWidth, 1); err != nil {
					return nil, err
				}
			}
			mu.Lock()
			decoding += req.MaxWidth
			most = max(most, decoding)
			mu.Unlock()
			time.Sleep(time.Second)
			mu.Lock()
			decoding -= req.MaxWidth
			mu.Unlock()
			return image.NewRGBA(image.Rect(0, 0, 1, 1)), nil
		}})
		get := func(width int) error {
			_, err := r.thumbnail(t.Context(), &ThumbnailRequest{Request: Request{Path: path, ContentType: "test"}, MaxWidth: width, MaxHeight: 1})
			return err
		}
		all := func(widths ...int) time.Duration {
			start := time.Now()
			var wg sync.WaitGroup
			for _, width := range widths {
				wg.Go(func() {
					if err := get(width); err != nil {
						t.Errorf("width %d: %v", width, err)
					}
				})
			}
			wg.Wait()
			return time.Since(start)
		}
		if got := all(25, 25, 25, 25); got != time.Second || most != 100 {
			t.Errorf("small images took %v with up to %d pixels, want 1s with 100", got, most)
		}
		if got := all(100, 100, 100); got != 3*time.Second || most != 100 {
			t.Errorf("large images took %v with up to %d pixels, want 3s with 100", got, most)
		}
		if freed != 7 {
			t.Errorf("freed memory %d times, want 7", freed)
		}
		// Waiting doesn't count toward the time limit, neither for pixels nor for one of the 4 slots.
		r.mu.Lock()
		r.limits.Time = 1500 * time.Millisecond
		r.mu.Unlock()
		if got := all(100, 100, 100, 100, 100); got != 5*time.Second {
			t.Errorf("large images took %v, want 5s", got)
		}
		if err := get(101); !errors.Is(err, ErrTooLarge) {
			t.Errorf("got %v, want ErrTooLarge", err)
		}
	})
}

func TestPixelBudgetAfterTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		r := newRegistry()
		r.setLimits(Limits{Pixels: 100, Time: time.Second})
		stuck := make(chan struct{})
		r.handle("stuck", Handler{Thumbnail: func(ctx context.Context, _ *ThumbnailRequest) (image.Image, error) {
			if err := CheckImageSize(ctx, 100, 1); err != nil {
				return nil, err
			}
			<-stuck
			return nil, errors.New("stuck")
		}})
		r.handle("test", Handler{Thumbnail: func(ctx context.Context, _ *ThumbnailRequest) (image.Image, error) {
			if err := CheckImageSize(ctx, 100, 1); err != nil {
				return nil, err
			}
			return image.NewRGBA(image.Rect(0, 0, 1, 1)), nil
		}})
		get := func(contentType string) error {
			_, err := r.thumbnail(t.Context(), &ThumbnailRequest{Request: Request{Path: path, ContentType: contentType}, MaxWidth: 1, MaxHeight: 1})
			return err
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if err := get("stuck"); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("stuck: %v", err)
			}
		})
		time.Sleep(time.Millisecond)
		// This one starts to wait while the pixels are held, and gets them when the other times out.
		if err := get("test"); err != nil {
			t.Errorf("waiting: %v", err)
		}
		synctest.Wait() // the stuck handler is still running
		r.pixels.mu.Lock()
		if r.pixels.used != 0 {
			t.Errorf("%d pixels used after the timeout, want 0", r.pixels.used)
		}
		r.pixels.mu.Unlock()
		wg.Wait()
		if err := get("test"); err != nil {
			t.Errorf("after the timeout: %v", err)
		}
		close(stuck)
		synctest.Wait()
		if r.pixels.used != 0 || len(r.pixels.waiting) != 0 {
			t.Errorf("%d pixels used and %d waiting, want 0", r.pixels.used, len(r.pixels.waiting))
		}
	})
}

func TestStuckHandlers(t *testing.T) {
	path := writeFile(t, "a", []byte("x"))
	synctest.Test(t, func(t *testing.T) {
		delay := 3 * time.Second
		r := previewOnly(func(context.Context, *Request) (Preview, error) {
			time.Sleep(delay)
			return &DataPreview{ContentType: TypePlainText}, nil
		})
		r.setLimits(Limits{Concurrent: 2, Time: time.Second})
		stuck := 0
		r.onStuck = func() { stuck++ }
		request := func() {
			if _, err := r.preview(t.Context(), &Request{Path: path, ContentType: testType}); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("got %v", err)
			}
		}
		// The first handler returns before the second times out.
		request()
		time.Sleep(3 * time.Second)
		request()
		if stuck != 0 {
			t.Error("reported as stuck with a free slot")
		}
		request()
		if stuck != 1 {
			t.Errorf("reported %d times, want 1", stuck)
		}
		time.Sleep(delay)
	})
}

func TestNotSupported(t *testing.T) {
	r := previewOnly(func(context.Context, *Request) (Preview, error) { return nil, nil })
	if _, err := r.preview(t.Context(), &Request{ContentType: "other"}); !errors.Is(err, ErrNotSupported) {
		t.Errorf("preview: got %v", err)
	}
	_, err := r.thumbnail(t.Context(), &ThumbnailRequest{Request: Request{ContentType: testType}, MaxWidth: 1, MaxHeight: 1})
	if !errors.Is(err, ErrNotSupported) {
		t.Errorf("thumbnail: got %v", err)
	}
	ext := &shim.Extension{Point: shim.PointThumbnail, ContentTypes: []string{testType}}
	if got := r.missing(ext); !slices.Equal(got, []string{testType}) {
		t.Errorf("missing thumbnail handlers = %v", got)
	}
	ext.Point = shim.PointPreview
	if got := r.missing(ext); got != nil {
		t.Errorf("missing preview handlers = %v", got)
	}
}

func TestMatch(t *testing.T) {
	r := newRegistry()
	preview := func(context.Context, *Request) (Preview, error) { return nil, nil }
	r.handle("a.unsure", Handler{Preview: preview})
	r.handle("b.panics", Handler{Preview: preview, Match: func(context.Context, *Request) bool { panic("test") }})
	r.handle("c.match", Handler{Preview: preview, Match: func(_ context.Context, req *Request) bool {
		b, err := os.ReadFile(req.Path)
		return err == nil && string(b) == "c" && req.ContentType == "c.match"
	}})
	for content, want := range map[string]string{"c": "c.match", "x": ""} {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := r.match(t.Context(), path); got != want {
			t.Errorf("%q: got %q, want %q", content, got, want)
		}
	}
}

func TestReduce(t *testing.T) {
	// The bounds don't start at zero and aren't a multiple of the factor.
	m := image.NewNRGBA(image.Rect(10, 20, 15, 23))
	for y := 20; y < 23; y++ {
		for x := 10; x < 15; x++ {
			m.Set(x, y, color.NRGBA{R: uint8((x - 10) * 10), G: uint8((y - 20) * 10), B: 7, A: 255})
		}
	}
	got := reduce(m, 2)
	if got.Bounds() != image.Rect(0, 0, 3, 2) {
		t.Fatalf("bounds = %v", got.Bounds())
	}
	for _, tc := range []struct {
		x, y int
		want color.RGBA
	}{
		{0, 0, color.RGBA{5, 5, 7, 255}},
		{1, 0, color.RGBA{25, 5, 7, 255}},
		{2, 0, color.RGBA{40, 5, 7, 255}},
		{0, 1, color.RGBA{5, 20, 7, 255}},
		{2, 1, color.RGBA{40, 20, 7, 255}},
	} {
		if c := got.At(tc.x, tc.y); c != tc.want {
			t.Errorf("(%d, %d) = %v, want %v", tc.x, tc.y, c, tc.want)
		}
	}
}

func TestShimImage(t *testing.T) {
	fill := color.NRGBA{R: 200, G: 100, B: 50, A: 128}
	rgba := image.NewRGBA(image.Rect(0, 0, 8, 8))
	nrgba := image.NewNRGBA(rgba.Rect)
	paletted := image.NewPaletted(rgba.Rect, color.Palette{color.Black, fill})
	for y := range 8 {
		for x := range 8 {
			rgba.Set(x, y, fill)
			nrgba.Set(x, y, fill)
			paletted.Set(x, y, fill)
		}
	}
	sub := image.Rect(2, 2, 5, 8)
	for name, tc := range map[string]struct {
		image         image.Image
		premultiplied bool
	}{
		"rgba":     {rgba, true},
		"nrgba":    {nrgba, false},
		"paletted": {paletted, true},
		"subimage": {nrgba.SubImage(sub), true},
	} {
		t.Run(name, func(t *testing.T) {
			got := shimImage(tc.image)
			size := tc.image.Bounds().Size()
			if got.Width != size.X || got.Height != size.Y || len(got.Pix) < got.Stride*got.Height {
				t.Fatalf("got %dx%d, stride %d, %d bytes", got.Width, got.Height, got.Stride, len(got.Pix))
			}
			if got.Premultiplied != tc.premultiplied {
				t.Errorf("premultiplied = %v", got.Premultiplied)
			}
			want := []byte{200, 100, 50, 128}
			if tc.premultiplied {
				want = []byte{100, 50, 25, 128}
			}
			last := (got.Height-1)*got.Stride + (got.Width-1)*4
			if !bytes.Equal(got.Pix[last:last+4], want) {
				t.Errorf("last pixel = %v, want %v", got.Pix[last:last+4], want)
			}
		})
	}
}

func TestHandlePanics(t *testing.T) {
	r := newRegistry()
	h := Handler{Preview: func(context.Context, *Request) (Preview, error) { return nil, nil }}
	r.handle(testType, h)
	for name, fn := range map[string]func(){
		"duplicate":    func() { r.handle(testType, h) },
		"empty type":   func() { r.handle("", h) },
		"no functions": func() { r.handle("other", Handler{}) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("expected a panic")
				}
			}()
			fn()
		})
	}
}
