// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mclocation

import (
	"errors"
	"fmt"
	"math"
)

// Geometry over the WGS-84 ellipsoid approximated by a sphere: the
// TS 23.032 shapes used by the triggers are small (station areas,
// line sections), where the great-circle approximation stays within
// the "less than 3 metres" tolerance TS 23.032 §5.4 grants for
// connecting-line computation.

const earthRadiusM = 6371008.8 // IUGG mean Earth radius

// Fix is one position sample fed to the client.
type Fix struct {
	Lat, Lon float64
	// ECGI is the serving cell identity when known (TS 24.379 F.3.3:
	// three MCC digits, three MNC digits, 28 bits), "" when unknown.
	ECGI string
	// SpeedKmh and BearingDeg are informational.
	SpeedKmh   float64
	BearingDeg float64
	// Emergency marks the client's emergency state, selecting the
	// EmergencyLocationInformation set (Annex F.3.3 item 2).
	Emergency bool
	// Altitude is this fix's vertical component (TS 23.032 §5.5/§5.6),
	// or nil when no altitude reading exists at all. A Fix with no
	// altitude MUST leave this nil rather than carry an Altitude with a
	// zero MetresUp: PS-FEATURE-GAPS-2026-09-07 §1.3 names exactly the
	// bug class of reporting "no data" as ground level, which would
	// silently misdirect a responder to the wrong floor.
	Altitude *Altitude
	// Floor is a building/storey designation a source can supply
	// independently of — or alongside — a numeric Altitude, e.g. from an
	// indoor positioning system's floor map. Optional; nil when unknown.
	Floor *FloorDesignation
}

// AltitudeSource is the sensing origin of an Altitude. It is mandatory
// on every constructed Altitude (never the empty string): an altitude
// with unknown provenance is indistinguishable from a fabricated one, so
// there is no default here to fall back to.
type AltitudeSource string

const (
	AltitudeSourceGNSS       AltitudeSource = "gnss"       // satellite-derived height, WGS84-ellipsoid-relative
	AltitudeSourceBarometric AltitudeSource = "barometric" // pressure-altimeter reading, typically MSL-relative
	AltitudeSourceFused      AltitudeSource = "fused"      // sensor-fusion estimate (e.g. GNSS + barometric + IMU)
)

func (s AltitudeSource) valid() bool {
	switch s {
	case AltitudeSourceGNSS, AltitudeSourceBarometric, AltitudeSourceFused:
		return true
	}
	return false
}

// AltitudeReference is the vertical datum an Altitude.MetresUp is
// relative to. It is mandatory on every constructed Altitude for the
// same reason as AltitudeSource: a height with no stated reference is
// not a height a dispatcher can act on.
type AltitudeReference string

const (
	// AltitudeReferenceEllipsoid is the WGS84 ellipsoid surface TS
	// 23.032 §6.3 codes height/depth against — the only reference the
	// TS 24.379 Annex F.3.2 <altitude> element can carry (see
	// EncodeAltitude).
	AltitudeReferenceEllipsoid AltitudeReference = "ellipsoid"
	// AltitudeReferenceMSL is mean sea level, the reference most
	// barometric altimeters report against. TS 23.032 defines no code
	// for it, so it never reaches the spec <altitude> element and
	// travels only in this package's own extension (see PointVertical
	// in info.go).
	AltitudeReferenceMSL AltitudeReference = "msl"
	// AltitudeReferenceFloorDatum is a local, deployment-defined
	// building datum (e.g. "0 m at this building's ground-floor slab"),
	// not a 3GPP reference at all — useful when a source (an indoor
	// positioning system) reports height relative to a building rather
	// than to any geodetic surface.
	AltitudeReferenceFloorDatum AltitudeReference = "floor-datum"
)

func (r AltitudeReference) valid() bool {
	switch r {
	case AltitudeReferenceEllipsoid, AltitudeReferenceMSL, AltitudeReferenceFloorDatum:
		return true
	}
	return false
}

