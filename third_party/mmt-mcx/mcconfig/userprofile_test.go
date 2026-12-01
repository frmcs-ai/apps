// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import "testing"

const testMCPTTICSI = "urn:urn-7:3gpp-service.ims.icsi.mcptt"

func validUserProfile() *UserProfileDocument {
	return &UserProfileDocument{
		XUIURI:                         "sip:alice@mcx.example.org",
		ProfileIndex:                   1,
		Name:                           "Alice",
		Active:                         true,
		MCPTTUserID:                    "sip:alice@mcx.example.org",
		MissionCriticalOrganization:    "Fire Department",
		Aliases:                        []string{"Engine-7", "Alice"},
		AuthorizedServices:             []string{testMCPTTICSI},
		AllowPrivateCall:               true,
		AllowPrivateCallToAnyUser:      false,
		AllowRegroup:                   true,
		AllowBroadcastGroupCall:        true,
		AllowAmbientListeningLocal:     true,
		EmergencyGroupCallAuthorized:   true,
		ImminentPerilCallAuthorized:    true,
		EmergencyAlertAuthorized:       true,
		GroupCallPriority:              3,
		OnNetworkGroups:                []GroupMembership{{GroupID: "sip:alpha@mcx.example.org", Priority: 10}},
		OffNetworkGroups:               []GroupMembership{{GroupID: "sip:beta@mcx.example.org", Priority: 0}},
		MaxAffiliationsN2:              5,
		MaxSimultaneousTransmissionsN7: 1,
		PrivateEmergencyAlertTarget:    "sip:dispatch@mcx.example.org",
	}
}

func TestUserProfileRoundTrip(t *testing.T) {
	want := validUserProfile()
	body, err := want.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	got, err := ParseUserProfileDocument(body)
	if err != nil {
		t.Fatalf("ParseUserProfileDocument: %v\n%s", err, body)
	}
	if got.XUIURI != want.XUIURI || got.MCPTTUserID != want.MCPTTUserID || got.MissionCriticalOrganization != want.MissionCriticalOrganization {
		t.Fatalf("identity round trip mismatch: %+v", got)
	}
	if len(got.Aliases) != 2 || got.Aliases[0] != "Engine-7" || got.Aliases[1] != "Alice" {
		t.Fatalf("alias round trip mismatch: %+v", got.Aliases)
	}
	if len(got.AuthorizedServices) != 1 || got.AuthorizedServices[0] != testMCPTTICSI {
		t.Fatalf("authorized-services round trip mismatch: %+v", got.AuthorizedServices)
	}
	if !got.AllowPrivateCall || !got.AllowRegroup || !got.AllowBroadcastGroupCall || !got.AllowAmbientListeningLocal || got.AllowAmbientListeningRemote {
		t.Fatalf("ruleset action round trip mismatch: %+v", got)
	}
	if !got.EmergencyGroupCallAuthorized || !got.ImminentPerilCallAuthorized || !got.EmergencyAlertAuthorized || got.GroupCallPriority != 3 {
		t.Fatalf("emergency authorisation round trip mismatch: %+v", got)
	}
	if len(got.OnNetworkGroups) != 1 || got.OnNetworkGroups[0] != want.OnNetworkGroups[0] {
		t.Fatalf("on-network group round trip mismatch: %+v", got.OnNetworkGroups)
	}
	if len(got.OffNetworkGroups) != 1 || got.OffNetworkGroups[0].GroupID != want.OffNetworkGroups[0].GroupID || got.OffNetworkGroups[0].Priority != 0 {
		t.Fatalf("off-network group round trip mismatch (priority-0 == absent should still round-trip the group): %+v", got.OffNetworkGroups)
	}
	if got.MaxAffiliationsN2 != 5 || got.MaxSimultaneousTransmissionsN7 != 1 || got.PrivateEmergencyAlertTarget != "sip:dispatch@mcx.example.org" {
		t.Fatalf("on-network parameter round trip mismatch: %+v", got)
	}
}

func TestUserProfileRefusals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*UserProfileDocument)
		want   string
	}{
		{"no XUI-URI", func(d *UserProfileDocument) { d.XUIURI = "" }, "needs the XUI-URI attribute"},
		{"no MCPTTUserID", func(d *UserProfileDocument) { d.MCPTTUserID = "" }, "needs the MCPTTUserID"},
		{"no organization", func(d *UserProfileDocument) { d.MissionCriticalOrganization = "" }, "needs the MissionCriticalOrganization"},
		{"no aliases", func(d *UserProfileDocument) { d.Aliases = nil }, "needs at least one alias binding"},
		{"empty alias", func(d *UserProfileDocument) { d.Aliases = []string{""} }, "alias-entry cannot be empty"},
		{"duplicate alias", func(d *UserProfileDocument) { d.Aliases = []string{"x", "x"} }, "bound more than once"},
		{"on-network group without ID", func(d *UserProfileDocument) { d.OnNetworkGroups[0].GroupID = "" }, "needs a group ID"},
		{"duplicate on-network group", func(d *UserProfileDocument) {
			d.OnNetworkGroups = append(d.OnNetworkGroups, d.OnNetworkGroups[0])
		}, "more than once"},
		{"on-network priority out of range", func(d *UserProfileDocument) { d.OnNetworkGroups[0].Priority = 256 }, "must be in [0,255]"},
		{"off-network priority out of range", func(d *UserProfileDocument) { d.OffNetworkGroups[0].Priority = 999 }, "must be in [0,255]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := validUserProfile()
			c.mutate(d)
			_, err := d.Marshal()
			assertConstraintFailure(t, err, c.want)
		})
	}
}

func TestUserProfilePart(t *testing.T) {
	d := validUserProfile()
	b, err := d.Part("aliases")
	if err != nil {
		t.Fatalf("Part(aliases): %v", err)
	}
	if string(b) == "" {
		t.Fatal("aliases part is empty")
	}
	if _, err := d.Part("bogus"); err == nil {
		t.Fatal("expected NotFound for an unknown part name")
	}
}
