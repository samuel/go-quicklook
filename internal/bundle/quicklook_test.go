package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var quickLook = flag.Bool("quicklook", false, "install a test app and use it in Quick Look")

// TestQuickLook installs an app in ~/Applications, gets previews and thumbnails from it through macOS,
// and uninstalls it.
func TestQuickLook(t *testing.T) {
	if !*quickLook {
		t.Skip("requires -quicklook")
	}
	b, err := NewBuilder("testdata/quicklook", t.Output())
	if err != nil {
		t.Fatal(err)
	}
	thumbnailer := compileTool(t, "thumbnail", "AppKit", "QuickLookThumbnailing")
	previewer := compileTool(t, "preview", "AppKit", "Quartz", "WebKit")
	panel := compileTool(t, "panel", "AppKit", "Quartz")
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

	// newFile returns the path of a new file, since macOS caches the results.
	newFile := func(t *testing.T, action string) string {
		t.Helper()
		content, err := json.Marshal(map[string]string{"Action": action, "Path": other, "Address": server.Addr().String()})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), action+".goqltest")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	thumbnail := func(t *testing.T, action string, size int) (*image.RGBA, error) {
		t.Helper()
		path := newFile(t, action)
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

	for _, tc := range []struct {
		action, want string
		check        func(*testing.T, image.Image)
	}{
		{"text", "text plain \u00fcnicode", nil},
		{"file", "text a file", nil},
		{"html", "html a page 64", nil},
		{"image", "remote", checkImagePreview},
		{"image open", "remote", checkImagePreview},
		{"files", "text 0 files", nil},
		{"pdf", "remote", checkPDFPreview},
		{"error", "none", nil},
		{"panic", "none", nil},
		{"invalid", "none", nil},
		{"text", "text plain \u00fcnicode", nil}, // still works after the failures
	} {
		t.Run("preview "+tc.action, func(t *testing.T) {
			picture := filepath.Join(t.ArtifactDir(), tc.action+".png")
			start := time.Now()
			action, open := strings.CutSuffix(tc.action, " open")
			args := []string{newFile(t, action), picture}
			if open {
				args = append(args, "2")
			}
			got, err := output(t.Context(), previewer, args...)
			t.Logf("took %v", time.Since(start).Round(time.Millisecond))
			// The process of the last preview can take a moment to end.
			for i := 0; i < 10 && tc.action == "files" && strings.TrimSpace(got) != tc.want; i++ {
				time.Sleep(time.Second)
				got, err = output(t.Context(), previewer, newFile(t, tc.action), picture)
			}
			if got = strings.TrimSpace(got); err != nil || got != tc.want {
				t.Errorf("got %q, %v, want %q", got, err, tc.want)
				return
			}
			if tc.check != nil {
				tc.check(t, readPicture(t, picture))
			}
		})
	}
	if v := os.Getenv("STRESS"); v != "" {
		limit, err := time.ParseDuration(v)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.ArtifactDir()
		plain := filepath.Join(dir, "plain.tiff")
		pic := filepath.Join(dir, "plain.png")
		f, _ := os.Create(pic)
		m := image.NewRGBA(image.Rect(0, 0, 512, 256))
		for i := range m.Pix {
			m.Pix[i] = byte(i%4/3*255 | i/4%512/2)
		}
		_ = png.Encode(f, m)
		_ = f.Close()
		if _, err := output(t.Context(), "sips", "-s", "format", "tiff", pic, "--out", plain); err != nil {
			t.Fatal(err)
		}
		plainData, err := os.ReadFile(plain)
		if err != nil {
			t.Fatal(err)
		}
		kinds := []string{"image", "drawn", "pdf", "plain"}
		for start, i := time.Now(), 0; time.Since(start) < limit; i++ {
			for k := range kinds {
				kind := kinds[(i+k)%len(kinds)]
				t.Run(fmt.Sprintf("stress %s %d", kind, i), func(t *testing.T) {
					path := ""
					if kind == "plain" {
						path = filepath.Join(t.TempDir(), "plain.tiff")
						if err := os.WriteFile(path, plainData, 0o600); err != nil {
							t.Fatal(err)
						}
					} else {
						path = newFile(t, kind)
					}
					start := time.Now()
					got, err := output(t.Context(), previewer, path, filepath.Join(t.TempDir(), "x.png"))
					took := time.Since(start)
					got = strings.TrimSpace(got)
					ok := err == nil && got == "remote"
					t.Logf("STRESS %s %.2f %v", kind, took.Seconds(), ok)
					if !ok {
						t.Errorf("got %q, %v", got, err)
						log, err := exec.CommandContext(t.Context(), "/usr/bin/log", "show", "--info", "--debug", "--style", "compact",
							"--start", start.Add(-3*time.Second).Format("2006-01-02 15:04:05"), "--end", start.Add(20*time.Second).Format("2006-01-02 15:04:05")).Output()
						t.Log(len(log), err)
						_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%d.log", kind, i)), log, 0o600)
					}
				})
			}
		}
	}
	t.Run("window size", func(t *testing.T) {
		if _, err := output(t.Context(), panel, newFile(t, "image"), "512"); err != nil {
			t.Error(err)
		}
	})
}

