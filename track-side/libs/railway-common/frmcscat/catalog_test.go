// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcscat

import "testing"

// TestDefaultSeedLoads — the embedded seed parses, validates, and has
// the expected shape (UIC apps + a national app + operator IoT apps).
func TestDefaultSeedLoads(t *testing.T) {
	c := Default()
	if len(c.All()) < 12 {
		t.Fatalf("seed has %d apps, want the full baseline", len(c.All()))
	}
	// Owners span UIC, national, operator — every app is first-class.
	for _, owner := range []string{"UIC", "national", "operator"} {
		if len(c.ByOwner(owner)) == 0 {
			t.Fatalf("no apps for owner %q — the catalogue must unify all", owner)
		}
	}
}

// TestKavachIsFirstClass — India's Kavach is a peer FRMCS safety app,
// not an external add-on: same safety class + vital QoS as ETCS ATP,
// its own national binding.
func TestKavachIsFirstClass(t *testing.T) {
	c := Default()
	kav, ok := c.ByID("in.kavach")
	if !ok {
		t.Fatal("in.kavach missing from the catalogue")
	}
	if kav.Namespace() != "in" || kav.Owner != "national" {
		t.Fatalf("kavach namespace/owner = %s/%s, want in/national", kav.Namespace(), kav.Owner)
	}
	if kav.Class != Safety || kav.Safety != "SIL-4" {
		t.Fatalf("kavach must be a SIL-4 safety app, got class=%s safety=%q", kav.Class, kav.Safety)
	}
	etcs, _ := c.ByID("uic.atp-etcs")
	if kav.Class != etcs.Class || kav.QoS.ArpPriority != etcs.QoS.ArpPriority {
		t.Fatalf("kavach must share ETCS ATP's class + vital ARP (national ATP variant)")
	}
	if kav.Binding == etcs.Binding {
		t.Fatalf("kavach must carry its own national payload standard, not ETCS Subset-037")
	}
}

// TestIoTAppsBindOneM2M — the IoT apps are catalogue entries whose
// transport binding is oneM2M (not a separate bolted-on plane).
func TestIoTAppsBindOneM2M(t *testing.T) {
	c := Default()
	for _, id := range []string{"mmt.iot.bogie-health", "mmt.iot.wayside-sensor"} {
		a, ok := c.ByID(id)
		if !ok {
			t.Fatalf("%s missing", id)
		}
		if a.Namespace() != "mmt" {
			t.Fatalf("%s namespace = %s, want mmt", id, a.Namespace())
		}
		if a.Binding == "" || a.Binding[:6] != "oneM2M" {
			t.Fatalf("%s binding = %q, want a oneM2M binding", id, a.Binding)
		}
		if a.Handler != "frmcs-bridge" {
			t.Fatalf("%s handler = %q, want frmcs-bridge (the oneM2M-bound runtime)", id, a.Handler)
		}
	}
}

// TestResPrioBridgesToMCQoS — an app's ARP resolves to the TS 29.514
// ReservPriority the mission-critical QoS invocation uses, so the
// catalogue directly feeds the QoS layer (ARP 1 → PRIO_16 highest).
func TestResPrioBridgesToMCQoS(t *testing.T) {
	c := Default()
	rec, _ := c.ByID("uic.rec") // ARP 1
	if got, err := rec.ResPrio(); err != nil || got != "PRIO_16" {
		t.Fatalf("REC ResPrio = %s, want PRIO_16 (ARP 1 → 17−1)", got)
	}
	tcms, _ := c.ByID("uic.tcms") // ARP 8
	if got, err := tcms.ResPrio(); err != nil || got != "PRIO_9" {
		t.Fatalf("TCMS ResPrio = %s, want PRIO_9 (ARP 8 → 17−8)", got)
	}
}

// TestValidation — bad entries are rejected.
func TestValidation(t *testing.T) {
	bad := []string{
		`{"apps":[{"id":"norealm","name":"x","class":"data","qos":{"fiveQi":9,"arpPriority":8},"binding":"b","handler":"h"}]}`,
		`{"apps":[{"id":"a.b","name":"x","class":"nope","qos":{"fiveQi":9,"arpPriority":8},"binding":"b","handler":"h"}]}`,
		`{"apps":[{"id":"a.b","name":"x","class":"data","qos":{"fiveQi":9,"arpPriority":99},"binding":"b","handler":"h"}]}`,
		`{"apps":[{"id":"a.b","name":"x","class":"data","qos":{"fiveQi":9,"arpPriority":8},"handler":"h"}]}`,
		`{"apps":[{"id":"a.b","name":"x","class":"data","qos":{"fiveQi":9,"arpPriority":8},"binding":"b","handler":"h"},{"id":"a.b","name":"y","class":"data","qos":{"fiveQi":9,"arpPriority":8},"binding":"b","handler":"h"}]}`,
	}
	for i, b := range bad {
		if _, err := Load([]byte(b)); err == nil {
			t.Fatalf("case %d: expected rejection, got none", i)
		}
	}
}
