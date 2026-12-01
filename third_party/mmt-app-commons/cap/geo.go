// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cap

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Point is a WGS 84 position in decimal degrees (3.3.1: "all locations
// SHALL be expressed in WGS 84 ... using decimal degrees").
type Point struct {
	Lat, Lon float64
}

// Polygon is the closed ring of 3.2.4 <polygon>: "a minimum of 4
// coordinate pairs ... the first and last pairs MUST be the same".
type Polygon []Point

// Circle is the 3.2.4 <circle>: centre and radius in kilometres.
type Circle struct {
	Centre   Point
	RadiusKm float64
}

func parsePair(s string) (Point, error) {
	lat, lon, ok := strings.Cut(s, ",")
	if !ok {
		return Point{}, fmt.Errorf("coordinate pair %q is not latitude,longitude", s)
	}
	la, err1 := strconv.ParseFloat(lat, 64)
	lo, err2 := strconv.ParseFloat(lon, 64)
	if err1 != nil || err2 != nil {
		return Point{}, fmt.Errorf("coordinate pair %q is not decimal degrees", s)
	}
	if la < -90 || la > 90 || lo < -180 || lo > 180 {
		return Point{}, fmt.Errorf("coordinate pair %q outside WGS 84 range", s)
	}
	return Point{la, lo}, nil
}

// ParsePolygon parses the <polygon> value form (3.2.4): whitespace-
// delimited "latitude,longitude" pairs, at least four, closed.
func ParsePolygon(s string) (Polygon, error) {
	fields := strings.Fields(s)
	if len(fields) < 4 {
		return nil, fmt.Errorf("polygon needs at least 4 coordinate pairs, got %d (3.2.4)", len(fields))
	}
	poly := make(Polygon, 0, len(fields))
	for _, f := range fields {
		p, err := parsePair(f)
		if err != nil {
			return nil, err
		}
		poly = append(poly, p)
	}
	if poly[0] != poly[len(poly)-1] {
		return nil, fmt.Errorf("polygon first and last pairs MUST be the same (3.2.4)")
	}
	return poly, nil
}

// ParseCircle parses the <circle> value form (3.2.4): "latitude,
// longitude radius" with the radius in kilometres.
func ParseCircle(s string) (Circle, error) {
	fields := strings.Fields(s)
	if len(fields) != 2 {
		return Circle{}, fmt.Errorf("circle %q is not 'latitude,longitude radius' (3.2.4)", s)
	}
	c, err := parsePair(fields[0])
	if err != nil {
		return Circle{}, err
	}
	r, err := strconv.ParseFloat(fields[1], 64)
	if err != nil || r < 0 {
		return Circle{}, fmt.Errorf("circle radius %q is not a non-negative number of kilometres (3.2.4)", fields[1])
	}
	return Circle{Centre: c, RadiusKm: r}, nil
}

// String renders the polygon in the <polygon> value form.
func (p Polygon) String() string {
	parts := make([]string, len(p))
	for i, pt := range p {
		parts[i] = strconv.FormatFloat(pt.Lat, 'f', -1, 64) + "," + strconv.FormatFloat(pt.Lon, 'f', -1, 64)
	}
	return strings.Join(parts, " ")
}

// String renders the circle in the <circle> value form.
func (c Circle) String() string {
	return strconv.FormatFloat(c.Centre.Lat, 'f', -1, 64) + "," + strconv.FormatFloat(c.Centre.Lon, 'f', -1, 64) + " " + strconv.FormatFloat(c.RadiusKm, 'f', -1, 64)
}

const earthRadiusKm = 6371.0088 // IUGG mean radius

// DistanceKm is the great-circle distance (haversine) in kilometres.
func DistanceKm(a, b Point) float64 {
	la1, la2 := a.Lat*math.Pi/180, b.Lat*math.Pi/180
	dla := la2 - la1
	dlo := (b.Lon - a.Lon) * math.Pi / 180
	h := math.Sin(dla/2)*math.Sin(dla/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dlo/2)*math.Sin(dlo/2)
	return 2 * earthRadiusKm * math.Asin(math.Sqrt(h))
}

// Contains reports whether pt lies inside the polygon (even-odd ray
// casting in the lat/lon plane; adequate for the alert-area sizes CAP
// carries, not for polygons crossing the antimeridian).
func (p Polygon) Contains(pt Point) bool {
	inside := false
	n := len(p)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		a, b := p[i], p[j]
		if (a.Lon > pt.Lon) != (b.Lon > pt.Lon) {
			x := (b.Lat-a.Lat)*(pt.Lon-a.Lon)/(b.Lon-a.Lon) + a.Lat
			if pt.Lat < x {
				inside = !inside
			}
		}
	}
	return inside
}

// Contains reports whether pt lies within the circle.
func (c Circle) Contains(pt Point) bool {
	return DistanceKm(c.Centre, pt) <= c.RadiusKm
}

// Shape is any alert-area geometry.
type Shape interface {
	Contains(Point) bool
}

// Shapes parses every polygon and circle of the area.
func (a *Area) Shapes() ([]Shape, error) {
	var out []Shape
	for _, s := range a.Polygon {
		p, err := ParsePolygon(s)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	for _, s := range a.Circle {
		c, err := ParseCircle(s)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// Polyline is a sequence of WGS 84 points (a corridor section, a
// route). Its intersection with an alert area is what an ingest
// adapter needs: "is any part of this section inside the alert?".
type Polyline []Point

// Intersects reports whether any sampled point of the polyline lies in
// the shape. Segments are sampled every stepKm so a shape smaller than
// the vertex spacing is still hit; stepKm <= 0 samples vertices only.
func (l Polyline) Intersects(s Shape, stepKm float64) bool {
	for i, p := range l {
		if s.Contains(p) {
			return true
		}
		if stepKm <= 0 || i+1 >= len(l) {
			continue
		}
		q := l[i+1]
		d := DistanceKm(p, q)
		n := int(d / stepKm)
		for k := 1; k <= n; k++ {
			f := float64(k) / float64(n+1)
			if s.Contains(Point{p.Lat + (q.Lat-p.Lat)*f, p.Lon + (q.Lon-p.Lon)*f}) {
				return true
			}
		}
	}
	return false
}
