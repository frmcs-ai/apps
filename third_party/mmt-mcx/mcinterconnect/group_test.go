// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"errors"
	"strings"
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

const (
	// The group is defined in the county system. The affiliating user is
	// served by the city system: the TS 23.280 clause 10.8.3.2 case.
	countyTG   = mcxid.MCServiceGroupID("sip:tg.county.mutual-aid@county.example")
	cityMedic  = mcxid.MCServiceID("sip:medic.7@city.example")
	cityMedic2 = mcxid.MCServiceID("sip:medic.8@city.example")
	countyUnit = mcxid.MCServiceID("sip:engine.12@county.example")
)

// homeRegistry is the county system with the city established as a
// partner and one media-protected group defined, shared and keyed.
func homeRegistry(t *testing.T) (*Registry, *clock) {
	t.Helper()
	r, c := newRegistry(t, countySystem, countyKMS)
	declareAndEstablish(t, r, cityPartner(MigrationBilateral), cityKMS)
	mustNoErr(t, r.DefineGroup(Group{
		ID:      countyTG,
		Home:    countySystem,
		Media:   MediaProtected,
		Members: []mcxid.MCServiceID{countyUnit, cityMedic},
	}))
	if _, err := r.ShareGroup(ShareSpec{Group: countyTG, Partner: citySystem, ExposeMembers: false}); err != nil {
		t.Fatalf("ShareGroup: %v", err)
	}
	mustNoErr(t, r.RecordGMKTransfer(countyTG, citySystem))
	return r, c
}

// TestPartnerUserAffiliatesAndHomeStaysAuthoritative is the whole point
// of the group half: a user of the partner system takes part in a group
// defined here, and every decision about that group stays here.
func TestPartnerUserAffiliatesAndHomeStaysAuthoritative(t *testing.T) {
	r, _ := homeRegistry(t)

	aff, err := r.Affiliate(AffiliationRequest{User: cityMedic, ServingSystem: citySystem, Group: countyTG})
	if err != nil {
		t.Fatalf("Affiliate: %v", err)
	}
	if aff.ServingSystem != citySystem {
		t.Fatalf("serving system recorded as %q, want %q", aff.ServingSystem, citySystem)
	}
	if aff.Since != epoch {
		t.Fatalf("affiliation timestamp %v, want the injected clock %v", aff.Since, epoch)
	}

	// The controlling function and the keying authority stay with the
	// home system (TS 23.280 clauses 5.2.10.5 and 10.2.7.1).
	home, err := r.GroupHome(countyTG)
	if err != nil || home != countySystem {
		t.Fatalf("GroupHome = %q, %v; want %q", home, err, countySystem)
	}

	// The partner system holds a copy of the group, not the record. Its
	// own registry cannot change the membership, and says whose it is.
	city, _ := newRegistry(t, citySystem, cityKMS)
	declareAndEstablish(t, city, countyPartner(MigrationBilateral), countyKMS)
	mustNoErr(t, city.DefineGroup(Group{ID: countyTG, Home: countySystem, Media: MediaProtected}))
	_, err = city.SetMembers(countyTG, []mcxid.MCServiceID{cityMedic, cityMedic2})
	requireReason(t, err, ReasonNotGroupHome)
	if !strings.Contains(err.Error(), string(countySystem)) {
		t.Errorf("refusal does not name the actual home: %v", err)
	}
	requireReason(t, city.RecordGMKTransfer(countyTG, countySystem), ReasonNotGroupHome)
	requireReason(t, city.SetGroupDisabled(countyTG, true), ReasonNotGroupHome)

	// And when the home does change the membership, the affiliation the
	// partner's user held goes with it, without the partner being asked.
	dropped, err := r.SetMembers(countyTG, []mcxid.MCServiceID{countyUnit})
	if err != nil {
		t.Fatalf("SetMembers: %v", err)
	}
	if len(dropped) != 1 || dropped[0].User != cityMedic {
		t.Fatalf("want the partner user dropped, got %+v", dropped)
	}
	affs, err := r.Affiliations(countyTG)
	if err != nil {
		t.Fatalf("Affiliations: %v", err)
	}
	if len(affs) != 0 {
		t.Fatalf("affiliation survived removal from the home membership: %+v", affs)
	}
	// Re-affiliating is refused for the same reason it was dropped.
	_, err = r.Affiliate(AffiliationRequest{User: cityMedic, ServingSystem: citySystem, Group: countyTG})
	requireReason(t, err, ReasonNotAMember)
}