// compileTool compiles testdata/NAME.m and returns the path of the program.
func compileTool(t *testing.T, name string, frameworks ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	args := []string{"-fobjc-arc", "-Wall", "-o", path, filepath.Join("testdata", name+".m")}
	for _, f := range frameworks {
		args = append(args, "-framework", f)
	}
	if _, err := output(t.Context(), "clang", args...); err != nil {
		t.Fatal(err)
	}
	return path
}

// checkQuadrants checks a thumbnail of the test app's image, which is twice as wide as it's high.
func checkQuadrants(t *testing.T, m *image.RGBA, width int) {
	t.Helper()
	if want := image.Pt(width, width/2); m.Rect.Size() != want {
		t.Fatalf("size = %v, want %v", m.Rect.Size(), want)
	}
	same := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 3 }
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
		if !same(got.R, q.want.R) || !same(got.G, q.want.G) || !same(got.B, q.want.B) || !same(got.A, q.want.A) {
			t.Errorf("quadrant (%d, %d) = %v, want %v", q.x/2, q.y/2, got, q.want)
		}
	}
}

// readPicture reads the picture of a preview. It skips the test if there isn't one, which is when this
// process isn't allowed to record the screen.
func readPicture(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && os.Getenv("CI") == "" {
		t.Skip("accepted, but checking its pixels requires permission to record the screen")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // only read
	m, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// checkImagePreview checks a picture of a preview of the test app's image. Quick Look chooses its position,
// size, and background.
func checkImagePreview(t *testing.T, m image.Image) {
	t.Helper()
	red := findColor(t, m, color.RGBA{R: 200, A: 255})
	green := findColor(t, m, color.RGBA{G: 150, A: 255})
	blue := findColor(t, m, color.RGBA{B: 100, A: 255})
	if t.Failed() {
		return
	}
	size := red.Size()
	if !near(size.X, 2*size.Y) {
		t.Errorf("red quadrant is %v, want twice as wide as it's high", size)
	}
	for _, q := range []struct {
		name      string
		got, want image.Rectangle
	}{
		{"green", green, red.Add(image.Pt(size.X, 0))},
		{"blue", blue, red.Add(image.Pt(0, size.Y))},
	} {
		if !near(q.got.Min.X, q.want.Min.X) || !near(q.got.Min.Y, q.want.Min.Y) ||
			!near(q.got.Max.X, q.want.Max.X) || !near(q.got.Max.Y, q.want.Max.Y) {
			t.Errorf("%s quadrant is at %v, want %v", q.name, q.got, q.want)
		}
	}
	// The last quadrant is transparent, so it's the same as what's next to the image.
	center := red.Max.Add(size.Div(2))
	outside := image.Pt(center.X, red.Max.Y+size.Y+size.Y/4)
	if !outside.In(m.Bounds()) {
		outside = image.Pt(red.Max.X+size.X+size.X/4, center.Y)
	}
	if !outside.In(m.Bounds()) {
		t.Fatalf("the image at %v fills the picture", red)
	}
	if got, want := m.At(center.X, center.Y), m.At(outside.X, outside.Y); !similar(got, want) {
		t.Errorf("transparent quadrant = %v, want the background %v", got, want)
	}
}

// checkPDFPreview checks a picture of a preview of the test app's PDF, a white page with a red square.
func checkPDFPreview(t *testing.T, m image.Image) {
	t.Helper()
	red := findColor(t, m, color.RGBA{R: 255, A: 255})
	if t.Failed() {
		return
	}
	size := red.Size()
	if !near(size.X, size.Y) {
		t.Errorf("red square is %v", size)
	}
	// The page extends past the square by half of its size on each side.
	for _, p := range []image.Point{
		{X: red.Min.X - size.X/4, Y: red.Min.Y + size.Y/2},
		{X: red.Max.X + size.X/4, Y: red.Min.Y + size.Y/2},
	} {
		if got := m.At(p.X, p.Y); !similar(got, color.White) {
			t.Errorf("page at %v = %v, want white", p, got)
		}
	}
}

// findColor returns the bounds of the pixels that have a color, which has to fill them.
func findColor(t *testing.T, m image.Image, c color.Color) image.Rectangle {
	t.Helper()
	var r image.Rectangle
	var n int
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if similar(m.At(x, y), c) {
				r = r.Union(image.Rect(x, y, x+1, y+1))
				n++
			}
		}
	}
	if area := r.Dx() * r.Dy(); n < 100 || n < area*9/10 {
		t.Errorf("%d pixels in %v have the color %v, want a filled rectangle", n, r, c)
	}
	return r
}

// near allows for slightly blurred edges.
func near(a, b int) bool { return max(a, b)-min(a, b) <= 4 }

// similar allows for the color profile of the display.
func similar(a, b color.Color) bool {
	const tolerance = 8 * 0x101
	r1, g1, b1, _ := a.RGBA()
	r2, g2, b2, _ := b.RGBA()
	return max(r1, r2)-min(r1, r2) <= tolerance && max(g1, g2)-min(g1, g2) <= tolerance && max(b1, b2)-min(b1, b2) <= tolerance
}
