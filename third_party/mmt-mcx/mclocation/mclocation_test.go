// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mclocation

import (
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
)

// TestCoordinateCoding pins TS 23.032 §6.1: latitude sign bit + 23 bits
// scaled by 2^23/90, longitude 24-bit two's complement scaled by 2^24/360,
// and the round trip stays within the coding resolution.
func TestCoordinateCoding(t *testing.T) {
	n, _ := EncodeLatitude(45)
	if n != 1<<22 {
		t.Fatalf("lat 45 -> %d, want %d", n, 1<<22)
	}
	n, _ = EncodeLatitude(-45)
	if n != 1<<23|1<<22 {
		t.Fatalf("lat -45 -> %#x", n)
	}
	n, _ = EncodeLongitude(90)
	if n != 1<<22 {
		t.Fatalf("lon 90 -> %d", n)
	}
	n, _ = EncodeLongitude(-90)
	if n != (1<<24)-(1<<22) {
		t.Fatalf("lon -90 -> %#x", n)
	}
	for _, c := range [][2]float64{{51.5074, -0.1278}, {-33.8688, 151.2093}, {0, 0}, {89.999, 179.999}, {-89.999, -179.999}} {
		p, err := NewPoint(c[0], c[1])
		if err != nil {
			t.Fatal(err)
		}
		lat, lon, err := p.LatLon()
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(lat-c[0]) > 90/float64(1<<23)+1e-9 || math.Abs(lon-c[1]) > 360/float64(1<<24)+1e-9 {
			t.Fatalf("round trip %v -> %v %v", c, lat, lon)
		}
	}
	if _, err := EncodeLatitude(91); err == nil {
		t.Fatal("latitude beyond 90 must be refused")
	}
}

// TestInfoXML round-trips a configuration, a request and a report and
// pins the namespace, MIME and structural rules of Annex F.3.
func TestInfoXML(t *testing.T) {
	area, _ := Circle(51.5, -0.12, 500)
	cfg := &Configuration{ConfigScope: ScopeFull,
		NonEmergencyLocationInformation: &RequestedLocation{ServingEcgi: &struct{}{}, GeographicalCoordinate: &struct{}{}, MinimumIntervalLength: 10},
		TriggeringCriteria: TriggeringCriteria{
			CellChange:             &CellChange{AnyCellChange: &Triggered{TriggerID: "cell"}},
			PeriodicReport:         &TriggeredInt{TriggerID: "periodic", Value: 60},
			TravelledDistance:      &TriggeredInt{TriggerID: "dist", Value: 500},
			SignallingEvent:        &SignallingEvent{LocationConfigurationReceived: &Triggered{TriggerID: "cfg"}},
			GeographicalAreaChange: &GeographicalAreaChange{EnterSpecificAreaType: []SpecificArea{{TriggerID: "enter-x", GeographicalArea: area}}}}}
	b, err := (&Info{Configuration: cfg}).Marshal(ServiceMCPTT)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`<location-info xmlns="urn:3gpp:ns:mcpttLocationInfo:1.0">`, `<Configuration ConfigScope="Full">`, "<minimumIntervalLength>10</minimumIntervalLength>",
		`<PeriodicReport TriggerId="periodic">60</PeriodicReport>`, `<AnyCellChange TriggerId="cell">`, `<EnterSpecificAreaType TriggerId="enter-x">`, "<EllipsoidArcArea>", "<Radius>500</Radius>"} {
		if !strings.Contains(s, want) {
			t.Fatalf("xml lacks %q:\n%s", want, s)
		}
	}
	back, err := Parse(ServiceMCPTT, b)
	if err != nil {
		t.Fatal(err)
	}
	if back.Configuration == nil || back.Configuration.TriggeringCriteria.PeriodicReport.Value != 60 || len(back.Configuration.TriggeringCriteria.GeographicalAreaChange.EnterSpecificAreaType) != 1 {
		t.Fatalf("parsed %+v", back.Configuration)
	}
	if _, err := Parse(ServiceMCVideo, b); err == nil {
		t.Fatal("MCVideo parser must refuse the MCPTT namespace")
	}
	// Duplicate TriggerIds and a missing minimum interval are refused.
	bad := *cfg
	bad.TriggeringCriteria.TravelledDistance = &TriggeredInt{TriggerID: "periodic", Value: 1}
	if _, err := (&Info{Configuration: &bad}).Marshal(ServiceMCPTT); err == nil {
		t.Fatal("duplicate TriggerId must be refused")
	}
	bad2 := *cfg
	bad2.NonEmergencyLocationInformation = &RequestedLocation{}
	if _, err := (&Info{Configuration: &bad2}).Marshal(ServiceMCPTT); err == nil {
		t.Fatal("missing minimumIntervalLength must be refused")
	}
	rb, _ := (&Info{Request: &Request{RequestID: "7"}}).Marshal(ServiceMCData)
	if !strings.Contains(string(rb), `xmlns="urn:3gpp:ns:mcdataLocationInfo:1.0"`) || !strings.Contains(string(rb), `<Request RequestId="7">`) {
		t.Fatalf("request xml %s", rb)
	}
	p, _ := NewPoint(51.5, -0.12)
	rep, _ := (&Info{Report: &Report{ReportType: ReportNonEmergency, TriggerID: []string{"periodic"}, CurrentLocation: CurrentLocation{CurrentCoordinate: &p, CurrentServingEcgi: &CellLocation{Type: "Normal", ECGI: "2340100000000000000000000000000001"}}}}).Marshal(ServiceMCPTT)
	pr, err := Parse(ServiceMCPTT, rep)
	if err != nil || pr.Report == nil || pr.Report.TriggerID[0] != "periodic" || pr.Report.CurrentLocation.CurrentServingEcgi.ECGI == "" {
		t.Fatalf("report round trip: %v %+v", err, pr)
	}
	if svc, ok := IsLocationBody(ServiceMCVideo.MIME() + "; charset=utf-8"); !ok || svc != ServiceMCVideo {
		t.Fatal("MIME detection")
	}
	if _, err := (&Info{}).Marshal(ServiceMCPTT); err == nil {
		t.Fatal("empty location-info must be refused")
	}
}