// Altitude is a fix's vertical component. TS 23.032 §5.5 "Ellipsoid
// Point with Altitude" adds a signed height to a horizontal point; §5.6
// "Ellipsoid point with altitude and uncertainty ellipsoid" adds the
// confidence-bearing uncertainty. TS 24.379 Annex F.3.2 carries a
// simplified version of §5.6 in the tPointCoordinate <anyExt>: a single
// <horizontalaccuracy> (§6.2) and <verticalaccuracy> (§6.4) rather than
// §5.6's oriented ellipse (r1/r2/orientation), and no confidence element
// at all — see PointVertical in info.go for exactly what the wire
// carries and where this package's own extension elements start.
type Altitude struct {
	// MetresUp is height (positive) or depth (negative) relative to
	// Reference. Only AltitudeReferenceEllipsoid can be carried in the
	// spec <altitude> element (TS 23.032 §6.3 codes WGS84-ellipsoid-
	// relative height only); MSL and floor-datum altitudes travel in
	// this package's extension only (see NewPointWithVertical).
	MetresUp float64
	// HorizontalUncertaintyM and VerticalUncertaintyM are the TS 23.032
	// §6.2 / §6.4 uncertainty radii in metres. 0 means "not supplied",
	// matching <horizontalaccuracy>/<verticalaccuracy> being optional in
	// TS 24.379 Annex F.3.2.
	HorizontalUncertaintyM float64
	VerticalUncertaintyM   float64
	// ConfidencePct is TS 23.032 §6.5's confidence percentage, 0..100.
	// 0 is the spec's own "no information" value (§6.5) — not an
	// omission this package invented, and not usable to mean "0%
	// confident" (a report nobody has any confidence in is not a
	// report).
	ConfidencePct int
	Source        AltitudeSource
	Reference     AltitudeReference
}

func (a Altitude) validate() error {
	if !a.Source.valid() {
		return fmt.Errorf("mclocation: altitude source %q must be %q, %q or %q", a.Source, AltitudeSourceGNSS, AltitudeSourceBarometric, AltitudeSourceFused)
	}
	if !a.Reference.valid() {
		return fmt.Errorf("mclocation: altitude reference %q must be %q, %q or %q", a.Reference, AltitudeReferenceEllipsoid, AltitudeReferenceMSL, AltitudeReferenceFloorDatum)
	}
	if math.IsNaN(a.MetresUp) || math.IsInf(a.MetresUp, 0) {
		return fmt.Errorf("mclocation: altitude %v is not finite", a.MetresUp)
	}
	if a.HorizontalUncertaintyM < 0 || a.VerticalUncertaintyM < 0 {
		return errors.New("mclocation: altitude uncertainty must be >= 0")
	}
	if a.ConfidencePct < 0 || a.ConfidencePct > 100 {
		return fmt.Errorf("mclocation: altitude confidence %d%% outside 0..100 (TS 23.032 §6.5)", a.ConfidencePct)
	}
	return nil
}

// FloorDesignation is a building + storey label a source can supply
// independently of a numeric Altitude (PS-FEATURE-GAPS-2026-09-07 §1.3
// item 3) — an indoor positioning system, a Wi-Fi/BLE beacon map, or
// operator input can often name a floor with more confidence than it can
// measure a metre-accurate height. Neither TS 23.032 nor TS 24.379 Annex
// F.3 defines a floor element; see PointVertical in info.go for the
// namespaced extension this travels in.
type FloorDesignation struct {
	// Building identifies the building/site the floor is a level
	// within; mandatory, since a floor number alone is meaningless
	// across sites.
	Building string
	// Floor is the storey number in the deployment's own convention
	// (e.g. ground floor 0, basements negative) — not a 3GPP-defined
	// numbering.
	Floor int
}

func (f FloorDesignation) validate() error {
	if f.Building == "" {
		return errors.New("mclocation: a floor designation needs a Building identifier")
	}
	return nil
}

// DistanceM is the great-circle distance in metres (haversine).
func DistanceM(lat1, lon1, lat2, lon2 float64) float64 {
	const d = math.Pi / 180
	p1, p2 := lat1*d, lat2*d
	dp, dl := (lat2-lat1)*d, (lon2-lon1)*d
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(a)))
}

// BearingDeg is the initial bearing from point 1 to point 2, degrees
// clockwise from North in [0, 360).
func BearingDeg(lat1, lon1, lat2, lon2 float64) float64 {
	const d = math.Pi / 180
	p1, p2 := lat1*d, lat2*d
	dl := (lon2 - lon1) * d
	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	b := math.Atan2(y, x) / d
	return math.Mod(b+360, 360)
}

// Contains reports whether the area contains the position: TS 23.032
// §5.4 polygon (the area lies to the right of the corner sequence; an
// even-odd test over the corners) or §5.7 ellipsoid arc (within the
// radius and inside the sector between OffsetAngle and
// OffsetAngle+IncludedAngle; IncludedAngle 360 is a full circle).
func (g GeographicalArea) Contains(lat, lon float64) bool {
	switch {
	case g.PolygonArea != nil:
		return polygonContains(g.PolygonArea.Corner, lat, lon)
	case g.EllipsoidArcArea != nil:
		a := g.EllipsoidArcArea
		clat, clon, err := a.Center.LatLon()
		if err != nil {
			return false
		}
		if DistanceM(clat, clon, lat, lon) > float64(a.Radius) {
			return false
		}
		offsetDeg, includedDeg := a.Angles()
		if includedDeg >= 360 {
			return true // TS 23.032 §5.7: included angle 360 is a full circle
		}
		b := BearingDeg(clat, clon, lat, lon)
		rel := math.Mod(b-offsetDeg+360, 360)
		return rel <= includedDeg
	}
	return false
}

