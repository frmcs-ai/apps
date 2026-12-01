// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import "testing"

func validGroupConfig(id string) *GroupConfigDocument {
	return &GroupConfigDocument{
		GroupID:           id,
		DisplayName:       "Alpha",
		SupportedServices: []string{testMCPTTICSI},
		Members: []GroupMember{
			{URI: "sip:alice@mcx.example.org", ParticipantType: "normal", OnNetworkRequired: true, Priority: 5, ReceptionPriority: 5},
			{URI: "sip:bob@mcx.example.org"},
		},
	}
}

func TestGroupConfigRoundTrip(t *testing.T) {
	prio := uint16(200)
	want := validGroupConfig("sip:alpha@mcx.example.org")
	want.OnNetworkGroupPriority = &prio
	want.ConstituentGroupIDs = nil // set by regroup tests, not the base round trip

	body, err := want.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	got, err := ParseGroupConfigDocument(body)
	if err != nil {
		t.Fatalf("ParseGroupConfigDocument: %v\n%s", err, body)
	}
	if got.GroupID != want.GroupID || got.DisplayName != want.DisplayName {
		t.Fatalf("identity round trip mismatch: %+v", got)
	}
	if len(got.SupportedServices) != 1 || got.SupportedServices[0] != testMCPTTICSI {
		t.Fatalf("supported-services round trip mismatch: %+v", got.SupportedServices)
	}
	if len(got.Members) != 2 || got.Members[0] != want.Members[0] || got.Members[1] != want.Members[1] {
		t.Fatalf("member round trip mismatch: %+v", got.Members)
	}
	if got.OnNetworkGroupPriority == nil || *got.OnNetworkGroupPriority != 200 {
		t.Fatalf("on-network-group-priority round trip mismatch: %+v", got.OnNetworkGroupPriority)
	}
}

func TestGroupConfigRegroupRoundTrip(t *testing.T) {
	want := validGroupConfig("sip:temp@mcx.example.org")
	want.ConstituentGroupIDs = []string{"sip:alpha@mcx.example.org", "sip:beta@mcx.example.org"}
	body, err := want.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	got, err := ParseGroupConfigDocument(body)
	if err != nil {
		t.Fatalf("ParseGroupConfigDocument: %v", err)
	}
	if len(got.ConstituentGroupIDs) != 2 || got.ConstituentGroupIDs[0] != want.ConstituentGroupIDs[0] || got.ConstituentGroupIDs[1] != want.ConstituentGroupIDs[1] {
		t.Fatalf("constituent-group round trip mismatch: %+v", got.ConstituentGroupIDs)
	}
}

func TestGroupConfigRefusals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*GroupConfigDocument)
		want   string
	}{
		{"no group ID", func(d *GroupConfigDocument) { d.GroupID = "" }, "needs the list-service uri"},
		{"no supported services", func(d *GroupConfigDocument) { d.SupportedServices = nil }, "needs at least one supported-services entry"},
		{"empty supported service", func(d *GroupConfigDocument) { d.SupportedServices = []string{""} }, "empty supported-services entry"},
		{"duplicate supported service", func(d *GroupConfigDocument) {
			d.SupportedServices = append(d.SupportedServices, d.SupportedServices[0])
		}, "more than once"},
		{"member without uri", func(d *GroupConfigDocument) { d.Members[0].URI = "" }, "member entry without a uri"},
		{"duplicate member", func(d *GroupConfigDocument) { d.Members[1].URI = d.Members[0].URI }, "more than once"},
		{"priority out of range", func(d *GroupConfigDocument) {
			p := uint16(500)
			d.OnNetworkGroupPriority = &p
		}, "must be in [0,255]"},
		{"constituent names itself", func(d *GroupConfigDocument) { d.ConstituentGroupIDs = []string{d.GroupID} }, "names itself"},
		{"empty constituent", func(d *GroupConfigDocument) { d.ConstituentGroupIDs = []string{""} }, "empty constituent-MCPTT-group-ID"},
		{"duplicate constituent", func(d *GroupConfigDocument) {
			d.ConstituentGroupIDs = []string{"sip:a@x", "sip:a@x"}
		}, "more than once"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := validGroupConfig("sip:alpha@mcx.example.org")
			c.mutate(d)
			_, err := d.Marshal()
			assertConstraintFailure(t, err, c.want)
		})
	}
}

func TestGroupConfigPart(t *testing.T) {
	d := validGroupConfig("sip:alpha@mcx.example.org")
	b, err := d.Part("members")
	if err != nil {
		t.Fatalf("Part(members): %v", err)
	}
	if len(b) == 0 {
		t.Fatal("members part is empty")
	}
	if _, err := d.Part("nope"); err == nil {
		t.Fatal("expected NotFound for an unknown part name")
	}
}