func TestGeometry(t *testing.T) {
	// London Bridge to Tower Bridge ≈ 800 m.
	d := DistanceM(51.5079, -0.0877, 51.5055, -0.0754)
	if d < 750 || d > 900 {
		t.Fatalf("distance %v", d)
	}
	poly, err := PolygonArea([][2]float64{{51.50, -0.13}, {51.50, -0.11}, {51.52, -0.11}, {51.52, -0.13}})
	if err != nil {
		t.Fatal(err)
	}
	if !poly.Contains(51.51, -0.12) || poly.Contains(51.53, -0.12) {
		t.Fatal("polygon containment")
	}
	circle, _ := Circle(51.51, -0.12, 300)
	if !circle.Contains(51.511, -0.121) || circle.Contains(51.52, -0.12) {
		t.Fatal("circle containment")
	}
	if _, err := PolygonArea([][2]float64{{0, 0}, {1, 1}}); err == nil {
		t.Fatal("two-corner polygon must be refused")
	}
}

type fakeTx struct {
	mu   sync.Mutex
	sent []mcdata.Outgoing
	code int
}

func (f *fakeTx) Send(og mcdata.Outgoing) (int, string, error) {
	f.mu.Lock()
	f.sent = append(f.sent, og)
	f.mu.Unlock()
	return f.code, "", nil
}

func (f *fakeTx) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.sent) }
func (f *fakeTx) last() mcdata.Outgoing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sent[len(f.sent)-1]
}

func waitCount(t *testing.T, f *fakeTx, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for f.count() < n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.count() < n {
		t.Fatalf("sent %d, want %d", f.count(), n)
	}
}