// WithAltitudeRange returns a copy of g bounded in the vertical
// dimension to [minM, maxM] metres above (+) or below (-) the WGS84
// ellipsoid (PS-FEATURE-GAPS-2026-09-07 §1.3 item 5). TS 23.032 defines
// no polygon- or arc-with-altitude-range shape — only the point-based
// §5.5/§5.6 shapes a Fix's own Altitude carries (see geo.go) — so this
// bound is this package's own addition, carried in tGeographicalAreaDef's
// <anyExt> (see AreaExt in info.go) rather than an invented 3GPP element.
func (g GeographicalArea) WithAltitudeRange(minM, maxM float64) (GeographicalArea, error) {
	if math.IsNaN(minM) || math.IsNaN(maxM) || minM > maxM {
		return GeographicalArea{}, fmt.Errorf("mclocation: altitude range [%v, %v] is not an ascending bound", minM, maxM)
	}
	g.AnyExt = &AreaExt{AltitudeRangeMinM: minM, AltitudeRangeMaxM: maxM}
	return g, nil
}

// AltitudeRange reports the area's vertical bound, if WithAltitudeRange
// (or a parsed extension) set one.
func (g GeographicalArea) AltitudeRange() (minM, maxM float64, ok bool) {
	if g.AnyExt == nil {
		return 0, 0, false
	}
	return g.AnyExt.AltitudeRangeMinM, g.AnyExt.AltitudeRangeMaxM, true
}

// ContainsAt is Contains extended with the area's vertical bound, if
// any (PS-FEATURE-GAPS-2026-09-07 §1.3 item 5). An area with no
// AltitudeRange behaves exactly as Contains. One with a range excludes a
// fix whose altitude is unknown (alt == nil) or referenced to anything
// other than the WGS84 ellipsoid: clause 13.3 gives the client no basis
// for treating an unmeasured or differently-referenced height as
// "inside", so this is an explicit refusal, not an assumption.
func (g GeographicalArea) ContainsAt(lat, lon float64, alt *Altitude) bool {
	if !g.Contains(lat, lon) {
		return false
	}
	minM, maxM, ok := g.AltitudeRange()
	if !ok {
		return true
	}
	if alt == nil || alt.Reference != AltitudeReferenceEllipsoid {
		return false
	}
	return alt.MetresUp >= minM && alt.MetresUp <= maxM
}

func polygonContains(corners []Point, lat, lon float64) bool {
	n := len(corners)
	if n < 3 {
		return false
	}
	pts := make([][2]float64, 0, n)
	for _, c := range corners {
		la, lo, err := c.LatLon()
		if err != nil {
			return false
		}
		pts = append(pts, [2]float64{la, lo})
	}
	inside := false
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		yi, xi := pts[i][0], pts[i][1]
		yj, xj := pts[j][0], pts[j][1]
		if (yi > lat) != (yj > lat) && lon < (xj-xi)*(lat-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

// Angles decodes the arc's coded angles (TS 23.032 §7.3.7: N in
// 0..179, offset = 2N degrees, included = 2(N+1) degrees).
func (a EllipsoidArc) Angles() (offsetDeg, includedDeg float64) {
	return 2 * float64(a.OffsetAngle), 2 * float64(a.IncludedAngle+1)
}

// FullCircle is the coded included angle of a full circle (N = 179,
// 2(N+1) = 360°, TS 23.032 §7.3.7).
const FullCircle uint8 = 179

// Circle builds a full-circle ellipsoid arc area around a centre.
func Circle(lat, lon float64, radiusM uint) (GeographicalArea, error) {
	c, err := NewPoint(lat, lon)
	if err != nil {
		return GeographicalArea{}, err
	}
	return GeographicalArea{EllipsoidArcArea: &EllipsoidArc{Center: c, Radius: radiusM, OffsetAngle: 0, IncludedAngle: FullCircle}}, nil
}

// PolygonArea builds a polygon area from lat/lon corners.
func PolygonArea(corners [][2]float64) (GeographicalArea, error) {
	var p Polygon
	for _, c := range corners {
		pt, err := NewPoint(c[0], c[1])
		if err != nil {
			return GeographicalArea{}, err
		}
		p.Corner = append(p.Corner, pt)
	}
	g := GeographicalArea{PolygonArea: &p}
	return g, g.validate()
}
