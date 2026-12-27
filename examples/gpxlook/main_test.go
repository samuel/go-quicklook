package main

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"samuelks.com/quicklook"
)

const contentType = "com.topografix.gpx"

func TestPreview(t *testing.T) {
	p, err := quicklook.Render(t.Context(), "testdata/loop.gpx", contentType)
	if err != nil {
		t.Fatal(err)
	}
	dp := p.(*quicklook.DataPreview)
	html := string(dp.Data)
	for _, want := range []string{
		"<h1>Loop &lt;b&gt;&amp; back</h1>", `src="cid:track"`, "<dd>121</dd>", "<dd>2h0m0s</dd>", "Center (40.00000, -105.00000)",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
	if _, err := png.Decode(bytes.NewReader(dp.Attachments["track"].Data)); err != nil {
		t.Errorf("track image: %v", err)
	}
}

func TestUnits(t *testing.T) {
	for value, want := range map[string]string{"metric": "<dd>10.84 km</dd>", "imperial": "<dd>4937 ft to 5561 ft</dd>"} {
		p, err := quicklook.Render(units.With(t.Context(), value), "testdata/loop.gpx", contentType)
		if err != nil {
			t.Fatal(err)
		}
		if html := string(p.(*quicklook.DataPreview).Data); !strings.Contains(html, want) {
			t.Errorf("%s: missing %q in:\n%s", value, want, html)
		}
	}
}

func TestThumbnail(t *testing.T) {
	m, err := quicklook.RenderThumbnail(t.Context(), "testdata/loop.gpx", contentType, 128, 64)
	if err != nil {
		t.Fatal(err)
	}
	if b := m.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Errorf("size = %v", b.Size())
	}
}

func TestOtherFiles(t *testing.T) {
	for name, tc := range map[string]struct {
		body         string
		preview      string // expected in the HTML, or empty for an error
		hasThumbnail bool
	}{
		"empty":        {`<gpx></gpx>`, "<h1>a.gpx</h1>", false},
		"waypoint":     {`<gpx><wpt lat="1" lon="2"/></gpx>`, "Unnamed (1.00000, 2.00000)", false},
		"one location": {`<gpx><rte><name>R</name><rtept lat="1" lon="2"/></rte></gpx>`, "<h1>R</h1>", true},
		"invalid":      {`<gpx><rte><rtept lat="NaN" lon="2"/><rtept lat="1" lon="999"/></rte></gpx>`, "<h1>a.gpx</h1>", false},
		"not gpx":      {`<html></html>`, "", false},
		"truncated":    {`<gpx><rte>`, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.gpx")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			p, err := quicklook.Render(t.Context(), path, contentType)
			if tc.preview == "" {
				if err == nil {
					t.Error("expected an error")
				}
			} else if err != nil {
				t.Error(err)
			} else if html := string(p.(*quicklook.DataPreview).Data); !strings.Contains(html, tc.preview) {
				t.Errorf("missing %q in:\n%s", tc.preview, html)
			}
			if _, err := quicklook.RenderThumbnail(t.Context(), path, contentType, 64, 64); (err == nil) != tc.hasThumbnail {
				t.Errorf("thumbnail: %v", err)
			}
		})
	}
}

func TestStats(t *testing.T) {
	g, err := parseGPX([]byte(`<gpx><trk><trkseg>
		<trkpt lat="0" lon="179.5"><ele>10</ele><time>2026-01-01T00:00:00Z</time></trkpt>
		<trkpt lat="0" lon="-179.5"><ele>30</ele><time>2026-01-01T00:01:00Z</time></trkpt>
		<trkpt lat="0" lon="-178.5"><ele>20</ele></trkpt>
	</trkseg></trk></gpx>`))
	if err != nil {
		t.Fatal(err)
	}
	s := g.stats()
	if want := 2 * math.Pi * 6_371_000 / 360 * 2; math.Abs(s.Distance-want) > 1 {
		t.Errorf("distance = %f, want %f", s.Distance, want)
	}
	if s.Ascent != 20 || s.MinElevation != 10 || s.MaxElevation != 30 || s.Duration != time.Minute {
		t.Errorf("got %+v", s)
	}
	// The track crosses the 180th meridian so it's 2 degrees wide, not 358.
	if _, bounds := project(g.segments); math.Abs(bounds[1].x-bounds[0].x-2) > 1e-9 {
		t.Errorf("bounds = %v", bounds)
	}
}

func TestDrawCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := drawTrack(ctx, [][]point{{{}, {Lat: 1}}}, 10, 10); err == nil {
		t.Error("expected an error")
	}
}
