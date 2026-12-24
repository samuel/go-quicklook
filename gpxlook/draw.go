package main

import (
	"context"
	"image"
	"image/color"
	"math"
)

var trackColor = color.NRGBA{R: 230, G: 70, B: 40, A: 255}

type vec struct{ x, y float64 }

// drawTrack draws the segments scaled to fit an image with a transparent background.
func drawTrack(ctx context.Context, segments [][]point, width, height int) (image.Image, error) {
	paths, bounds := project(segments)
	radius := max(0.75, float64(min(width, height))/120)
	margin := 4 * radius
	w, h := float64(width), float64(height)
	size := vec{bounds[1].x - bounds[0].x, bounds[1].y - bounds[0].y}
	scale := math.Inf(1)
	if size.x > 0 {
		scale = (w - 2*margin) / size.x
	}
	if size.y > 0 {
		scale = min(scale, (h-2*margin)/size.y)
	}
	if math.IsInf(scale, 1) {
		scale = 1 // there's only one location
	}
	offset := vec{(w - size.x*scale) / 2, (h - size.y*scale) / 2}

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for _, path := range paths {
		var previous vec
		for i, p := range path {
			if i%1024 == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			p = vec{(p.x-bounds[0].x)*scale + offset.x, (p.y-bounds[0].y)*scale + offset.y}
			if i == 0 {
				previous = p
			} else if math.Hypot(p.x-previous.x, p.y-previous.y) < 0.5 {
				continue // too close to be visible
			}
			drawLine(img, previous, p, radius)
			previous = p
		}
	}
	return img, nil
}

// project converts segments to a plane with y pointing down and returns the minimum and maximum
// coordinates.
func project(segments [][]point) ([][]vec, [2]vec) {
	minLat, maxLat := math.Inf(1), math.Inf(-1)
	for _, s := range segments {
		for _, p := range s {
			minLat, maxLat = min(minLat, p.Lat), max(maxLat, p.Lat)
		}
	}
	shrink := math.Cos(radians((minLat + maxLat) / 2))
	bounds := [2]vec{{math.Inf(1), math.Inf(1)}, {math.Inf(-1), math.Inf(-1)}}
	paths := make([][]vec, len(segments))
	lon := segments[0][0].Lon
	for i, s := range segments {
		paths[i] = make([]vec, len(s))
		for j, p := range s {
			// Take the short way around so that crossing the 180th meridian is continuous.
			lon += math.Remainder(p.Lon-lon, 360)
			v := vec{lon * shrink, -p.Lat}
			paths[i][j] = v
			bounds[0] = vec{min(bounds[0].x, v.x), min(bounds[0].y, v.y)}
			bounds[1] = vec{max(bounds[1].x, v.x), max(bounds[1].y, v.y)}
		}
	}
	return paths, bounds
}

// drawLine draws an antialiased line with round ends.
func drawLine(img *image.NRGBA, a, b vec, radius float64) {
	area := image.Rect(
		int(math.Floor(min(a.x, b.x)-radius-1)), int(math.Floor(min(a.y, b.y)-radius-1)),
		int(math.Ceil(max(a.x, b.x)+radius+1)), int(math.Ceil(max(a.y, b.y)+radius+1)),
	).Intersect(img.Rect)
	d := vec{b.x - a.x, b.y - a.y}
	length := d.x*d.x + d.y*d.y
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			p := vec{float64(x) + 0.5 - a.x, float64(y) + 0.5 - a.y}
			var t float64
			if length > 0 {
				t = min(1, max(0, (p.x*d.x+p.y*d.y)/length))
			}
			coverage := radius + 0.5 - math.Hypot(p.x-t*d.x, p.y-t*d.y)
			if coverage <= 0 {
				continue
			}
			c := trackColor
			c.A = uint8(255 * min(1, coverage))
			// Lines overlap at their ends, so keep the most opaque.
			if c.A > img.NRGBAAt(x, y).A {
				img.SetNRGBA(x, y, c)
			}
		}
	}
}
