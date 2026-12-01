// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcqos

import (
	"strings"
	"testing"
)

// TestForBinding_DerivesFromBinding — a request built from a binding
// takes its MC service type and ReservPriority from the binding, so
// an application's QoS is defined once, in its catalogue.
func TestForBinding_DerivesFromBinding(t *testing.T) {
	cases := []struct {
		b         Binding
		wantIDKey string
	}{
		{Binding{AppID: "rec", Service: MCPTT, ResPrio: "PRIO_16"}, "mcpttId"},
		{Binding{AppID: "cctv", Service: MCVideo, ResPrio: "PRIO_13"}, "mcVideoId"},
		{Binding{AppID: "bogie", Service: MCData, ResPrio: "PRIO_12"}, "mcDataId"},
	}
	for _, c := range cases {
		req, err := ForBinding(c.b, Request{Supi: "imsi-1", Dnn: "frmcs", McID: "id-1"})
		if err != nil {
			t.Fatalf("ForBinding(%s): %v", c.b.AppID, err)
		}
		body, err := req.Body()
		if err != nil {
			t.Fatalf("Body(%s): %v", c.b.AppID, err)
		}
		if body[c.wantIDKey] != "id-1" {
			t.Fatalf("%s must invoke %s, got %v", c.b.AppID, c.wantIDKey, body)
		}
		if body["resPrio"] != c.b.ResPrio {
			t.Fatalf("%s resPrio = %v, want %s", c.b.AppID, body["resPrio"], c.b.ResPrio)
		}
	}
}

// TestForBinding_ExplicitResPrioWins — a ResPrio set on the base
// request overrides the binding's.
func TestForBinding_ExplicitResPrioWins(t *testing.T) {
	req, err := ForBinding(Binding{AppID: "rec", Service: MCPTT, ResPrio: "PRIO_16"},
		Request{ResPrio: "PRIO_8", McID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := req.Body()
	if body["resPrio"] != "PRIO_8" {
		t.Fatalf("explicit resPrio must win, got %v", body["resPrio"])
	}
}

// TestForBinding_Rejections — no MC service, or no valid
// ReservPriority anywhere, is an error rather than a substituted
// default.
func TestForBinding_Rejections(t *testing.T) {
	cases := []struct {
		name string
		b    Binding
		base Request
		want string
	}{
		{"unspecified service", Binding{AppID: "pis"}, Request{}, "not a mission-critical service"},
		{"unknown service", Binding{AppID: "x", Service: Service(9), ResPrio: "PRIO_1"}, Request{}, "not a mission-critical service"},
		{"no priority", Binding{AppID: "rec", Service: MCPTT}, Request{}, "ReservPriority"},
		{"bad binding priority", Binding{AppID: "rec", Service: MCPTT, ResPrio: "PRIO_17"}, Request{}, "ReservPriority"},
		{"bad override", Binding{AppID: "rec", Service: MCPTT, ResPrio: "PRIO_16"}, Request{ResPrio: "PRIO_0"}, "ReservPriority"},
	}
	for _, c := range cases {
		if _, err := ForBinding(c.b, c.base); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}
}

// TestParseResPrio pins the TS 29.514 §5.6.3.4 enumeration exactly:
// PRIO_1..PRIO_16 and nothing else.
func TestParseResPrio(t *testing.T) {
	for n := 1; n <= 16; n++ {
		s := "PRIO_" + itoa(n)
		got, err := ParseResPrio(s)
		if err != nil || got != n {
			t.Fatalf("ParseResPrio(%s) = %d, %v", s, got, err)
		}
	}
	for _, bad := range []string{"", "PRIO_0", "PRIO_17", "PRIO_01", "prio_1", "PRIO_1 ", " PRIO_1", "PRIO_", "PRIO_+1", "16"} {
		if _, err := ParseResPrio(bad); err == nil {
			t.Fatalf("ParseResPrio(%q) must fail", bad)
		}
	}
}

// TestResPrioFromARP pins PRIO_n = 17 − arp over the TS 23.501
// §5.7.2.2 range and rejects everything outside it.
func TestResPrioFromARP(t *testing.T) {
	want := map[int]string{1: "PRIO_16", 3: "PRIO_14", 4: "PRIO_13", 5: "PRIO_12", 7: "PRIO_10", 15: "PRIO_2"}
	for arp, prio := range want {
		got, err := ResPrioFromARP(arp)
		if err != nil || got != prio {
			t.Fatalf("ResPrioFromARP(%d) = %q, %v; want %q", arp, got, err, prio)
		}
	}
	for _, bad := range []int{0, 16, -1, 100} {
		if _, err := ResPrioFromARP(bad); err == nil {
			t.Fatalf("ResPrioFromARP(%d) must fail", bad)
		}
	}
}
