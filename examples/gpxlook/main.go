// Command gpxlook is a Quick Look extension that shows GPS tracks as a page with a drawing and
// statistics.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"image"
	"path/filepath"
	"time"

	"samuelks.com/quicklook"
)

//go:embed preview.html
var previewHTML string

var units = quicklook.ChoiceSetting("units", "Units", "metric", "metric", "imperial")

var previewTemplate = template.Must(template.New("preview").Funcs(template.FuncMap{
	"distance":  formatDistance,
	"elevation": formatElevation,
	"duration":  func(d time.Duration) string { return d.Round(time.Second).String() },
	"cid":       func(id string) template.URL { return template.URL("cid:" + id) },
}).Parse(previewHTML))

// formatDistance and formatElevation convert from meters.
func formatDistance(m float64, imperial bool) string {
	if imperial {
		return fmt.Sprintf("%.2f mi", m/1609.344)
	}
	return fmt.Sprintf("%.2f km", m/1000)
}

func formatElevation(m float64, imperial bool) string {
	if imperial {
		return fmt.Sprintf("%.0f ft", m/0.3048)
	}
	return fmt.Sprintf("%.0f m", m)
}

func init() {
	quicklook.SetLimits(quicklook.Limits{FileSize: 64 << 20})
	quicklook.Handle("com.topografix.gpx", quicklook.Handler{Preview: preview, Thumbnail: thumbnail})
}

func main() {
	quicklook.Main()
}

func preview(ctx context.Context, req *quicklook.Request) (quicklook.Preview, error) {
	g, err := readGPX(req.Path)
	if err != nil {
		return nil, err
	}
	data := struct {
		Name      string
		Stats     stats
		Waypoints []waypoint
		HasTrack  bool
		Imperial  bool
	}{Name: g.name, Stats: g.stats(), Waypoints: g.waypoints, HasTrack: len(g.segments) != 0, Imperial: units.Value(ctx) == "imperial"}
	if data.Name == "" {
		data.Name = filepath.Base(req.Path)
	}

	p := &quicklook.DataPreview{ContentType: quicklook.TypeHTML, Width: 700, Height: 800}
	if data.HasTrack {
		img, err := drawTrack(ctx, g.segments, 1280, 960)
		if err != nil {
			return nil, err
		}
		track, err := quicklook.ImageAttachment(img)
		if err != nil {
			return nil, err
		}
		p.Attachments = map[string]quicklook.Attachment{"track": track}
	}
	var b bytes.Buffer
	if err := previewTemplate.Execute(&b, data); err != nil {
		return nil, err
	}
	p.Data = b.Bytes()
	return p, nil
}

func thumbnail(ctx context.Context, req *quicklook.ThumbnailRequest) (image.Image, error) {
	g, err := readGPX(req.Path)
	if err != nil {
		return nil, err
	}
	if len(g.segments) == 0 {
		return nil, errors.New("file has no tracks or routes")
	}
	size := min(req.MaxWidth, req.MaxHeight)
	return drawTrack(ctx, g.segments, size, size)
}
