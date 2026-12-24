package bundle

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var quickLook = flag.Bool("quicklook", false, "install a test app and use it in Quick Look")

// TestQuickLook installs an app in ~/Applications, gets thumbnails from it through macOS, and
// uninstalls it.
func TestQuickLook(t *testing.T) {
	if !*quickLook {
		t.Skip("requires -quicklook")
	}
	b, err := NewBuilder("testdata/quicklook", t.Output())
	if err != nil {
		t.Fatal(err)
	}
	thumbnailer := filepath.Join(t.TempDir(), "thumbnail")
	if _, err := output(t.Context(), "clang", "-fobjc-arc", "-Wall", "-framework", "AppKit", "-framework", "QuickLookThumbnailing",
		"-o", thumbnailer, "testdata/thumbnail.m"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// The context of the test is already canceled.
		if removed, err := b.Uninstall(context.Background()); err != nil || !removed {
			t.Errorf("uninstall = %t, %v", removed, err)
		}
	})
	if _, err := b.Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	if problems, err := b.Doctor(t.Context(), t.Output(), ""); err != nil || problems != 0 {
		t.Errorf("doctor found %d problems, %v", problems, err)
	}

	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() }) //nolint:errcheck // nothing uses it anymore
	dir := t.TempDir()
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	thumbnail := func(t *testing.T, action string, size int) (*image.RGBA, error) {
		t.Helper()
		content, err := json.Marshal(map[string]string{"Action": action, "Path": other, "Address": server.Addr().String()})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), action+".goqltest")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		out, err := output(t.Context(), thumbnailer, path, strconv.Itoa(size), path+".rgba")
		t.Logf("%s took %v", action, time.Since(start).Round(time.Millisecond))
		if err != nil {
			return nil, err
		}
		var w, h int
		if _, err := fmt.Sscan(out, &w, &h); err != nil {
			t.Fatal(err)
		}
		m := image.NewRGBA(image.Rect(0, 0, w, h))
		if m.Pix, err = os.ReadFile(path + ".rgba"); err != nil {
			t.Fatal(err)
		}
		return m, nil
	}

	for _, size := range []int{256, 16} { // enlarged and reduced
		t.Run(fmt.Sprintf("image %d", size), func(t *testing.T) {
			m, err := thumbnail(t, "image", size)
			if err != nil {
				t.Fatal(err)
			}
			checkQuadrants(t, m, size*2)
		})
	}
	t.Run("sandbox", func(t *testing.T) {
		if _, err := thumbnail(t, "sandbox", 64); err != nil {
			t.Error(err)
		}
	})
	t.Run("failures", func(t *testing.T) {
		for _, action := range []string{"error", "panic"} {
			if _, err := thumbnail(t, action, 64); err == nil || !strings.Contains(err.Error(), "QLThumbnailErrorDomain") {
				t.Errorf("%s: got %v", action, err)
			}
		}
		if _, err := thumbnail(t, "image", 64); err != nil {
			t.Errorf("after failures: %v", err)
		}
	})
}

// checkQuadrants checks a thumbnail of the test app's image, which is twice as wide as it's high.
func checkQuadrants(t *testing.T, m *image.RGBA, width int) {
	t.Helper()
	if want := image.Pt(width, width/2); m.Rect.Size() != want {
		t.Fatalf("size = %v, want %v", m.Rect.Size(), want)
	}
	near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 3 }
	for _, q := range []struct {
		x, y int // in quarters of the size
		want color.RGBA
	}{
		{1, 1, color.RGBA{R: 200, A: 255}},
		{3, 1, color.RGBA{G: 150, A: 255}},
		{1, 3, color.RGBA{B: 100, A: 255}},
		{3, 3, color.RGBA{}},
	} {
		got := m.RGBAAt(q.x*width/4, q.y*width/8)
		if !near(got.R, q.want.R) || !near(got.G, q.want.G) || !near(got.B, q.want.B) || !near(got.A, q.want.A) {
			t.Errorf("quadrant (%d, %d) = %v, want %v", q.x/2, q.y/2, got, q.want)
		}
	}
}
