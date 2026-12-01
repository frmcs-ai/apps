// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"testing"
	"time"
)

func putGroup(t *testing.T, s *Store, g *GroupConfigDocument) {
	t.Helper()
	body, err := g.Marshal()
	if err != nil {
		t.Fatalf("Marshal group %s: %v", g.GroupID, err)
	}
	if _, err := s.Put(GroupSelector(g.GroupID), AUIDGroup, MIMEGroup, body, "", time.Now()); err != nil {
		t.Fatalf("Put group %s: %v", g.GroupID, err)
	}
}

func TestValidateGroupConfigUnknownConstituent(t *testing.T) {
	s := NewStore()
	temp := validGroupConfig("sip:temp@mcx.example.org")
	temp.ConstituentGroupIDs = []string{"sip:alpha@mcx.example.org"} // not registered

	err := ValidateGroupConfig(s, temp)
	if err == nil {
		t.Fatal("expected a refusal for an unregistered constituent group")
	}
	assertConstraintFailure(t, err, "not a registered group configuration document")
}

func TestValidateGroupConfigKnownConstituent(t *testing.T) {
	s := NewStore()
	putGroup(t, s, validGroupConfig("sip:alpha@mcx.example.org"))

	temp := validGroupConfig("sip:temp@mcx.example.org")
	temp.ConstituentGroupIDs = []string{"sip:alpha@mcx.example.org"}
	if err := ValidateGroupConfig(s, temp); err != nil {
		t.Fatalf("expected success once the constituent group is registered, got %v", err)
	}
}

func TestValidateUserProfileGroupsUnknownGroup(t *testing.T) {
	s := NewStore()
	p := validUserProfile()
	err := ValidateUserProfileGroups(s, p)
	if err == nil {
		t.Fatal("expected a refusal for a group that is not registered")
	}
	assertConstraintFailure(t, err, "not a registered group configuration document")
}

func TestValidateUserProfileGroupsUnsupportedService(t *testing.T) {
	s := NewStore()
	// The group exists but only supports MCData, while the profile is
	// only authorised for MCPTT.
	g := validGroupConfig("sip:alpha@mcx.example.org")
	g.SupportedServices = []string{"urn:urn-7:3gpp-service.ims.icsi.mcdata.sds"}
	putGroup(t, s, g)
	g2 := validGroupConfig("sip:beta@mcx.example.org")
	g2.SupportedServices = []string{"urn:urn-7:3gpp-service.ims.icsi.mcdata.sds"}
	putGroup(t, s, g2)

	p := validUserProfile() // AuthorizedServices = [testMCPTTICSI]
	err := ValidateUserProfileGroups(s, p)
	if err == nil {
		t.Fatal("expected a refusal: profile authorises MCPTT but the group supports only MCData")
	}
	assertConstraintFailure(t, err, "supports only")
}

func TestValidateUserProfileGroupsMatchingService(t *testing.T) {
	s := NewStore()
	g := validGroupConfig("sip:alpha@mcx.example.org") // supports testMCPTTICSI
	putGroup(t, s, g)
	g2 := validGroupConfig("sip:beta@mcx.example.org")
	putGroup(t, s, g2)

	p := validUserProfile()
	if err := ValidateUserProfileGroups(s, p); err != nil {
		t.Fatalf("expected success once every referenced group supports an authorised service, got %v", err)
	}
}

func TestValidateUserProfileGroupsNoAuthorizedServices(t *testing.T) {
	s := NewStore()
	g := validGroupConfig("sip:alpha@mcx.example.org")
	putGroup(t, s, g)
	g2 := validGroupConfig("sip:beta@mcx.example.org")
	putGroup(t, s, g2)

	p := validUserProfile()
	p.AuthorizedServices = nil
	err := ValidateUserProfileGroups(s, p)
	if err == nil {
		t.Fatal("expected a refusal: profile joins groups but authorises no service at all")
	}
	assertConstraintFailure(t, err, "authorises no MC service at all")
}
