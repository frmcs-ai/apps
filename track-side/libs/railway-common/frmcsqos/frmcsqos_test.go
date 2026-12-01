// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsqos

import (
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcqos"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcscat"
)

func body(t *testing.T, r mcqos.Request) map[string]any {
	t.Helper()
	b, err := r.Body()
	if err != nil {
		t.Fatalf("Body: %v", err)
	}
	return b
}

// TestForApp_DerivesFromCatalogue — a request built from a catalogue
// entry takes its MC service type + ReservPriority from the catalogue,
// so the QoS is defined once in frmcscat.
func TestForApp_DerivesFromCatalogue(t *testing.T) {
	cat := frmcscat.Default()

	rec, _ := cat.ByID("uic.rec") // MCPTT, ARP 1
	req, err := ForApp(rec, mcqos.Request{Supi: "imsi-1", Dnn: "frmcs", McID: "sip:x@rail"})
	if err != nil {
		t.Fatalf("ForApp(uic.rec): %v", err)
	}
	b := body(t, req)
	if _, ok := b["mcpttId"]; !ok {
		t.Fatalf("uic.rec must invoke MCPTT (mcpttId), got %v", b)
	}
	if b["resPrio"] != "PRIO_16" {
		t.Fatalf("uic.rec resPrio = %v, want PRIO_16 (ARP 1)", b["resPrio"])
	}

	cctv, _ := cat.ByID("uic.cctv") // MCVideo, ARP 4
	req, err = ForApp(cctv, mcqos.Request{Supi: "imsi-1", Dnn: "frmcs", McID: "cctv-1"})
	if err != nil {
		t.Fatalf("ForApp(uic.cctv): %v", err)
	}
	b = body(t, req)
	if _, ok := b["mcVideoId"]; !ok || b["resPrio"] != "PRIO_13" {
		t.Fatalf("uic.cctv must be MCVideo/PRIO_13 (ARP 4), got %v", b)
	}

	bogie, _ := cat.ByID("mmt.iot.bogie-health") // MCData, ARP 5
	req, err = ForApp(bogie, mcqos.Request{Supi: "imsi-1", Dnn: "frmcs", McID: "bogie"})
	if err != nil {
		t.Fatalf("ForApp(bogie-health): %v", err)
	}
	b = body(t, req)
	if _, ok := b["mcDataId"]; !ok || b["resPrio"] != "PRIO_12" {
		t.Fatalf("bogie-health must be MCData/PRIO_12 (ARP 5), got %v", b)
	}
}

// TestForApp_ExplicitResPrioWins — a ResPrio set on the base request
// overrides the catalogue default.
func TestForApp_ExplicitResPrioWins(t *testing.T) {
	rec, _ := frmcscat.Default().ByID("uic.rec")
	req, err := ForApp(rec, mcqos.Request{ResPrio: "PRIO_8", McID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if body(t, req)["resPrio"] != "PRIO_8" {
		t.Fatalf("explicit resPrio must win, got %v", body(t, req)["resPrio"])
	}
}

// TestForApp_NonMCRejected — a non-MC app (uic.pis) has no MC QoS to
// invoke.
func TestForApp_NonMCRejected(t *testing.T) {
	pis, _ := frmcscat.Default().ByID("uic.pis")
	if _, err := ForApp(pis, mcqos.Request{}); err == nil {
		t.Fatalf("uic.pis is non-MC; ForApp must error")
	}
}

// TestBinding_ARPOutOfRangeRejected — a catalogue entry declaring an
// ARP outside TS 23.501 §5.7.2.2 is reported, not clamped.
func TestBinding_ARPOutOfRangeRejected(t *testing.T) {
	for _, arp := range []int{0, 16} {
		app := frmcscat.App{ID: "test.bad", MC: frmcscat.MCPTT, QoS: frmcscat.QoS{FiveQI: 65, ArpPriority: arp}}
		if _, err := Binding(app); err == nil {
			t.Fatalf("ARP %d must be rejected", arp)
		}
	}
}

// TestBinding_EveryCatalogueMCEntryBinds — every mission-critical
// entry in the default catalogue yields a valid binding, so no
// catalogue row can silently lose its QoS.
func TestBinding_EveryCatalogueMCEntryBinds(t *testing.T) {
	for _, app := range frmcscat.Default().All() {
		if app.MC == frmcscat.NonMC {
			continue
		}
		if _, err := Binding(app); err != nil {
			t.Fatalf("catalogue entry %q: %v", app.ID, err)
		}
	}
}
