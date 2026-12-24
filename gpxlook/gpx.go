package main

import (
	"encoding/xml"
	"math"
	"os"
	"time"
)

type point struct {
	Lat       float64  `xml:"lat,attr"`
	Lon       float64  `xml:"lon,attr"`
	Elevation *float64 `xml:"ele"`
	Time      string   `xml:"time"`
}

func (p *point) valid() bool {
	// This is false for NaN.
	return math.Abs(p.Lat) <= 90 && math.Abs(p.Lon) <= 180
}

type waypoint struct {
	point
	Name string `xml:"name"`
}

type gpx struct {
	name      string
	segments  [][]point // without empty segments
	waypoints []waypoint
}

func readGPX(path string) (*gpx, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseGPX(b)
}

func parseGPX(b []byte) (*gpx, error) {
	var doc struct {
		XMLName  xml.Name `xml:"gpx"`
		Metadata string   `xml:"metadata>name"`
		Name     string   `xml:"name"` // GPX 1.0
		Tracks   []struct {
			Name     string `xml:"name"`
			Segments []struct {
				Points []point `xml:"trkpt"`
			} `xml:"trkseg"`
		} `xml:"trk"`
		Routes []struct {
			Name   string  `xml:"name"`
			Points []point `xml:"rtept"`
		} `xml:"rte"`
		Waypoints []waypoint `xml:"wpt"`
	}
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	g := &gpx{name: doc.Metadata}
	setName := func(name string) {
		if g.name == "" {
			g.name = name
		}
	}
	addSegment := func(points []point) {
		var valid []point
		for _, p := range points {
			if p.valid() {
				valid = append(valid, p)
			}
		}
		if len(valid) != 0 {
			g.segments = append(g.segments, valid)
		}
	}
	setName(doc.Name)
	for _, t := range doc.Tracks {
		setName(t.Name)
		for _, s := range t.Segments {
			addSegment(s.Points)
		}
	}
	for _, r := range doc.Routes {
		setName(r.Name)
		addSegment(r.Points)
	}
	for _, w := range doc.Waypoints {
		if w.valid() {
			g.waypoints = append(g.waypoints, w)
		}
	}
	return g, nil
}

type stats struct {
	Points                     int
	Distance                   float64 // meters
	Duration                   time.Duration
	HasElevation               bool
	Ascent                     float64 // meters
	MinElevation, MaxElevation float64 // meters
}

func (g *gpx) stats() stats {
	var s stats
	var first, last time.Time
	for _, segment := range g.segments {
		s.Points += len(segment)
		var elevation *float64
		for i, p := range segment {
			if i > 0 {
				s.Distance += distance(segment[i-1], p)
			}
			if e := p.Elevation; e != nil {
				if !s.HasElevation {
					s.HasElevation, s.MinElevation, s.MaxElevation = true, *e, *e
				}
				s.MinElevation = min(s.MinElevation, *e)
				s.MaxElevation = max(s.MaxElevation, *e)
				if elevation != nil {
					s.Ascent += max(0, *e-*elevation)
				}
				elevation = e
			}
			if t, err := time.Parse(time.RFC3339, p.Time); err == nil {
				if first.IsZero() || t.Before(first) {
					first = t
				}
				if t.After(last) {
					last = t
				}
			}
		}
	}
	if !first.IsZero() {
		s.Duration = last.Sub(first)
	}
	return s
}

// distance returns the distance between points in meters along the surface of a sphere.
func distance(a, b point) float64 {
	const earthRadius = 6_371_000
	lat1, lat2 := radians(a.Lat), radians(b.Lat)
	sinLat := math.Sin((lat2 - lat1) / 2)
	sinLon := math.Sin(radians(b.Lon-a.Lon) / 2)
	h := sinLat*sinLat + math.Cos(lat1)*math.Cos(lat2)*sinLon*sinLon
	return 2 * earthRadius * math.Asin(math.Sqrt(min(1, h)))
}

func radians(degrees float64) float64 { return degrees * math.Pi / 180 }
