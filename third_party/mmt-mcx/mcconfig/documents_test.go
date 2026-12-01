// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"strings"
	"testing"
)

func validServiceConfig() *ServiceConfigDocument {
	return &ServiceConfigDocument{
		Domain:         "mcx.example.org",
		MinLengthAlias: 4,
		Emergency:      ResourcePriority{Namespace: "ets", Priority: "0"},
		ImminentPeril:  ResourcePriority{Namespace: "ets", Priority: "1"},
		Normal:         ResourcePriority{Namespace: "ets", Priority: "4"},
		FunctionalAliases: []FunctionalAlias{
			{Alias: "Incident-Commander", MaxSimultaneousActivations: 1, AllowTakeover: true, Users: []string{"sip:alice@mcx.example.org"}},
		},
	}
}

func TestServiceConfigRoundTrip(t *testing.T) {
	want := validServiceConfig()
	body, err := want.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	got, err := ParseServiceConfigDocument(body)
	if err != nil {
		t.Fatalf("ParseServiceConfigDocument: %v", err)
	}
	if got.Domain != want.Domain || got.MinLengthAlias != want.MinLengthAlias {
		t.Fatalf("round trip mismatch: %+v vs %+v", got, want)
	}
	if got.Emergency != want.Emergency || got.ImminentPeril != want.ImminentPeril || got.Normal != want.Normal {
		t.Fatalf("resource-priority round trip mismatch: %+v", got)
	}
	if len(got.FunctionalAliases) != 1 || got.FunctionalAliases[0].Alias != "Incident-Commander" || got.FunctionalAliases[0].MaxSimultaneousActivations != 1 || !got.FunctionalAliases[0].AllowTakeover {
		t.Fatalf("functional alias round trip mismatch: %+v", got.FunctionalAliases)
	}
	if len(got.FunctionalAliases[0].Users) != 1 || got.FunctionalAliases[0].Users[0] != "sip:alice@mcx.example.org" {
		t.Fatalf("functional alias user list round trip mismatch: %+v", got.FunctionalAliases[0].Users)
	}
}

func TestServiceConfigRefusals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ServiceConfigDocument)
		want   string
	}{
		{"no domain", func(d *ServiceConfigDocument) { d.Domain = "" }, "needs a domain"},
		{"no emergency priority", func(d *ServiceConfigDocument) { d.Emergency = ResourcePriority{} }, "resource-priority needs both"},
		{"no imminent-peril priority", func(d *ServiceConfigDocument) { d.ImminentPeril.Priority = "" }, "resource-priority needs both"},
		{"no normal priority", func(d *ServiceConfigDocument) { d.Normal.Namespace = "" }, "resource-priority needs both"},
		{"functional alias without name", func(d *ServiceConfigDocument) { d.FunctionalAliases[0].Alias = "" }, "needs the <functional-alias> value"},
		{"functional alias zero activations", func(d *ServiceConfigDocument) { d.FunctionalAliases[0].MaxSimultaneousActivations = 0 }, "zero simultaneous activations"},
		{"duplicate functional alias", func(d *ServiceConfigDocument) {
			d.FunctionalAliases = append(d.FunctionalAliases, d.FunctionalAliases[0])
		}, "more than once"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := validServiceConfig()
			c.mutate(d)
			_, err := d.Marshal()
			assertConstraintFailure(t, err, c.want)
		})
	}
}

func TestServiceConfigPart(t *testing.T) {
	d := validServiceConfig()
	b, err := d.Part("resource-priority")
	if err != nil {
		t.Fatalf("Part(resource-priority): %v", err)
	}
	if !strings.Contains(string(b), "emergency-resource-priority") {
		t.Fatalf("resource-priority part missing expected element: %s", b)
	}
	if _, err := d.Part("no-such-part"); err == nil {
		t.Fatal("expected NotFound for an unknown part name")
	} else if f, ok := err.(*Fault); !ok || f.Status != 404 {
		t.Fatalf("expected a 404 NotFound fault, got %v", err)
	}
}

func validUEConfig() *UEConfigDocument {
	return &UEConfigDocument{
		Domain:                  "mcx.example.org",
		Name:                    "Responder UE",
		MaxSimulPrivateCallsN10: 2,
		MaxSimulGroupCallsN4:    3,
		MaxSimulTransmissionsN5: 1,
		GroupPriorities:         []GroupPriority{{GroupID: "sip:alpha@mcx.example.org", Priority: 5}},
		IPv6Preferred:           true,
		RelayService:            true,
		RelayedGroups:           []RelayedGroup{{GroupID: "sip:alpha@mcx.example.org", RelayServiceCode: "1"}},
	}
}

func TestUEConfigRoundTrip(t *testing.T) {
	want := validUEConfig()
	body, err := want.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	got, err := ParseUEConfigDocument(body)
	if err != nil {
		t.Fatalf("ParseUEConfigDocument: %v", err)
	}
	if got.Domain != want.Domain || got.MaxSimulPrivateCallsN10 != want.MaxSimulPrivateCallsN10 {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if len(got.GroupPriorities) != 1 || got.GroupPriorities[0] != want.GroupPriorities[0] {
		t.Fatalf("group priority round trip mismatch: %+v", got.GroupPriorities)
	}
	if !got.RelayService || len(got.RelayedGroups) != 1 || got.RelayedGroups[0] != want.RelayedGroups[0] {
		t.Fatalf("relay round trip mismatch: %+v", got)
	}
}

func TestUEConfigRefusals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*UEConfigDocument)
		want   string
	}{
		{"no domain", func(d *UEConfigDocument) { d.Domain = "" }, "needs a domain"},
		{"N10 too low", func(d *UEConfigDocument) { d.MaxSimulPrivateCallsN10 = 0 }, "Max-Simul-Call-N10 must be in [1,4]"},
		{"N10 too high", func(d *UEConfigDocument) { d.MaxSimulPrivateCallsN10 = 5 }, "Max-Simul-Call-N10 must be in [1,4]"},
		{"N4 zero", func(d *UEConfigDocument) { d.MaxSimulGroupCallsN4 = 0 }, "Max-Simul-Call-N4 must be at least 1"},
		{"N5 zero", func(d *UEConfigDocument) { d.MaxSimulTransmissionsN5 = 0 }, "Max-Simul-Trans-N5 must be at least 1"},
		{"priority out of range", func(d *UEConfigDocument) { d.GroupPriorities[0].Priority = 8 }, "must be in [0,7]"},
		{"duplicate group priority", func(d *UEConfigDocument) {
			d.GroupPriorities = append(d.GroupPriorities, d.GroupPriorities[0])
		}, "more than once"},
		{"relayed group missing code", func(d *UEConfigDocument) { d.RelayedGroups[0].RelayServiceCode = "" }, "needs both the group ID and the Relay-Service-Code"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := validUEConfig()
			c.mutate(d)
			_, err := d.Marshal()
			assertConstraintFailure(t, err, c.want)
		})
	}
}

func assertConstraintFailure(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected a refusal containing %q, got success", want)
	}
	f, ok := err.(*Fault)
	if !ok {
		t.Fatalf("expected a *Fault, got %T: %v", err, err)
	}
	if f.Status != 409 && f.Status != 400 {
		t.Fatalf("expected a validation fault (409/400), got status %d: %v", f.Status, f)
	}
	if !strings.Contains(f.Phrase, want) {
		t.Fatalf("fault phrase %q does not contain %q", f.Phrase, want)
	}
}
