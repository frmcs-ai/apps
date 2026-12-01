// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mclocation implements MC service location management
// (3GPP TS 23.280 §10.9) as specified for the stage-3 clients and
// participating functions in TS 24.379 clause 13 (MCPTT; MCVideo and
// MCData carry the same procedures with their own body namespaces):
// the location-info XML body of TS 24.379 Annex F.3 (configuration,
// request, report), the TS 23.032 coordinate coding, the client's
// trigger evaluation and reporting (§13.3) and the server's
// configuration / request / report handling (§13.2) plus the
// area-to-controller resolution the railway plane needs for
// location-dependent addressing.
package mclocation

import (
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Service selects the location-info namespace and MIME type: the
// three MC services define structurally identical bodies.
type Service string

const (
	ServiceMCPTT   Service = "mcptt"   // TS 24.379 Annex F.3
	ServiceMCVideo Service = "mcvideo" // TS 24.281 Annex F.3
	ServiceMCData  Service = "mcdata"  // TS 24.282 Annex D.3
)

// Namespace is the location-info XML namespace of a service.
func (s Service) Namespace() string {
	switch s {
	case ServiceMCPTT:
		return "urn:3gpp:ns:mcpttLocationInfo:1.0"
	case ServiceMCVideo:
		return "urn:3gpp:ns:mcvideoLocationInfo:1.0"
	case ServiceMCData:
		return "urn:3gpp:ns:mcdataLocationInfo:1.0"
	}
	return ""
}

// MIME is the location-info body type of a service (Annex F.3.4).
func (s Service) MIME() string { return "application/vnd.3gpp." + string(s) + "-location-info+xml" }

// FeatureTag is the media feature tag of the service (Annex B).
func (s Service) FeatureTag() string { return "g.3gpp." + string(s) }

// ICSI is the service's IMS communication service identifier.
func (s Service) ICSI() string { return "urn:urn-7:3gpp-service.ims.icsi." + string(s) }

func (s Service) valid() bool { return s.Namespace() != "" }

// ── coordinates (TS 23.032 §6.1) ────────────────────────────────────────

const (
	latScale = float64(1<<23) / 90  // latitude: 23 bits over 0..90°
	lonScale = float64(1<<24) / 360 // longitude: 24-bit two's complement over ±180°
	maxLat23 = 1<<23 - 1
)

// EncodeLatitude codes a latitude per TS 23.032 §6.1: one sign bit
// (1 = south) and 23 bits with N ≤ 2^23·|X|/90 < N+1.
func EncodeLatitude(deg float64) (uint32, error) {
	if deg < -90 || deg > 90 || math.IsNaN(deg) {
		return 0, fmt.Errorf("mclocation: latitude %v outside ±90 (TS 23.032 §6.1)", deg)
	}
	n := uint32(math.Floor(math.Abs(deg) * latScale))
	if n > maxLat23 {
		n = maxLat23 // §6.1: the top code's range is extended to include N+1
	}
	if deg < 0 {
		n |= 1 << 23
	}
	return n, nil
}

// DecodeLatitude returns the lower bound of the coded range (§6.1).
func DecodeLatitude(n uint32) (float64, error) {
	if n > 0xFFFFFF {
		return 0, fmt.Errorf("mclocation: latitude code %d exceeds 24 bits", n)
	}
	v := float64(n&maxLat23) / latScale
	if n&(1<<23) != 0 {
		v = -v
	}
	return v, nil
}

// EncodeLongitude codes a longitude per TS 23.032 §6.1: 24-bit two's
// complement with N ≤ 2^24·X/360 < N+1.
func EncodeLongitude(deg float64) (uint32, error) {
	if deg < -180 || deg > 180 || math.IsNaN(deg) {
		return 0, fmt.Errorf("mclocation: longitude %v outside ±180 (TS 23.032 §6.1)", deg)
	}
	n := int32(math.Floor(deg * lonScale))
	if n > 1<<23-1 {
		n = 1<<23 - 1
	}
	if n < -(1 << 23) {
		n = -(1 << 23)
	}
	return uint32(n) & 0xFFFFFF, nil
}

// DecodeLongitude returns the lower bound of the coded range (§6.1).
func DecodeLongitude(n uint32) (float64, error) {
	if n > 0xFFFFFF {
		return 0, fmt.Errorf("mclocation: longitude code %d exceeds 24 bits", n)
	}
	v := int32(n)
	if n&(1<<23) != 0 {
		v = int32(n) - 1<<24
	}
	return float64(v) / lonScale, nil
}

// ── altitude, uncertainty and confidence coding (TS 23.032 §6.3-§6.5) ──

const maxAlt15 = 1<<15 - 1 // 32767, TS 23.032 §6.3's 15-bit magnitude

// EncodeAltitude codes an altitude per TS 23.032 §6.3: a direction bit
// (0 = height above the WGS84 ellipsoid, 1 = depth below) and 15 bits
// coding whole metres with N ≤ |a| < N+1, N = 2^15-1 extended to include
// all greater magnitudes. Only an ellipsoid-referenced altitude can be
// coded this way: TS 23.032 defines no code for mean sea level or a
// local floor datum, so this package never coerces one into the wire
// <altitude> element (see PointVertical, NewPointWithVertical) — a
// caller that wants an MSL or floor-datum reading reported still gets
// it, just via this package's own extension elements, never mislabelled
// as an ellipsoid height.
func EncodeAltitude(metresUp float64, ref AltitudeReference) (uint32, error) {
	if ref != AltitudeReferenceEllipsoid {
		return 0, fmt.Errorf("mclocation: altitude reference %q cannot be coded as TS 23.032 §6.3 (WGS84 ellipsoid only)", ref)
	}
	if math.IsNaN(metresUp) || math.IsInf(metresUp, 0) {
		return 0, fmt.Errorf("mclocation: altitude %v is not finite", metresUp)
	}
	dir := uint32(0)
	mag := metresUp
	if mag < 0 {
		dir = 1
		mag = -mag
	}
	n := uint32(math.Floor(mag))
	if n > maxAlt15 {
		n = maxAlt15 // §6.3: the top code's range is extended to include all greater values
	}
	return dir<<15 | n, nil
}

// DecodeAltitude reverses EncodeAltitude: metres above (+) or below (-)
// the WGS84 ellipsoid, per TS 23.032 §6.3's direction bit.
func DecodeAltitude(code uint32) (float64, error) {
	if code > 0xFFFF {
		return 0, fmt.Errorf("mclocation: altitude code %d exceeds 16 bits", code)
	}
	n := float64(code & maxAlt15)
	if code&(1<<15) != 0 {
		n = -n
	}
	return n, nil
}

// kFromUncertainty and uncertaintyFromK implement the shared TS 23.032
// exponential mapping r = C((1+x)^K - 1) used by clause 6.2 (horizontal,
// C=10, x=0.1) and clause 6.4 (altitude, C=45, x=0.025), K coded on 7
// bits (0..127). Encoding rounds up to the smallest K whose decoded r is
// >= the input, so a transmitted uncertainty never understates the true
// value — the opposite error (silently reporting a tighter uncertainty
// than the source actually has) is the one this package refuses to make.
func kFromUncertainty(r, c, x float64) (uint8, error) {
	if math.IsNaN(r) || r < 0 {
		return 0, fmt.Errorf("mclocation: uncertainty %v must be >= 0", r)
	}
	if r == 0 {
		return 0, nil
	}
	k := math.Log(r/c+1) / math.Log(1+x)
	kc := int64(math.Ceil(k - 1e-9)) // tolerate float error landing just above an exact bin edge
	if kc > 127 {
		kc = 127
	}
	return uint8(kc), nil
}

func uncertaintyFromK(k uint8, c, x float64) (float64, error) {
	if k > 127 {
		return 0, fmt.Errorf("mclocation: uncertainty code %d exceeds 7 bits", k)
	}
	return c * (math.Pow(1+x, float64(k)) - 1), nil
}

// EncodeUncertaintyM codes a horizontal distance uncertainty per TS
// 23.032 §6.2 (C=10, x=0.1), for TS 24.379 Annex F.3.2's
// <horizontalaccuracy>.
func EncodeUncertaintyM(r float64) (uint8, error) { return kFromUncertainty(r, 10, 0.1) }

// DecodeUncertaintyM reverses EncodeUncertaintyM.
func DecodeUncertaintyM(k uint8) (float64, error) { return uncertaintyFromK(k, 10, 0.1) }

// EncodeAltitudeUncertaintyM codes a vertical uncertainty per TS 23.032
// §6.4 (C=45, x=0.025), for TS 24.379 Annex F.3.2's <verticalaccuracy>.
func EncodeAltitudeUncertaintyM(r float64) (uint8, error) { return kFromUncertainty(r, 45, 0.025) }

// DecodeAltitudeUncertaintyM reverses EncodeAltitudeUncertaintyM.
func DecodeAltitudeUncertaintyM(k uint8) (float64, error) { return uncertaintyFromK(k, 45, 0.025) }

// EncodeConfidence codes a confidence percentage per TS 23.032 §6.5: the
// 7-bit code K is the percentage directly. K=0 is the spec's own "no
// information" value, so a genuine 0% confidence is not representable —
// which is correct, since a reading nobody has any confidence in is not
// a reading. 101..127 are reserved; this package refuses to emit or
// accept them rather than passing a reserved code through as if it were
// meaningful.
func EncodeConfidence(pct int) (uint8, error) {
	if pct < 0 || pct > 100 {
		return 0, fmt.Errorf("mclocation: confidence %d%% outside 0..100 (TS 23.032 §6.5; 0 means no information)", pct)
	}
	return uint8(pct), nil
}

// DecodeConfidence reverses EncodeConfidence.
func DecodeConfidence(k uint8) (int, error) {
	if k > 100 {
		return 0, fmt.Errorf("mclocation: confidence code %d is reserved (TS 23.032 §6.5)", k)
	}
	return int(k), nil
}

// ── XML model (TS 24.379 Annex F.3.2) ───────────────────────────────────

// ExtNamespace is this package's own XML namespace for the extension
// elements TS 23.032 and TS 24.379 Annex F.3 leave undefined: the §6.5
// confidence, an altitude's provenance (source/reference), a floor
// designation, and a vertically-bounded area (PS-FEATURE-GAPS-2026-09-07
// §1.3 items 2-5). Every one of these is carried inside a standard
// <anyExt> wrapper that the 3GPP schema itself declares to accept any
// namespace (processContents="lax") — this is a clearly separate
// namespace hung off the slot the spec reserves for exactly this kind of
// extension, never an invented 3GPP element name.
const ExtNamespace = "urn:mmt:mcx:mclocation-ext:1.0"

// Coordinate is mcpttloc:tCoordinateType: the three-byte code of
// TS 23.032 §6.1 in <threebytes>, clear (type="Normal").
type Coordinate struct {
	Type       string `xml:"type,attr,omitempty"`
	ThreeBytes uint32 `xml:"threebytes"`
}

// AltitudeCoordinate is mcpttloc:tCoordinateType2Bytes: the raw TS
// 23.032 §6.3 altitude code (direction bit + 15-bit magnitude) TS 24.379
// Annex F.3.2 carries in <altitude>, clear (type="Normal"). Note: the
// XSD types <twobytes> as a signed 16-bit integer (-32768..32767) but
// §6.3's code is sign-and-magnitude, whose value domain is 0..65535;
// this package carries the raw code as an unsigned value — exactly as
// Coordinate already does for latitude's own sign-and-magnitude code in
// a nominally-"unsigned 0..16777215" field — rather than force it
// through a narrower signed range that would corrupt large-magnitude
// depths.
type AltitudeCoordinate struct {
	Type     string `xml:"type,attr,omitempty"`
	TwoBytes uint32 `xml:"twobytes"`
}

// AccuracyCoordinate is mcpttloc:tCoordinateType1Byte: a TS 23.032 §6.2
// (horizontal) or §6.4 (vertical) uncertainty code K in 0..127, carried
// in TS 24.379 Annex F.3.2's <horizontalaccuracy> / <verticalaccuracy>.
type AccuracyCoordinate struct {
	Type                     string `xml:"type,attr,omitempty"`
	OneByteUnsignedHalfRange uint8  `xml:"onebyteunsignedhalfrange"`
}

// PointVertical is a tPointCoordinate's <anyExt> content when the point
// carries a vertical component: TS 24.379 Annex F.3.2's own <altitude>
// (§6.3), <horizontalaccuracy> (§6.2) and <verticalaccuracy> (§6.4),
// plus this package's ExtNamespace elements for what the 3GPP schema
// does not define at all — the §6.5 confidence, the altitude's
// provenance, a floor designation (PS-FEATURE-GAPS-2026-09-07 §1.3 items
// 2-4), and AltitudeMetresUp.
//
// AltitudeMetresUp exists because the spec <altitude> element can only
// ever carry a WGS84-ellipsoid-relative height (TS 23.032 §6.3) — an
// MSL or floor-datum reading has nowhere to go in the 3GPP schema at
// all. Rather than silently drop that number (the exact bug this
// package exists to close) or mis-code it as an ellipsoid height it is
// not, AltitudeMetresUp always carries the exact value regardless of
// reference; <altitude> is additionally populated when the reference is
// the ellipsoid, purely so a plain TS 24.379 receiver that has never
// heard of ExtNamespace still gets a usable height.
type PointVertical struct {
	Altitude           *AltitudeCoordinate `xml:"altitude,omitempty"`
	HorizontalAccuracy *AccuracyCoordinate `xml:"horizontalaccuracy,omitempty"`
	VerticalAccuracy   *AccuracyCoordinate `xml:"verticalaccuracy,omitempty"`
	MetresUp           *float64            `xml:"urn:mmt:mcx:mclocation-ext:1.0 AltitudeMetresUp,omitempty"`
	Confidence         uint8               `xml:"urn:mmt:mcx:mclocation-ext:1.0 AltitudeConfidence,omitempty"`
	Source             string              `xml:"urn:mmt:mcx:mclocation-ext:1.0 AltitudeSource,omitempty"`
	Reference          string              `xml:"urn:mmt:mcx:mclocation-ext:1.0 AltitudeReference,omitempty"`
	Building           string              `xml:"urn:mmt:mcx:mclocation-ext:1.0 Building,omitempty"`
	Floor              *int                `xml:"urn:mmt:mcx:mclocation-ext:1.0 Floor,omitempty"`
}

// Point is tPointCoordinate: longitude then latitude, with the optional
// vertical <anyExt> above (used wherever a point can carry an altitude
// or floor: CurrentCoordinate, and this package's own area corners /
// centres).
type Point struct {
	Longitude Coordinate     `xml:"longitude"`
	Latitude  Coordinate     `xml:"latitude"`
	AnyExt    *PointVertical `xml:"anyExt,omitempty"`
}

// NewPoint codes a geographic position with no vertical component. Use
// NewPointWithVertical to attach an altitude and/or floor.
func NewPoint(lat, lon float64) (Point, error) {
	la, err := EncodeLatitude(lat)
	if err != nil {
		return Point{}, err
	}
	lo, err := EncodeLongitude(lon)
	if err != nil {
		return Point{}, err
	}
	return Point{Longitude: Coordinate{Type: "Normal", ThreeBytes: lo}, Latitude: Coordinate{Type: "Normal", ThreeBytes: la}}, nil
}

// NewPointWithVertical builds a tPointCoordinate carrying the optional
// altitude and/or floor designation of its <anyExt> (PS-FEATURE-GAPS-
// 2026-09-07 §1.3 items 1-4). alt and floor may each be nil
// independently: a source can know the floor without a metre-accurate
// altitude, or an altitude without a floor mapping. Passing both nil is
// equivalent to NewPoint.
func NewPointWithVertical(lat, lon float64, alt *Altitude, floor *FloorDesignation) (Point, error) {
	p, err := NewPoint(lat, lon)
	if err != nil {
		return Point{}, err
	}
	if alt == nil && floor == nil {
		return p, nil
	}
	ext := &PointVertical{}
	if alt != nil {
		if err := alt.validate(); err != nil {
			return Point{}, err
		}
		m := alt.MetresUp
		ext.MetresUp = &m
		if alt.Reference == AltitudeReferenceEllipsoid {
			code, err := EncodeAltitude(alt.MetresUp, alt.Reference)
			if err != nil {
				return Point{}, err
			}
			ext.Altitude = &AltitudeCoordinate{Type: "Normal", TwoBytes: code}
		}
		if alt.HorizontalUncertaintyM > 0 {
			k, err := EncodeUncertaintyM(alt.HorizontalUncertaintyM)
			if err != nil {
				return Point{}, err
			}
			ext.HorizontalAccuracy = &AccuracyCoordinate{Type: "Normal", OneByteUnsignedHalfRange: k}
		}
		if alt.VerticalUncertaintyM > 0 {
			k, err := EncodeAltitudeUncertaintyM(alt.VerticalUncertaintyM)
			if err != nil {
				return Point{}, err
			}
			ext.VerticalAccuracy = &AccuracyCoordinate{Type: "Normal", OneByteUnsignedHalfRange: k}
		}
		if alt.ConfidencePct > 0 {
			k, err := EncodeConfidence(alt.ConfidencePct)
			if err != nil {
				return Point{}, err
			}
			ext.Confidence = k
		}
		ext.Source = string(alt.Source)
		ext.Reference = string(alt.Reference)
	}
	if floor != nil {
		if err := floor.validate(); err != nil {
			return Point{}, err
		}
		ext.Building = floor.Building
		f := floor.Floor
		ext.Floor = &f
	}
	p.AnyExt = ext
	return p, nil
}

// Vertical decodes a point's optional altitude and floor designation.
// Both return values are nil when the point carries neither (a plain
// horizontal fix) — never a zero-valued Altitude, which is exactly the
// silent-zero bug PS-FEATURE-GAPS-2026-09-07 §1.3 exists to close.
func (p Point) Vertical() (*Altitude, *FloorDesignation, error) {
	if p.AnyExt == nil {
		return nil, nil, nil
	}
	ext := p.AnyExt
	var alt *Altitude
	if ext.Altitude != nil || ext.MetresUp != nil || ext.Source != "" || ext.Reference != "" || ext.HorizontalAccuracy != nil || ext.VerticalAccuracy != nil || ext.Confidence != 0 {
		a := Altitude{Source: AltitudeSource(ext.Source), Reference: AltitudeReference(ext.Reference)}
		switch {
		case ext.MetresUp != nil:
			// This package's own exact value: authoritative regardless
			// of reference. A redundant <altitude> alongside it (our own
			// authored bodies always carry one when Reference is the
			// ellipsoid) is not cross-checked bit-for-bit here — it is
			// derived from the same source value and exists only for a
			// plain 3GPP receiver's benefit.
			a.MetresUp = *ext.MetresUp
		case ext.Altitude != nil:
			// No exact-value extension: a foreign MC client that only
			// knows the plain TS 24.379 <altitude> element. TS 23.032
			// §6.3 defines that element as always WGS84-ellipsoid-
			// relative, so an absent Reference is filled in as a spec
			// fact, not a guess; a Reference that explicitly disagrees
			// is a contradiction this package refuses to paper over.
			if a.Reference == "" {
				a.Reference = AltitudeReferenceEllipsoid
			} else if a.Reference != AltitudeReferenceEllipsoid {
				return nil, nil, fmt.Errorf("mclocation: <altitude> codes a WGS84-ellipsoid height (TS 23.032 §6.3) but the extension reference is %q", ext.Reference)
			}
			m, err := DecodeAltitude(ext.Altitude.TwoBytes)
			if err != nil {
				return nil, nil, err
			}
			a.MetresUp = m
		default:
			return nil, nil, errors.New("mclocation: the vertical extension carries a source, reference or uncertainty but no altitude value")
		}
		if ext.HorizontalAccuracy != nil {
			v, err := DecodeUncertaintyM(ext.HorizontalAccuracy.OneByteUnsignedHalfRange)
			if err != nil {
				return nil, nil, err
			}
			a.HorizontalUncertaintyM = v
		}
		if ext.VerticalAccuracy != nil {
			v, err := DecodeAltitudeUncertaintyM(ext.VerticalAccuracy.OneByteUnsignedHalfRange)
			if err != nil {
				return nil, nil, err
			}
			a.VerticalUncertaintyM = v
		}
		if ext.Confidence != 0 {
			v, err := DecodeConfidence(ext.Confidence)
			if err != nil {
				return nil, nil, err
			}
			a.ConfidencePct = v
		}
		if err := a.validate(); err != nil {
			return nil, nil, err
		}
		alt = &a
	}
	var floor *FloorDesignation
	if ext.Floor != nil {
		fl := FloorDesignation{Building: ext.Building, Floor: *ext.Floor}
		if err := fl.validate(); err != nil {
			return nil, nil, err
		}
		floor = &fl
	}
	return alt, floor, nil
}

// LatLon decodes the point's horizontal position.
func (p Point) LatLon() (lat, lon float64, err error) {
	if lat, err = DecodeLatitude(p.Latitude.ThreeBytes); err != nil {
		return
	}
	lon, err = DecodeLongitude(p.Longitude.ThreeBytes)
	return
}

// Triggered is tEmptyTypeAttribute: presence with a TriggerId.
type Triggered struct {
	TriggerID string `xml:"TriggerId,attr"`
}

// TriggeredInt is tIntegerAttributeType: an integer with a TriggerId.
type TriggeredInt struct {
	TriggerID string `xml:"TriggerId,attr"`
	Value     int    `xml:",chardata"`
}

// SpecificCell is tSpecificCellType: an ECGI with a TriggerId.
type SpecificCell struct {
	TriggerID string `xml:"TriggerId,attr"`
	ECGI      string `xml:",chardata"`
}

// CellChange is tCellChange.
type CellChange struct {
	AnyCellChange     *Triggered     `xml:"AnyCellChange,omitempty"`
	EnterSpecificCell []SpecificCell `xml:"EnterSpecificCell,omitempty"`
	ExitSpecificCell  []SpecificCell `xml:"ExitSpecificCell,omitempty"`
}

// SignallingEvent is tSignallingEventType.
type SignallingEvent struct {
	InitialLogOn                  *Triggered `xml:"InitialLogOn,omitempty"`
	GroupCallNonEmergency         *Triggered `xml:"GroupCallNonEmergency,omitempty"`
	PrivateCallNonEmergency       *Triggered `xml:"PrivateCallNonEmergency,omitempty"`
	LocationConfigurationReceived *Triggered `xml:"LocationConfigurationReceived,omitempty"`
}

// Polygon is tPolygonAreaType: 3..15 corners (TS 23.032 §5.4).
type Polygon struct {
	Corner []Point `xml:"Corner"`
}

// EllipsoidArc is tEllipsoidArcType (TS 23.032 §5.7): centre, radius
// in metres, and the coded offset angle from North and included angle
// of TS 23.032 §7.3.7 (N in 0..179 in 2° steps: offset = 2N, included
// = 2(N+1); N = 179 is the full circle).
type EllipsoidArc struct {
	Center        Point `xml:"Center"`
	Radius        uint  `xml:"Radius"`
	OffsetAngle   uint8 `xml:"OffsetAngle"`
	IncludedAngle uint8 `xml:"IncludedAngle"`
}

// GeographicalArea is tGeographicalAreaDef: one shape, plus this
// package's own vertical-bound extension (see AreaExt, WithAltitudeRange
// in geo.go).
type GeographicalArea struct {
	PolygonArea      *Polygon      `xml:"PolygonArea,omitempty"`
	EllipsoidArcArea *EllipsoidArc `xml:"EllipsoidArcArea,omitempty"`
	AnyExt           *AreaExt      `xml:"anyExt,omitempty"`
}

// AreaExt is this package's own vertical-bound extension to
// tGeographicalAreaDef's <anyExt> (PS-FEATURE-GAPS-2026-09-07 §1.3 item
// 5): TS 23.032 defines no polygon- or arc-with-altitude-range shape,
// only the point-based §5.5/§5.6 shapes a Fix's own Altitude carries
// (see geo.go). Both bounds are metres above (+) or below (-) the WGS84
// ellipsoid, the only reference TS 23.032 §6.3 gives a coded altitude —
// see GeographicalArea.ContainsAt for how a fix with no ellipsoid-
// referenced altitude is handled.
type AreaExt struct {
	AltitudeRangeMinM float64 `xml:"urn:mmt:mcx:mclocation-ext:1.0 AltitudeRangeMinM"`
	AltitudeRangeMaxM float64 `xml:"urn:mmt:mcx:mclocation-ext:1.0 AltitudeRangeMaxM"`
}

// SpecificArea is tSpecificAreaType.
type SpecificArea struct {
	TriggerID        string           `xml:"TriggerId,attr"`
	GeographicalArea GeographicalArea `xml:"GeographicalArea"`
}

// GeographicalAreaChange is tGeographicalAreaChange.
type GeographicalAreaChange struct {
	AnyAreaChange         *Triggered     `xml:"AnyAreaChange,omitempty"`
	EnterSpecificAreaType []SpecificArea `xml:"EnterSpecificAreaType,omitempty"`
	ExitSpecificAreaType  []SpecificArea `xml:"ExitSpecificAreaType,omitempty"`
}

// TriggeringCriteria is TriggeringCriteriaType.
type TriggeringCriteria struct {
	CellChange             *CellChange             `xml:"CellChange,omitempty"`
	PeriodicReport         *TriggeredInt           `xml:"PeriodicReport,omitempty"`
	TravelledDistance      *TriggeredInt           `xml:"TravelledDistance,omitempty"`
	SignallingEvent        *SignallingEvent        `xml:"McpttSignallingEvent,omitempty"`
	GeographicalAreaChange *GeographicalAreaChange `xml:"GeographicalAreaChange,omitempty"`
}

// RequestedLocation is tRequestedLocationType: which location elements
// to report and the mandatory minimum interval between reports (s).
type RequestedLocation struct {
	ServingEcgi            *struct{} `xml:"ServingEcgi,omitempty"`
	GeographicalCoordinate *struct{} `xml:"GeographicalCoordinate,omitempty"`
	MinimumIntervalLength  int       `xml:"minimumIntervalLength"`
}

// Configuration is tConfigurationType (ConfigScope Full | Update).
type Configuration struct {
	ConfigScope                     string             `xml:"ConfigScope,attr,omitempty"`
	NonEmergencyLocationInformation *RequestedLocation `xml:"NonEmergencyLocationInformation,omitempty"`
	EmergencyLocationInformation    *RequestedLocation `xml:"EmergencyLocationInformation,omitempty"`
	TriggeringCriteria              TriggeringCriteria `xml:"TriggeringCriteria"`
}

// Request is tRequestType.
type Request struct {
	RequestID string `xml:"RequestId,attr"`
	Refresh   *bool  `xml:"refresh,attr,omitempty"`
}

// CellLocation is tLocationType with an ECGI.
type CellLocation struct {
	Type string `xml:"type,attr,omitempty"`
	ECGI string `xml:"Ecgi"`
}

// CurrentLocation is tCurrentLocationType with the anyExt timestamp.
type CurrentLocation struct {
	CurrentServingEcgi *CellLocation `xml:"CurrentServingEcgi,omitempty"`
	CurrentCoordinate  *Point        `xml:"CurrentCoordinate,omitempty"`
	AnyExt             *LocationExt  `xml:"anyExt,omitempty"`
}

// LocationExt carries the anyExt elements of tCurrentLocationType used
// here: locTimestamp (xs:dateTime).
type LocationExt struct {
	Timestamp string `xml:"locTimestamp,omitempty"`
}

// Report is tReportType.
type Report struct {
	ReportID        string          `xml:"ReportID,attr,omitempty"`
	ReportType      string          `xml:"ReportType,attr"`
	TriggerID       []string        `xml:"TriggerId,omitempty"`
	ReportingURI    string          `xml:"mcptt-reporting-uri,omitempty"`
	CurrentLocation CurrentLocation `xml:"CurrentLocation"`
}

// Report types (tReportType/@ReportType).
const (
	ReportEmergency    = "Emergency"
	ReportNonEmergency = "NonEmergency"
)

// Config scopes (tConfigurationType/@ConfigScope).
const (
	ScopeFull   = "Full"
	ScopeUpdate = "Update"
)

// Info is the <location-info> root: exactly one of Configuration,
// Request, Report (Annex F.3.3).
type Info struct {
	// XMLName carries the service namespace at marshal time (an
	// untagged xml.Name lets the value set both namespace and name).
	XMLName       xml.Name
	Configuration *Configuration `xml:"Configuration,omitempty"`
	Request       *Request       `xml:"Request,omitempty"`
	Report        *Report        `xml:"Report,omitempty"`
}

func (i *Info) count() int {
	n := 0
	if i.Configuration != nil {
		n++
	}
	if i.Request != nil {
		n++
	}
	if i.Report != nil {
		n++
	}
	return n
}

// Marshal renders the body in the service's namespace.
func (i *Info) Marshal(svc Service) ([]byte, error) {
	if !svc.valid() {
		return nil, fmt.Errorf("mclocation: unknown service %q", svc)
	}
	if i.count() != 1 {
		return nil, errors.New("mclocation: location-info carries exactly one of Configuration, Request, Report (TS 24.379 Annex F.3.3)")
	}
	if c := i.Configuration; c != nil {
		if c.ConfigScope != ScopeFull && c.ConfigScope != ScopeUpdate {
			return nil, fmt.Errorf("mclocation: ConfigScope %q is not Full or Update", c.ConfigScope)
		}
		for _, r := range []*RequestedLocation{c.NonEmergencyLocationInformation, c.EmergencyLocationInformation} {
			if r != nil && r.MinimumIntervalLength <= 0 {
				return nil, errors.New("mclocation: minimumIntervalLength is mandatory and positive (Annex F.3.3 item 1f)")
			}
		}
		if err := c.TriggeringCriteria.validate(); err != nil {
			return nil, err
		}
	}
	if r := i.Request; r != nil && r.RequestID == "" {
		return nil, errors.New("mclocation: Request needs a RequestId attribute")
	}
	if r := i.Report; r != nil && r.ReportType != ReportEmergency && r.ReportType != ReportNonEmergency {
		return nil, fmt.Errorf("mclocation: ReportType %q is not Emergency or NonEmergency", r.ReportType)
	}
	i.XMLName = xml.Name{Space: svc.Namespace(), Local: "location-info"}
	b, err := xml.Marshal(i)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}

func (t TriggeringCriteria) validate() error {
	seen := map[string]bool{}
	check := func(id string) error {
		if id == "" {
			return errors.New("mclocation: every trigger carries a mandatory TriggerId (Annex F.3.3 item 3)")
		}
		if seen[id] {
			return fmt.Errorf("mclocation: TriggerId %q is not unique", id)
		}
		seen[id] = true
		return nil
	}
	if t.CellChange != nil {
		if t.CellChange.AnyCellChange != nil {
			if err := check(t.CellChange.AnyCellChange.TriggerID); err != nil {
				return err
			}
		}
		for _, c := range append(append([]SpecificCell{}, t.CellChange.EnterSpecificCell...), t.CellChange.ExitSpecificCell...) {
			if err := check(c.TriggerID); err != nil {
				return err
			}
		}
	}
	for _, ti := range []*TriggeredInt{t.PeriodicReport, t.TravelledDistance} {
		if ti != nil {
			if err := check(ti.TriggerID); err != nil {
				return err
			}
			if ti.Value <= 0 {
				return fmt.Errorf("mclocation: trigger %s needs a positive value", ti.TriggerID)
			}
		}
	}
	if s := t.SignallingEvent; s != nil {
		for _, e := range []*Triggered{s.InitialLogOn, s.GroupCallNonEmergency, s.PrivateCallNonEmergency, s.LocationConfigurationReceived} {
			if e != nil {
				if err := check(e.TriggerID); err != nil {
					return err
				}
			}
		}
	}
	if g := t.GeographicalAreaChange; g != nil {
		if g.AnyAreaChange != nil {
			if err := check(g.AnyAreaChange.TriggerID); err != nil {
				return err
			}
		}
		for _, a := range append(append([]SpecificArea{}, g.EnterSpecificAreaType...), g.ExitSpecificAreaType...) {
			if err := check(a.TriggerID); err != nil {
				return err
			}
			if err := a.GeographicalArea.validate(); err != nil {
				return fmt.Errorf("mclocation: trigger %s: %w", a.TriggerID, err)
			}
		}
	}
	return nil
}

func (g GeographicalArea) validate() error {
	switch {
	case g.PolygonArea != nil && g.EllipsoidArcArea != nil:
		return errors.New("area carries both a polygon and an ellipsoid arc")
	case g.PolygonArea != nil:
		if n := len(g.PolygonArea.Corner); n < 3 || n > 15 {
			return fmt.Errorf("polygon has %d corners, TS 23.032 §5.4 allows 3..15", n)
		}
	case g.EllipsoidArcArea != nil:
		a := g.EllipsoidArcArea
		if a.Radius == 0 {
			return errors.New("ellipsoid arc needs a radius (TS 23.032 §5.7)")
		}
		if a.OffsetAngle > 179 || a.IncludedAngle > 179 {
			return errors.New("ellipsoid arc angles are coded 0..179 (TS 23.032 §7.3.7)")
		}
	default:
		return errors.New("area carries no shape")
	}
	if e := g.AnyExt; e != nil {
		if math.IsNaN(e.AltitudeRangeMinM) || math.IsNaN(e.AltitudeRangeMaxM) || e.AltitudeRangeMinM > e.AltitudeRangeMaxM {
			return fmt.Errorf("altitude range [%v, %v] is not an ascending bound", e.AltitudeRangeMinM, e.AltitudeRangeMaxM)
		}
	}
	return nil
}

// Parse decodes a location-info body and checks it belongs to svc.
func Parse(svc Service, b []byte) (*Info, error) {
	var i Info
	if err := xml.Unmarshal(b, &i); err != nil {
		return nil, fmt.Errorf("mclocation: %w", err)
	}
	if i.XMLName.Local != "location-info" || i.XMLName.Space != svc.Namespace() {
		return nil, fmt.Errorf("mclocation: root {%s}%s, want {%s}location-info", i.XMLName.Space, i.XMLName.Local, svc.Namespace())
	}
	if i.count() != 1 {
		return nil, errors.New("mclocation: location-info carries exactly one of Configuration, Request, Report (Annex F.3.3)")
	}
	if i.Configuration != nil {
		if err := i.Configuration.TriggeringCriteria.validate(); err != nil {
			return nil, err
		}
	}
	if r := i.Request; r != nil && r.RequestID == "" {
		return nil, errors.New("mclocation: Request without RequestId (Annex F.3.2)")
	}
	if r := i.Report; r != nil && r.ReportType != ReportEmergency && r.ReportType != ReportNonEmergency {
		return nil, fmt.Errorf("mclocation: ReportType %q is not Emergency or NonEmergency (Annex F.3.2)", r.ReportType)
	}
	return &i, nil
}

// Timestamp renders an xs:dateTime for locTimestamp.
func Timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// AcceptContact is the Accept-Contact value of a location message: the
// service's ICSI feature tag with require and explicit (§13.2.2 item 2,
// §13.3.4.2 item 4 uses the service media feature tag).
func AcceptContactICSI(svc Service) string {
	return `*;+g.3gpp.icsi-ref="` + svc.ICSI() + `";require;explicit`
}

// AcceptContactFeatureTag is the client's Accept-Contact on reports
// (§13.3.4.2 item 4).
func AcceptContactFeatureTag(svc Service) string {
	return "*;+" + svc.FeatureTag() + ";require;explicit"
}

// IsLocationBody reports whether a Content-Type is a location-info body.
func IsLocationBody(contentType string) (Service, bool) {
	for _, s := range []Service{ServiceMCPTT, ServiceMCVideo, ServiceMCData} {
		if strings.HasPrefix(strings.TrimSpace(contentType), s.MIME()) {
			return s, true
		}
	}
	return "", false
}