func TestAffiliationRefusals(t *testing.T) {
	unknownGroup := mcxid.MCServiceGroupID("sip:tg.nowhere@county.example")
	cases := []struct {
		name    string
		prepare func(t *testing.T, r *Registry)
		req     AffiliationRequest
		want    Reason
	}{
		{
			name: "group not defined here",
			req:  AffiliationRequest{User: cityMedic, ServingSystem: citySystem, Group: unknownGroup},
			want: ReasonGroupUnknown,
		},
		{
			name: "affiliating user identity is not a URI",
			req:  AffiliationRequest{User: "medic7", ServingSystem: citySystem, Group: countyTG},
			want: ReasonInvalidIdentity,
		},
		{
			name: "serving system neither this one nor a partner",
			req:  AffiliationRequest{User: cityMedic, ServingSystem: stateSystem, Group: countyTG},
			want: ReasonServingSystemUnknown,
		},
		{
			name: "group never shared with the partner",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.DefineGroup(Group{
					ID: "sip:tg.county.internal@county.example", Home: countySystem,
					Media: MediaUnprotected, Members: []mcxid.MCServiceID{cityMedic},
				}))
			},
			req:  AffiliationRequest{User: cityMedic, ServingSystem: citySystem, Group: "sip:tg.county.internal@county.example"},
			want: ReasonGroupNotShared,
		},
		{
			name: "shared but the GMK never crossed",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.DefineGroup(Group{
					ID: "sip:tg.county.keyed@county.example", Home: countySystem,
					Media: MediaProtected, Members: []mcxid.MCServiceID{cityMedic},
				}))
				if _, err := r.ShareGroup(ShareSpec{Group: "sip:tg.county.keyed@county.example", Partner: citySystem}); err != nil {
					t.Fatalf("ShareGroup: %v", err)
				}
			},
			req:  AffiliationRequest{User: cityMedic, ServingSystem: citySystem, Group: "sip:tg.county.keyed@county.example"},
			want: ReasonGMKNotTransferred,
		},
		{
			name: "group disabled by group policy",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.SetGroupDisabled(countyTG, true))
			},
			req:  AffiliationRequest{User: cityMedic, ServingSystem: citySystem, Group: countyTG},
			want: ReasonGroupDisabled,
		},
		{
			name: "user not in the membership the home holds",
			req:  AffiliationRequest{User: cityMedic2, ServingSystem: citySystem, Group: countyTG},
			want: ReasonNotAMember,
		},
		{
			name: "N2 simultaneous-affiliation limit reached",
			prepare: func(t *testing.T, r *Registry) {
				for _, id := range []mcxid.MCServiceGroupID{
					"sip:tg.county.a@county.example",
					"sip:tg.county.b@county.example",
					"sip:tg.county.c@county.example",
					"sip:tg.county.d@county.example",
				} {
					mustNoErr(t, r.DefineGroup(Group{
						ID: id, Home: countySystem, Media: MediaUnprotected,
						Members: []mcxid.MCServiceID{cityMedic},
					}))
					if _, err := r.ShareGroup(ShareSpec{Group: id, Partner: citySystem}); err != nil {
						t.Fatalf("ShareGroup(%s): %v", id, err)
					}
					if _, err := r.Affiliate(AffiliationRequest{
						User: cityMedic, ServingSystem: citySystem, Group: id,
					}); err != nil {
						t.Fatalf("Affiliate(%s): %v", id, err)
					}
				}
			},
			req:  AffiliationRequest{User: cityMedic, ServingSystem: citySystem, Group: countyTG},
			want: ReasonAffiliationLimit,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := homeRegistry(t)
			if tc.prepare != nil {
				tc.prepare(t, r)
			}
			_, err := r.Affiliate(tc.req)
			requireReason(t, err, tc.want)
		})
	}
}

func TestDefineGroupRefusals(t *testing.T) {
	cases := []struct {
		name  string
		group Group
		want  Reason
	}{
		{
			name:  "group identity is not a URI",
			group: Group{ID: "mutual-aid", Home: countySystem, Media: MediaUnprotected},
			want:  ReasonInvalidIdentity,
		},
		{
			name:  "home MC system identity is not a URI",
			group: Group{ID: "sip:tg.x@county.example", Home: "county", Media: MediaUnprotected},
			want:  ReasonInvalidIdentity,
		},
		{
			name:  "media protection not stated",
			group: Group{ID: "sip:tg.x@county.example", Home: countySystem},
			want:  ReasonNotConfigured,
		},
		{
			name:  "homed in a system that is not a declared partner",
			group: Group{ID: "sip:tg.x@state.example", Home: stateSystem, Media: MediaUnprotected},
			want:  ReasonPartnerUnknown,
		},
		{
			name: "member identity is not a URI",
			group: Group{ID: "sip:tg.x@county.example", Home: countySystem, Media: MediaUnprotected,
				Members: []mcxid.MCServiceID{"engine12"}},
			want: ReasonInvalidIdentity,
		},
		{
			name:  "already defined",
			group: Group{ID: countyTG, Home: countySystem, Media: MediaProtected},
			want:  ReasonGroupAlreadyDefined,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := homeRegistry(t)
			requireReason(t, r.DefineGroup(tc.group), tc.want)
		})
	}
}

