// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import "testing"

// TestResPrioFor — sub-app → ReservPriority mapping (core maps PRIO_n
// to ARP 17−n per TS 23.501 §5.7.2.2).
func TestResPrioFor(t *testing.T) {
	for sub, want := range map[SubApp]string{
		SubAppREC:          "PRIO_16",
		SubAppSafetyDevice: "PRIO_16",
		SubAppShunting:     "PRIO_14",
		SubAppVoice:        "PRIO_10",
	} {
		if got := resPrioFor(sub); got != want {
			t.Fatalf("resPrioFor(%s) = %s, want %s", sub, got, want)
		}
	}
}

// TestRailwayPolicy — REC and the safety device are mandatory-accept
// and bypass the affiliation gate; voice and shunting are not.
func TestRailwayPolicy(t *testing.T) {
	p := railwayPolicy()
	for _, s := range []SubApp{SubAppREC, SubAppSafetyDevice} {
		if !p.MandatoryAccept(s) || !p.AffiliationBypass(s) {
			t.Fatalf("%s must be mandatory-accept and bypass affiliation (FRS §10.11 / §5.1)", s)
		}
	}
	for _, s := range []SubApp{SubAppVoice, SubAppShunting} {
		if p.MandatoryAccept(s) || p.AffiliationBypass(s) {
			t.Fatalf("%s must follow the floor controller and the affiliation gate", s)
		}
	}
	if p.Classify("mcpttgroup.emergency") != SubAppREC || p.Priority(SubAppREC) != 255 {
		t.Fatal("emergency → REC at priority 255")
	}
}