// TestClient_ConfigureAndTriggers — §13.3.2.1 configuration with the
// LocationConfigurationReceived trigger sends an immediate report, the
// minimumReportInterval timer then gates further triggers (§13.3.4.1),
// an explicit Request is answered with the ReportID (§13.3.3.1), and
// area entry / travelled distance fire once the interval elapsed.
func TestClient_ConfigureAndTriggers(t *testing.T) {
	tx := &fakeTx{code: 200}
	c, err := NewClient(ServiceMCPTT, "sip:cab-0042@frmcs", tx, nil)
	if err != nil {
		t.Fatal(err)
	}
	area, _ := Circle(51.51, -0.12, 300)
	cfg := &Configuration{ConfigScope: ScopeFull,
		NonEmergencyLocationInformation: &RequestedLocation{GeographicalCoordinate: &struct{}{}, ServingEcgi: &struct{}{}, MinimumIntervalLength: 1},
		TriggeringCriteria: TriggeringCriteria{
			SignallingEvent:        &SignallingEvent{LocationConfigurationReceived: &Triggered{TriggerID: "cfg"}},
			TravelledDistance:      &TriggeredInt{TriggerID: "dist", Value: 100},
			CellChange:             &CellChange{AnyCellChange: &Triggered{TriggerID: "cell"}},
			GeographicalAreaChange: &GeographicalAreaChange{EnterSpecificAreaType: []SpecificArea{{TriggerID: "enter-station", GeographicalArea: area}}}}}
	c.Update(Fix{Lat: 51.50, Lon: -0.12, ECGI: "cellA"})
	resp, ok := c.HandleMessage(mcdata.Request{Method: "MESSAGE", ContentType: ServiceMCPTT.MIME(), Body: mustMarshal(t, &Info{Configuration: cfg}), From: "sip:vas@frmcs"}, "sip:vas-psi@frmcs")
	if !ok || resp.Code != 200 {
		t.Fatalf("configure: %v %+v", ok, resp)
	}
	waitCount(t, tx, 1)
	first := tx.last()
	if first.RequestURI != "sip:vas-psi@frmcs" || first.ContentType != ServiceMCPTT.MIME() || first.Headers["Accept-Contact"][0] != "*;+g.3gpp.mcptt;require;explicit" {
		t.Fatalf("report message: %+v", first)
	}
	info, _ := Parse(ServiceMCPTT, first.Body)
	if info.Report == nil || info.Report.TriggerID[0] != "cfg" || info.Report.CurrentLocation.CurrentCoordinate == nil || info.Report.CurrentLocation.CurrentServingEcgi.ECGI != "cellA" {
		t.Fatalf("first report: %+v", info.Report)
	}
	// Within the interval: a cell change fires but waits for the timer.
	c.Update(Fix{Lat: 51.50, Lon: -0.12, ECGI: "cellB"})
	if tx.count() != 1 {
		t.Fatal("report must wait for the minimumReportInterval timer")
	}
	waitCount(t, tx, 2)
	info, _ = Parse(ServiceMCPTT, tx.last().Body)
	if info.Report.TriggerID[0] != "cell" {
		t.Fatalf("gated report: %+v", info.Report)
	}
	// An explicit request is answered at once with its ReportID.
	resp, _ = c.HandleMessage(mcdata.Request{Method: "MESSAGE", ContentType: ServiceMCPTT.MIME(), Body: mustMarshal(t, &Info{Request: &Request{RequestID: "R9"}})}, "")
	if resp.Code != 200 {
		t.Fatalf("request: %+v", resp)
	}
	waitCount(t, tx, 3)
	info, _ = Parse(ServiceMCPTT, tx.last().Body)
	if info.Report.ReportID != "R9" {
		t.Fatalf("request report: %+v", info.Report)
	}
	time.Sleep(1100 * time.Millisecond)
	// Entering the station area (and moving > 100 m) fires both triggers in one report.
	c.Update(Fix{Lat: 51.5101, Lon: -0.1201, ECGI: "cellB"})
	waitCount(t, tx, 4)
	info, _ = Parse(ServiceMCPTT, tx.last().Body)
	ids := strings.Join(info.Report.TriggerID, ",")
	if !strings.Contains(ids, "enter-station") || !strings.Contains(ids, "dist") {
		t.Fatalf("area/distance report triggers %q", ids)
	}
	if snap := c.Snapshot(); snap["reports_sent"].(int) != 4 || !snap["configured"].(bool) {
		t.Fatalf("snapshot %v", snap)
	}
	// A foreign service body is refused, a non-location body ignored.
	if resp, ok := c.HandleMessage(mcdata.Request{ContentType: ServiceMCData.MIME(), Body: []byte("x")}, ""); !ok || resp.Code != 415 {
		t.Fatalf("foreign service: %v %+v", ok, resp)
	}
	if _, ok := c.HandleMessage(mcdata.Request{ContentType: "text/plain"}, ""); ok {
		t.Fatal("non-location body must not be claimed")
	}
}