func TestShareAndGMKRefusals(t *testing.T) {
	r, _ := homeRegistry(t)

	// A group homed elsewhere cannot be shared onward by us.
	mustNoErr(t, r.DefineGroup(Group{ID: "sip:tg.city.own@city.example", Home: citySystem, Media: MediaUnprotected}))
	_, err := r.ShareGroup(ShareSpec{Group: "sip:tg.city.own@city.example", Partner: citySystem})
	requireReason(t, err, ReasonNotGroupHome)

	// Sharing with a system that is not an established partner.
	_, err = r.ShareGroup(ShareSpec{Group: countyTG, Partner: stateSystem})
	requireReason(t, err, ReasonPartnerUnknown)

	// A GMK transfer for a share that does not exist.
	mustNoErr(t, r.DefineGroup(Group{ID: "sip:tg.county.solo@county.example", Home: countySystem, Media: MediaProtected}))
	requireReason(t, r.RecordGMKTransfer("sip:tg.county.solo@county.example", citySystem), ReasonGroupNotShared)

	// A GMK transfer for a group that has no GMK.
	mustNoErr(t, r.DefineGroup(Group{ID: "sip:tg.county.clear@county.example", Home: countySystem, Media: MediaUnprotected}))
	if _, err := r.ShareGroup(ShareSpec{Group: "sip:tg.county.clear@county.example", Partner: citySystem}); err != nil {
		t.Fatalf("ShareGroup: %v", err)
	}
	requireReason(t, r.RecordGMKTransfer("sip:tg.county.clear@county.example", citySystem), ReasonNotConfigured)

	// The share the home actually made withheld the member list, and the
	// share record says so rather than implying the partner has it.
	s, err := r.GroupShare(countyTG, citySystem)
	if err != nil {
		t.Fatalf("GroupShare: %v", err)
	}
	if s.MembersExposed {
		t.Fatal("share reports the member list exposed; it was shared with ExposeMembers false")
	}
	if !s.GMKTransferred {
		t.Fatal("share reports no GMK transfer after RecordGMKTransfer")
	}
}

func TestDeaffiliate(t *testing.T) {
	r, _ := homeRegistry(t)
	if _, err := r.Affiliate(AffiliationRequest{User: cityMedic, ServingSystem: citySystem, Group: countyTG}); err != nil {
		t.Fatalf("Affiliate: %v", err)
	}
	mustNoErr(t, r.Deaffiliate(cityMedic, countyTG))
	requireReason(t, r.Deaffiliate(cityMedic, countyTG), ReasonNotAffiliated)
}

// TestReasonsAreDistinguishable guards the thing the tests above rely
// on: every refusal is told apart by its Reason, so two Reasons sharing
// a value would silently merge two different faults.
func TestReasonsAreDistinguishable(t *testing.T) {
	all := []Reason{
		ReasonNotConfigured, ReasonInvalidIdentity,
		ReasonPartnerUnknown, ReasonPartnerAlreadyDeclared, ReasonPartnerIncomplete,
		ReasonSecurityDomainNotDistinct, ReasonNoIPConnectivity,
		ReasonKMSCertificateAbsent, ReasonKMSCertificateMismatch, ReasonKMSCertificateRole,
		ReasonKMSCertificateRevoked, ReasonKMSCertificateExpired, ReasonPartnerNotEstablished,
		ReasonGroupUnknown, ReasonGroupAlreadyDefined, ReasonNotGroupHome, ReasonGroupNotShared,
		ReasonGroupDisabled, ReasonGMKNotTransferred, ReasonNotAMember, ReasonAffiliationLimit,
		ReasonServingSystemUnknown, ReasonNotAffiliated,
		ReasonPatchUnknown, ReasonPatchAlreadyExists, ReasonPatchTooFewGroups, ReasonPatchDuplicateGroup,
		ReasonPatchGroupAlreadyPatched, ReasonPatchGroupIsTemporary, ReasonPatchOwnerMissing,
		ReasonPatchLifetimeMissing, ReasonPatchControllerNotEligible, ReasonPatchCrossSystemNotAllowed,
		ReasonPatchExpired, ReasonNotPatchOwner, ReasonGroupNotInPatch, ReasonTransmissionIDMissing,
		ReasonMigrationNotProvisioned, ReasonMigrationNotPermitted, ReasonMigrationProfileIndexUnknown,
		ReasonMigrantNotExpected, ReasonMigrationRefusedByPrimary, ReasonMigrationUnknown,
		ReasonMigrationNotServiceAuthorised, ReasonNotPrimarySystem, ReasonNotAddressedToThisSystem,
		ReasonIdentityMismatch,
	}
	seen := map[Reason]bool{}
	for _, r := range all {
		if r == "" {
			t.Fatal("a Reason has an empty value")
		}
		if seen[r] {
			t.Fatalf("Reason %q is used by two constants", r)
		}
		seen[r] = true
		// A Reason must satisfy errors.Is against a Fault carrying it,
		// which is how every test above tells refusals apart.
		if !errors.Is(&Fault{Reason: r, Detail: "x", Basis: "y"}, r) {
			t.Fatalf("errors.Is fails for Reason %q", r)
		}
	}
}
