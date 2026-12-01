// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package appcat

import (
	"strings"
	"testing"
)

const doc = `{"apps":[
 {"id":"x.rec","name":"REC","owner":"UIC","class":"voice","qos":{"fiveQi":65,"arpPriority":1},"mc":"MCPTT","binding":"b","handler":"vas"},
 {"id":"x.voice","name":"Voice","owner":"UIC","class":"voice","qos":{"fiveQi":65,"arpPriority":7},"mc":"MCPTT","binding":"b","handler":"vas"},
 {"id":"x.tcms","name":"TCMS","owner":"UIC","class":"telemetry","qos":{"fiveQi":8,"arpPriority":8},"binding":"b","handler":"tcms"}
]}`

func TestLoadAndResPrio(t *testing.T) {
	c, err := Load([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.All()) != 3 {
		t.Fatalf("want 3 apps, got %d", len(c.All()))
	}
	for _, tc := range []struct{ id, prio string }{{"x.rec", "PRIO_16"}, {"x.voice", "PRIO_10"}, {"x.tcms", "PRIO_9"}} {
		a, ok := c.ByID(tc.id)
		if !ok {
			t.Fatalf("%s missing", tc.id)
		}
		got, err := a.ResPrio()
		if err != nil || got != tc.prio {
			t.Errorf("%s: ResPrio = %q, %v; want %s", tc.id, got, err, tc.prio)
		}
	}
	if len(c.ByClass(Voice)) != 2 {
		t.Errorf("ByClass(voice) = %d, want 2", len(c.ByClass(Voice)))
	}
}

// An ARP outside TS 23.501 §5.7.2.2 (1..15) is a catalogue error at load
// time, and ResPrio on a hand-built entry reports rather than clamps.
func TestStrictARP(t *testing.T) {
	bad := strings.Replace(doc, `"arpPriority":8`, `"arpPriority":16`, 1)
	if _, err := Load([]byte(bad)); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("Load accepted ARP 16: %v", err)
	}
	a := App{ID: "x", QoS: QoS{ArpPriority: 0}}
	if p, err := a.ResPrio(); err == nil || p != "" {
		t.Fatalf("ResPrio clamped ARP 0 to %q", p)
	}
}

// The catalogue-neutral MC QoS binding: MCPTT entry → service + priority;
// a non-MC entry has no binding.
func TestBinding(t *testing.T) {
	c, _ := Load([]byte(doc))
	rec, _ := c.ByID("x.rec")
	b, err := Binding(rec)
	if err != nil || b.ResPrio != "PRIO_16" {
		t.Fatalf("Binding(rec) = %+v, %v", b, err)
	}
	tcms, _ := c.ByID("x.tcms")
	if _, err := Binding(tcms); err == nil {
		t.Fatal("Binding(non-MC) succeeded")
	}
}