func mustMarshal(t *testing.T, i *Info) []byte {
	t.Helper()
	b, err := i.Marshal(ServiceMCPTT)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestServer_ConfigureReportsAndAreas — §13.2.2 configuration message
// shape, §13.2.4.1 report consumption with area events and the
// controller resolution.
func TestServer_ConfigureReportsAndAreas(t *testing.T) {
	tx := &fakeTx{code: 200}
	var events []string
	var mu sync.Mutex
	s, err := NewServer(ServiceMCPTT, "sip:vas@frmcs", tx, func(c, a string, in bool) {
		mu.Lock()
		events = append(events, c+":"+a+":"+map[bool]string{true: "in", false: "out"}[in])
		mu.Unlock()
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	north, _ := PolygonArea([][2]float64{{51.6, -0.3}, {51.6, 0.1}, {51.8, 0.1}, {51.8, -0.3}})
	south, _ := Circle(51.4, -0.1, 20000)
	if err := s.AddArea(Area{Name: "north", Shape: north, Controller: "sip:controller-north@frmcs", Priority: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddArea(Area{Name: "south", Shape: south, Controller: "sip:controller-south@frmcs", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	cfg := &Configuration{ConfigScope: ScopeFull, NonEmergencyLocationInformation: &RequestedLocation{GeographicalCoordinate: &struct{}{}, MinimumIntervalLength: 5},
		TriggeringCriteria: TriggeringCriteria{PeriodicReport: &TriggeredInt{TriggerID: "p", Value: 30}}}
	code, _, err := s.Configure("sip:cab-0042@frmcs", "sip:cab@10.0.0.5:5062", "10.0.0.5:5062", cfg)
	if err != nil || code != 200 {
		t.Fatalf("configure: %d %v", code, err)
	}
	og := tx.last()
	if og.Method != "MESSAGE" || og.RequestURI != "sip:cab@10.0.0.5:5062" || og.Target != "10.0.0.5:5062" || og.Headers["P-Asserted-Service"][0] != ServiceMCPTT.ICSI() ||
		og.Headers["Accept-Contact"][0] != AcceptContactICSI(ServiceMCPTT) || og.Headers["P-Asserted-Identity"][0] != "<sip:vas@frmcs>" || og.ContentType != ServiceMCPTT.MIME() {
		t.Fatalf("configuration message: %+v", og)
	}
	report := func(lat, lon float64) mcdata.Response {
		p, _ := NewPoint(lat, lon)
		b, _ := (&Info{Report: &Report{ReportType: ReportNonEmergency, TriggerID: []string{"p"}, CurrentLocation: CurrentLocation{CurrentCoordinate: &p}}}).Marshal(ServiceMCPTT)
		resp, _ := s.HandleMessage(mcdata.Request{Method: "MESSAGE", From: "sip:cab-0042@frmcs", ContentType: ServiceMCPTT.MIME(), Body: b})
		return resp
	}
	if resp := report(51.7, -0.1); resp.Code != 200 {
		t.Fatalf("report %+v", resp)
	}
	if ctrl, ok := s.ControllerFor("sip:cab-0042@frmcs"); !ok || ctrl != "sip:controller-north@frmcs" {
		t.Fatalf("controller %q %v", ctrl, ok)
	}
	if resp := report(51.4, -0.1); resp.Code != 200 {
		t.Fatalf("report %+v", resp)
	}
	if ctrl, _ := s.ControllerFor("sip:cab-0042@frmcs"); ctrl != "sip:controller-south@frmcs" {
		t.Fatalf("controller after move %q", ctrl)
	}
	mu.Lock()
	got := strings.Join(events, " ")
	mu.Unlock()
	if got != "sip:cab-0042@frmcs:north:in sip:cab-0042@frmcs:north:out sip:cab-0042@frmcs:south:in" {
		t.Fatalf("events %q", got)
	}
	if in := s.ClientsIn("south"); len(in) != 1 {
		t.Fatalf("clients in south %v", in)
	}
	rid, code, _, err := s.RequestReport("sip:cab-0042@frmcs", "sip:cab@10.0.0.5:5062", "10.0.0.5:5062")
	if err != nil || code != 200 || rid == "" {
		t.Fatalf("request %v %d %q", err, code, rid)
	}
	if resp, ok := s.HandleMessage(mcdata.Request{From: "x", ContentType: ServiceMCPTT.MIME(), Body: mustMarshal(t, &Info{Request: &Request{RequestID: "1"}})}); !ok || resp.Code != 403 {
		t.Fatalf("a Request toward the server is refused: %+v", resp)
	}
	if snap := s.Snapshot(); snap["stats"].(map[string]int)["reports"] != 2 || len(snap["configured"].([]string)) != 1 {
		t.Fatalf("snapshot %v", snap)
	}
}

// TestAltitudeCoding pins TS 23.032 §6.3: a direction bit (0 = height
// above the WGS84 ellipsoid, 1 = depth below) plus 15 bits of whole
// metres, the top code extended to cover all greater magnitudes, and
// that only an ellipsoid-referenced altitude can be coded at all.
func TestAltitudeCoding(t *testing.T) {
	code, err := EncodeAltitude(120, AltitudeReferenceEllipsoid)
	if err != nil || code != 120 {
		t.Fatalf("encode +120m: %d %v", code, err)
	}
	v, err := DecodeAltitude(code)
	if err != nil || v != 120 {
		t.Fatalf("decode +120m: %v %v", v, err)
	}
	code, err = EncodeAltitude(-45, AltitudeReferenceEllipsoid)
	if err != nil || code != 1<<15|45 {
		t.Fatalf("encode -45m: %#x %v", code, err)
	}
	v, err = DecodeAltitude(code)
	if err != nil || v != -45 {
		t.Fatalf("decode -45m: %v %v", v, err)
	}
	// The top code is extended to cover all greater magnitudes (§6.3).
	code, err = EncodeAltitude(50000, AltitudeReferenceEllipsoid)
	if err != nil || code != maxAlt15 {
		t.Fatalf("encode 50000m clamp: %d %v", code, err)
	}
	if _, err := EncodeAltitude(10, AltitudeReferenceMSL); err == nil {
		t.Fatal("an MSL altitude must not be codeable as TS 23.032 §6.3 (ellipsoid-only)")
	}
	if _, err := DecodeAltitude(1 << 16); err == nil {
		t.Fatal("a 17-bit code must be refused")
	}
}

// TestUncertaintyAndConfidenceCoding pins the TS 23.032 §6.2/§6.4/§6.5
// example tables and their round trip.
func TestUncertaintyAndConfidenceCoding(t *testing.T) {
	// §6.4 table 2: K=20 -> 28.7m.
	k, err := EncodeAltitudeUncertaintyM(28.7)
	if err != nil || k != 20 {
		t.Fatalf("encode 28.7m vertical uncertainty: %d %v", k, err)
	}
	v, err := DecodeAltitudeUncertaintyM(20)
	if err != nil || math.Abs(v-28.7) > 0.1 {
		t.Fatalf("decode K=20 vertical uncertainty: %v %v", v, err)
	}
	if _, err := DecodeAltitudeUncertaintyM(255); err == nil {
		t.Fatal("an 8-bit uncertainty code must be refused")
	}
	// §6.2 table 1: K=20 -> 57.3m, K=1 -> 1m exactly.
	v, err = DecodeUncertaintyM(20)
	if err != nil || math.Abs(v-57.3) > 0.1 {
		t.Fatalf("decode K=20 horizontal uncertainty: %v %v", v, err)
	}
	k, err = EncodeUncertaintyM(1)
	if err != nil || k != 1 {
		t.Fatalf("encode 1m horizontal uncertainty: %d %v", k, err)
	}
	k, err = EncodeUncertaintyM(0)
	if err != nil || k != 0 {
		t.Fatalf("zero uncertainty encodes to K=0: %d %v", k, err)
	}
	if _, err := EncodeUncertaintyM(-1); err == nil {
		t.Fatal("a negative uncertainty must be refused")
	}
	// §6.5 confidence: identity mapping, 0 and 101..127 are "no
	// information" / reserved, never a usable percentage.
	pct, err := DecodeConfidence(87)
	if err != nil || pct != 87 {
		t.Fatalf("decode confidence 87: %v %v", pct, err)
	}
	if _, err := EncodeConfidence(101); err == nil {
		t.Fatal("confidence above 100% must be refused")
	}
	if _, err := DecodeConfidence(128); err == nil {
		t.Fatal("a reserved confidence code must be refused")
	}
}

// TestAltitudeXMLRoundTrip pins TS 24.379 Annex F.3.2's own <altitude>/
// <horizontalaccuracy>/<verticalaccuracy> element names and this
// package's ExtNamespace elements for what the spec leaves undefined
// (confidence, source, reference, floor), and that they round-trip
// through Marshal/Parse exactly.
func TestAltitudeXMLRoundTrip(t *testing.T) {
	alt := &Altitude{MetresUp: 42, HorizontalUncertaintyM: 5, VerticalUncertaintyM: 2, ConfidencePct: 68, Source: AltitudeSourceGNSS, Reference: AltitudeReferenceEllipsoid}
	floor := &FloorDesignation{Building: "hq-tower", Floor: 7}
	p, err := NewPointWithVertical(51.5, -0.12, alt, floor)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := (&Info{Report: &Report{ReportType: ReportNonEmergency, TriggerID: []string{"t"}, CurrentLocation: CurrentLocation{CurrentCoordinate: &p}}}).Marshal(ServiceMCPTT)
	if err != nil {
		t.Fatal(err)
	}
	s := string(rep)
	for _, want := range []string{
		`<altitude type="Normal"><twobytes>42</twobytes></altitude>`,
		`<horizontalaccuracy type="Normal">`, `<verticalaccuracy type="Normal">`,
		`<AltitudeMetresUp xmlns="urn:mmt:mcx:mclocation-ext:1.0">42</AltitudeMetresUp>`,
		`<AltitudeConfidence xmlns="urn:mmt:mcx:mclocation-ext:1.0">68</AltitudeConfidence>`,
		`<AltitudeSource xmlns="urn:mmt:mcx:mclocation-ext:1.0">gnss</AltitudeSource>`,
		`<AltitudeReference xmlns="urn:mmt:mcx:mclocation-ext:1.0">ellipsoid</AltitudeReference>`,
		`<Building xmlns="urn:mmt:mcx:mclocation-ext:1.0">hq-tower</Building>`,
		`<Floor xmlns="urn:mmt:mcx:mclocation-ext:1.0">7</Floor>`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("xml lacks %q:\n%s", want, s)
		}
	}
	back, err := Parse(ServiceMCPTT, rep)
	if err != nil {
		t.Fatal(err)
	}
	gotAlt, gotFloor, err := back.Report.CurrentLocation.CurrentCoordinate.Vertical()
	if err != nil {
		t.Fatal(err)
	}
	if gotAlt == nil || gotAlt.MetresUp != 42 || gotAlt.Source != AltitudeSourceGNSS || gotAlt.Reference != AltitudeReferenceEllipsoid || gotAlt.ConfidencePct != 68 {
		t.Fatalf("decoded altitude %+v", gotAlt)
	}
	if math.Abs(gotAlt.HorizontalUncertaintyM-5) > 2 || math.Abs(gotAlt.VerticalUncertaintyM-2) > 2 {
		t.Fatalf("decoded uncertainty %+v", gotAlt)
	}
	if gotFloor == nil || gotFloor.Building != "hq-tower" || gotFloor.Floor != 7 {
		t.Fatalf("decoded floor %+v", gotFloor)
	}
}

// TestFixWithoutAltitudeNeverReportsZero is the structural fix for
// PS-FEATURE-GAPS-2026-09-07 §1.3: a point built with no altitude
// decodes to a nil Altitude, never one with MetresUp 0, both at the
// Point level and end-to-end through a client's report.
func TestFixWithoutAltitudeNeverReportsZero(t *testing.T) {
	p, err := NewPoint(51.5, -0.12)
	if err != nil {
		t.Fatal(err)
	}
	alt, floor, err := p.Vertical()
	if err != nil {
		t.Fatal(err)
	}
	if alt != nil {
		t.Fatalf("a point built with no altitude must decode to a nil Altitude, got %+v", alt)
	}
	if floor != nil {
		t.Fatalf("no floor was given, got %+v", floor)
	}

	tx := &fakeTx{code: 200}
	c, err := NewClient(ServiceMCPTT, "sip:unit@frmcs", tx, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Configuration{ConfigScope: ScopeFull,
		NonEmergencyLocationInformation: &RequestedLocation{GeographicalCoordinate: &struct{}{}, MinimumIntervalLength: 1},
		TriggeringCriteria:              TriggeringCriteria{SignallingEvent: &SignallingEvent{LocationConfigurationReceived: &Triggered{TriggerID: "cfg"}}}}
	c.Update(Fix{Lat: 51.5, Lon: -0.12}) // no Altitude, no Floor
	if _, ok := c.HandleMessage(mcdata.Request{Method: "MESSAGE", ContentType: ServiceMCPTT.MIME(), Body: mustMarshal(t, &Info{Configuration: cfg}), From: "sip:vas@frmcs"}, "sip:vas-psi@frmcs"); !ok {
		t.Fatal("configure")
	}
	waitCount(t, tx, 1)
	info, err := Parse(ServiceMCPTT, tx.last().Body)
	if err != nil {
		t.Fatal(err)
	}
	if info.Report.CurrentLocation.CurrentCoordinate.AnyExt != nil {
		t.Fatalf("a fix with no altitude must not carry a vertical anyExt at all: %+v", info.Report.CurrentLocation.CurrentCoordinate.AnyExt)
	}
}

// TestAltitudeRefusals exercises the explicit error paths: an
// unrecognised source or reference, an MSL altitude that is
// representable but never coerced into the ellipsoid-only <altitude>
// element, a decoded body whose <altitude> contradicts its own declared
// reference, and a floor designation without a Building.
func TestAltitudeRefusals(t *testing.T) {
	bad := &Altitude{MetresUp: 1, Source: "lidar", Reference: AltitudeReferenceEllipsoid}
	if _, err := NewPointWithVertical(0, 0, bad, nil); err == nil {
		t.Fatal("an unrecognised altitude source must be refused")
	}
	bad2 := &Altitude{MetresUp: 1, Source: AltitudeSourceGNSS, Reference: "wgs84"}
	if _, err := NewPointWithVertical(0, 0, bad2, nil); err == nil {
		t.Fatal("an unrecognised altitude reference must be refused")
	}

	// An MSL altitude is representable (this package's own extension,
	// AltitudeMetresUp) but never coerced into the TS 23.032 §6.3
	// <altitude> element, which is ellipsoid-relative only.
	msl := &Altitude{MetresUp: 12, Source: AltitudeSourceBarometric, Reference: AltitudeReferenceMSL}
	p, err := NewPointWithVertical(51.5, -0.12, msl, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.AnyExt.Altitude != nil {
		t.Fatal("an MSL altitude must not be coded into the ellipsoid-only <altitude> element")
	}
	gotAlt, _, err := p.Vertical()
	if err != nil || gotAlt == nil || gotAlt.MetresUp != 12 || gotAlt.Reference != AltitudeReferenceMSL || gotAlt.Source != AltitudeSourceBarometric {
		t.Fatalf("MSL altitude round trip: %+v %v", gotAlt, err)
	}

	// A parsed body whose <altitude> is present but whose declared
	// reference is not the ellipsoid is a protocol error, not a value to
	// guess at.
	base, err := NewPoint(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tampered := base
	tampered.AnyExt = &PointVertical{Altitude: &AltitudeCoordinate{Type: "Normal", TwoBytes: 10}, Reference: string(AltitudeReferenceMSL), Source: string(AltitudeSourceGNSS)}
	if _, _, err := tampered.Vertical(); err == nil {
		t.Fatal("an <altitude> element with a non-ellipsoid declared reference must be refused")
	}

	// A floor designation needs a Building identifier.
	if _, err := NewPointWithVertical(0, 0, nil, &FloorDesignation{Floor: 3}); err == nil {
		t.Fatal("a floor designation without a Building must be refused")
	}
}

// TestGeographicalArea_AltitudeRange is PS-FEATURE-GAPS-2026-09-07 §1.3
// item 5: an area bounded in altitude, tested for a fix above, inside,
// below and with unknown altitude, plus one on a non-ellipsoid
// reference (which is exactly as unusable to a vertical bound as no
// altitude at all — the bound is defined against the ellipsoid, TS
// 23.032 §6.3's only reference).
func TestGeographicalArea_AltitudeRange(t *testing.T) {
	flat, err := Circle(51.51, -0.12, 300)
	if err != nil {
		t.Fatal(err)
	}
	bounded, err := flat.WithAltitudeRange(10, 40) // e.g. floors 3-10 of a tower
	if err != nil {
		t.Fatal(err)
	}
	inEllipsoid := &Altitude{MetresUp: 25, Source: AltitudeSourceGNSS, Reference: AltitudeReferenceEllipsoid}
	aboveEllipsoid := &Altitude{MetresUp: 100, Source: AltitudeSourceGNSS, Reference: AltitudeReferenceEllipsoid}
	belowEllipsoid := &Altitude{MetresUp: 2, Source: AltitudeSourceGNSS, Reference: AltitudeReferenceEllipsoid}
	msl := &Altitude{MetresUp: 25, Source: AltitudeSourceBarometric, Reference: AltitudeReferenceMSL}

	lat, lon := 51.511, -0.121 // inside the horizontal circle
	if !bounded.ContainsAt(lat, lon, inEllipsoid) {
		t.Fatal("a fix inside both the horizontal circle and the altitude range must be contained")
	}
	if bounded.ContainsAt(lat, lon, aboveEllipsoid) {
		t.Fatal("a fix above the altitude range must not be contained")
	}
	if bounded.ContainsAt(lat, lon, belowEllipsoid) {
		t.Fatal("a fix below the altitude range must not be contained")
	}
	if bounded.ContainsAt(lat, lon, nil) {
		t.Fatal("a fix with unknown altitude must not satisfy a vertically bounded area — no basis to assume it is inside")
	}
	if bounded.ContainsAt(lat, lon, msl) {
		t.Fatal("an altitude on a reference other than the ellipsoid must not satisfy an ellipsoid-referenced range")
	}
	// Horizontally outside: the vertical bound cannot rescue it.
	if bounded.ContainsAt(51.6, -0.3, inEllipsoid) {
		t.Fatal("a fix outside the horizontal shape must not be contained regardless of altitude")
	}
	// An area with no altitude range behaves exactly as Contains.
	if !flat.ContainsAt(lat, lon, nil) {
		t.Fatal("an unbounded area must ignore altitude entirely, matching Contains")
	}
	if _, err := flat.WithAltitudeRange(40, 10); err == nil {
		t.Fatal("a descending altitude range must be refused")
	}

	// The bound survives an XML round trip inside a trigger area.
	g := &GeographicalAreaChange{EnterSpecificAreaType: []SpecificArea{{TriggerID: "enter-floors", GeographicalArea: bounded}}}
	cfg := &Configuration{ConfigScope: ScopeFull, NonEmergencyLocationInformation: &RequestedLocation{GeographicalCoordinate: &struct{}{}, MinimumIntervalLength: 1},
		TriggeringCriteria: TriggeringCriteria{GeographicalAreaChange: g}}
	body, err := (&Info{Configuration: cfg}).Marshal(ServiceMCPTT)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(ServiceMCPTT, body)
	if err != nil {
		t.Fatal(err)
	}
	area := back.Configuration.TriggeringCriteria.GeographicalAreaChange.EnterSpecificAreaType[0].GeographicalArea
	minM, maxM, ok := area.AltitudeRange()
	if !ok || minM != 10 || maxM != 40 {
		t.Fatalf("altitude range round trip: %v %v %v", minM, maxM, ok)
	}
}

// TestClient_VerticalAreaTrigger drives a client's area entry/exit
// triggers with a vertically bounded area end to end: entering the
// horizontal area at the wrong altitude does not fire, entering at the
// right altitude does, and a fix with unknown altitude never fires a
// vertically bounded trigger (PS-FEATURE-GAPS-2026-09-07 §1.3 item 5).
func TestClient_VerticalAreaTrigger(t *testing.T) {
	tx := &fakeTx{code: 200}
	c, err := NewClient(ServiceMCPTT, "sip:cab-0042@frmcs", tx, nil)
	if err != nil {
		t.Fatal(err)
	}
	flat, err := Circle(51.51, -0.12, 300)
	if err != nil {
		t.Fatal(err)
	}
	floor3to10, err := flat.WithAltitudeRange(10, 40)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Configuration{ConfigScope: ScopeFull,
		NonEmergencyLocationInformation: &RequestedLocation{GeographicalCoordinate: &struct{}{}, MinimumIntervalLength: 1},
		TriggeringCriteria: TriggeringCriteria{
			GeographicalAreaChange: &GeographicalAreaChange{EnterSpecificAreaType: []SpecificArea{{TriggerID: "enter-floors", GeographicalArea: floor3to10}}}}}
	if resp, ok := c.HandleMessage(mcdata.Request{Method: "MESSAGE", ContentType: ServiceMCPTT.MIME(), Body: mustMarshal(t, &Info{Configuration: cfg}), From: "sip:vas@frmcs"}, "sip:vas-psi@frmcs"); !ok || resp.Code != 200 {
		t.Fatalf("configure: %v %+v", ok, resp)
	}
	// Inside the circle but with no altitude at all: must not fire.
	c.Update(Fix{Lat: 51.511, Lon: -0.121})
	if tx.count() != 0 {
		t.Fatal("a fix with unknown altitude must not fire a vertically bounded area trigger")
	}
	// Inside the circle but above the altitude band: must not fire.
	c.Update(Fix{Lat: 51.511, Lon: -0.121, Altitude: &Altitude{MetresUp: 100, Source: AltitudeSourceGNSS, Reference: AltitudeReferenceEllipsoid}})
	if tx.count() != 0 {
		t.Fatal("a fix above the altitude band must not fire the trigger")
	}
	// Inside the circle and inside the altitude band: must fire.
	c.Update(Fix{Lat: 51.511, Lon: -0.121, Altitude: &Altitude{MetresUp: 25, Source: AltitudeSourceGNSS, Reference: AltitudeReferenceEllipsoid}})
	waitCount(t, tx, 1)
	info, err := Parse(ServiceMCPTT, tx.last().Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Report.TriggerID) == 0 || info.Report.TriggerID[0] != "enter-floors" {
		t.Fatalf("expected enter-floors trigger, got %+v", info.Report.TriggerID)
	}
}
