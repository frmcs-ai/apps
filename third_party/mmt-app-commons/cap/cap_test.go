// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cap

import (
	"strings"
	"testing"
	"time"
)

// The CAP 1.2 specification's Appendix A.2 "Severe Thunderstorm Warning"
// shape: one info, one polygon area.
func sample() *Alert {
	return &Alert{
		Identifier: "KSTO1055887203", Sender: "KSTO@NWS.NOAA.GOV", Sent: "2003-06-17T14:57:00-07:00",
		Status: "Actual", MsgType: "Alert", Scope: "Public",
		Info: []Info{{
			Category: []string{"Met"}, Event: "SEVERE THUNDERSTORM", ResponseType: []string{"Shelter"},
			Urgency: "Immediate", Severity: "Severe", Certainty: "Observed",
			Expires: "2003-06-17T16:00:00-07:00", Headline: "SEVERE THUNDERSTORM WARNING",
			Area: []Area{{AreaDesc: "EXTREME NORTH CENTRAL TUOLUMNE COUNTY",
				Polygon: []string{"38.47,-120.14 38.34,-119.95 38.52,-119.74 38.62,-119.89 38.47,-120.14"}}},
		}},
	}
}

func TestRoundTrip(t *testing.T) {
	doc, err := sample().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	s := string(doc)
	for _, want := range []string{`<alert xmlns="urn:oasis:names:tc:emergency:cap:1.2">`, "<identifier>KSTO1055887203</identifier>", "<polygon>38.47,-120.14", "<urgency>Immediate</urgency>"} {
		if !strings.Contains(s, want) {
			t.Fatalf("document lacks %s:\n%s", want, s)
		}
	}
	back, err := Parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	if back.Identifier != "KSTO1055887203" || back.Info[0].Area[0].AreaDesc == "" || back.Ref() != "KSTO@NWS.NOAA.GOV,KSTO1055887203,2003-06-17T14:57:00-07:00" {
		t.Fatalf("parsed %+v", back)
	}
	shapes, err := back.Info[0].Area[0].Shapes()
	if err != nil || len(shapes) != 1 {
		t.Fatal(err)
	}
	if !shapes[0].Contains(Point{38.48, -119.95}) || shapes[0].Contains(Point{39.0, -119.95}) {
		t.Fatal("point-in-polygon wrong")
	}
	if !back.Expired(time.Date(2003, 6, 18, 0, 0, 0, 0, time.UTC)) || back.Expired(time.Date(2003, 6, 17, 22, 30, 0, 0, time.UTC)) {
		t.Fatal("expiry wrong")
	}
}

func TestValidation(t *testing.T) {
	cases := map[string]func(a *Alert){
		"status":     func(a *Alert) { a.Status = "Real" },
		"msgType":    func(a *Alert) { a.MsgType = "Warn" },
		"scope":      func(a *Alert) { a.Scope = "Everyone" },
		"restricted": func(a *Alert) { a.Scope = "Restricted" },
		"update-ref": func(a *Alert) { a.MsgType = "Update" },
		"sent-Z":     func(a *Alert) { a.Sent = "2003-06-17T14:57:00Z" },
		"sender-sp":  func(a *Alert) { a.Sender = "a b" },
		"category":   func(a *Alert) { a.Info[0].Category = []string{"Weather"} },
		"severity":   func(a *Alert) { a.Info[0].Severity = "High" },
		"polygon-3":  func(a *Alert) { a.Info[0].Area[0].Polygon = []string{"1,1 2,2 1,1"} },
		"polygon-open": func(a *Alert) {
			a.Info[0].Area[0].Polygon = []string{"1,1 2,2 3,1 1,2"}
		},
		"circle":  func(a *Alert) { a.Info[0].Area[0].Circle = []string{"1,1"} },
		"ceiling": func(a *Alert) { c := 100.0; a.Info[0].Area[0].Ceiling = &c },
		"note":    func(a *Alert) { a.Status = "Exercise" },
	}
	for name, mutate := range cases {
		a := sample()
		mutate(a)
		if _, err := a.Marshal(); err == nil {
			t.Errorf("%s: violation not refused", name)
		}
	}
	if _, err := Parse([]byte(`<alert xmlns="urn:oasis:names:tc:emergency:cap:1.1"><identifier>x</identifier></alert>`)); err == nil || !strings.Contains(err.Error(), "cap:1.1") {
		t.Fatalf("CAP 1.1 must be refused, got %v", err)
	}
	u := sample()
	u.MsgType, u.References = "Update", sample().Ref()
	if _, err := u.Marshal(); err != nil {
		t.Fatal(err)
	}
	if FormatDateTime(time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)) != "2026-09-03T10:00:00-00:00" {
		t.Fatal(FormatDateTime(time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)))
	}
}

func TestGeometry(t *testing.T) {
	c, err := ParseCircle("12.9716,77.5946 5")
	if err != nil {
		t.Fatal(err)
	}
	if !c.Contains(Point{12.99, 77.60}) || c.Contains(Point{13.10, 77.60}) {
		t.Fatal("circle containment wrong")
	}
	line := Polyline{{12.90, 77.50}, {13.05, 77.70}} // ~28 km, passes near the centre
	if !line.Intersects(c, 0.5) {
		t.Fatal("sampled polyline must intersect the circle")
	}
	if line.Intersects(c, 0) {
		t.Fatal("vertex-only sampling must miss: neither vertex is inside")
	}
	far := Polyline{{20, 80}, {21, 81}}
	if far.Intersects(c, 0.5) {
		t.Fatal("distant polyline must not intersect")
	}
	if d := DistanceKm(Point{0, 0}, Point{0, 1}); d < 111 || d > 112 {
		t.Fatalf("1 degree of longitude at the equator = %.1f km", d)
	}
}
