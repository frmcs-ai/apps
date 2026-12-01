// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"errors"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

const (
	// The migrating user: a county responder deployed into the city
	// system for a mutual-aid assignment.
	userAtCounty = mcxid.MCServiceID("sip:engine.12@county.example")
	userAtCity   = mcxid.MCServiceID("sip:visitor.331@city.example")
	userAtState  = mcxid.MCServiceID("sip:visitor.90@state.example")
	profile      = "deployed-mutual-aid"
)

// migrationPair builds the two registries and provisions both sides:
// the county as the user's primary, the city as the partner willing to
// serve it.
func migrationPair(t *testing.T) (primary, partner *Registry, pc, sc *clock) {
	t.Helper()
	primary, pc = newRegistry(t, countySystem, countyKMS)
	declareAndEstablish(t, primary, cityPartner(MigrationBilateral), cityKMS)
	mustNoErr(t, primary.PermitMigration(userAtCounty, profile, []mcxid.MCSystemID{citySystem}))

	partner, sc = newRegistry(t, citySystem, cityKMS)
	declareAndEstablish(t, partner, countyPartner(MigrationBilateral), countyKMS)
	mustNoErr(t, partner.ExpectMigrant(userAtCity, userAtCounty, countySystem))
	return primary, partner, pc, sc
}

func migrationRequest() MigrationRequest {
	return MigrationRequest{
		PartnerID:    userAtCity,
		PrimaryID:    userAtCounty,
		ProfileIndex: profile,
		Partner:      citySystem,
		Primary:      countySystem,
	}
}

// TestMigrationGrantedAndPrimaryRetainsAuthority walks the whole of
// TS 23.280 clause 10.6.3.3.1 across the two registries and then checks
// each thing the specification leaves with the primary MC system.
func TestMigrationGrantedAndPrimaryRetainsAuthority(t *testing.T) {
	primary, partner, _, _ := migrationPair(t)
	req := migrationRequest()

	// Step 2: the partner's initial authorization check.
	if err := partner.CheckMigrant(req); err != nil {
		t.Fatalf("CheckMigrant: %v", err)
	}
	// Steps 6 to 8: the primary decides, marks the user migrated and
	// answers.
	auth, err := primary.AuthoriseMigration(req)
	if err != nil {
		t.Fatalf("AuthoriseMigration: %v", err)
	}
	if !auth.Response.Granted {
		t.Fatal("the primary granted nothing")
	}
	if auth.Deauthorise != nil {
		t.Fatalf("a first migration produced a de-authorization for %+v", auth.Deauthorise)
	}
	if auth.Migration.State != MigrationAuthorised {
		t.Fatalf("state after authorisation is %q, want %q", auth.Migration.State, MigrationAuthorised)
	}
	// Step 11: the partner stores the mapping.
	m, err := partner.StoreMigration(req, auth.Response)
	if err != nil {
		t.Fatalf("StoreMigration: %v", err)
	}
	if m.PrimaryID != userAtCounty || m.PartnerID != userAtCity {
		t.Fatalf("stored mapping is %q <-> %q", m.PrimaryID, m.PartnerID)
	}

	// NOTE 3: nothing is redirected until service authorization
	// completes. Both sides refuse, and they refuse by the same name.
	_, _, err = primary.MigratedTo(userAtCounty)
	requireReason(t, err, ReasonMigrationNotServiceAuthorised)
	_, _, err = partner.HomeOf(userAtCity)
	requireReason(t, err, ReasonMigrationNotServiceAuthorised)

	// Steps 13 and 14.
	n, err := partner.CompleteServiceAuthorization(userAtCity)
	if err != nil {
		t.Fatalf("CompleteServiceAuthorization: %v", err)
	}
	if !n.Authorized || n.PartnerID != userAtCity {
		t.Fatalf("notification is %+v", n)
	}
	if err := primary.RecordServiceAuthorization(n); err != nil {
		t.Fatalf("RecordServiceAuthorization: %v", err)
	}

	// Now redirection applies, in both directions.
	toID, toSys, err := primary.MigratedTo(userAtCounty)
	if err != nil {
		t.Fatalf("MigratedTo: %v", err)
	}
	if toID != userAtCity || toSys != citySystem {
		t.Fatalf("MigratedTo = %q at %q", toID, toSys)
	}
	homeID, homeSys, err := partner.HomeOf(userAtCity)
	if err != nil {
		t.Fatalf("HomeOf: %v", err)
	}
	if homeID != userAtCounty || homeSys != countySystem {
		t.Fatalf("HomeOf = %q at %q", homeID, homeSys)
	}

	// What the primary keeps, checked one clause at a time.

	// TS 23.280 clause 10.1.4.4: the profile still comes from the
	// primary, on both sides of the boundary.
	if got, err := primary.ProfileAuthority(userAtCounty); err != nil || got != countySystem {
		t.Fatalf("primary.ProfileAuthority = %q, %v; want %q", got, err, countySystem)
	}
	if got, err := partner.ProfileAuthority(userAtCity); err != nil || got != countySystem {
		t.Fatalf("partner.ProfileAuthority = %q, %v; want the primary %q", got, err, countySystem)
	}

	// TS 23.280 clause 10.6.3.2.3: the primary can end the migration,
	// and the partner cannot end it for itself.
	_, err = partner.DeauthoriseMigration(userAtCity)
	requireReason(t, err, ReasonNotPrimarySystem)

	deauth, err := primary.DeauthoriseMigration(userAtCounty)
	if err != nil {
		t.Fatalf("DeauthoriseMigration: %v", err)
	}
	if deauth.PartnerID != userAtCity || deauth.Partner != citySystem {
		t.Fatalf("de-authorization notification is %+v", deauth)
	}
	if _, err := primary.MigrationOf(userAtCounty); !errors.Is(err, ReasonMigrationUnknown) {
		t.Fatalf("the migration survived de-authorisation at the primary: %v", err)
	}

	// The partner acts on the notification only from the recorded
	// primary; another system's copy of it is refused.
	requireReason(t, partner.EndMigration(deauth, stateSystem), ReasonNotPrimarySystem)
	if err := partner.EndMigration(deauth, countySystem); err != nil {
		t.Fatalf("EndMigration: %v", err)
	}
	if _, err := partner.MigrantOf(userAtCity); !errors.Is(err, ReasonMigrationUnknown) {
		t.Fatalf("the migrant survived the de-authorization: %v", err)
	}
}

// TestMigrationToAnotherPartner is TS 23.280 clause 10.6.3.3.2.2: the
// primary is the system that tells the partner being left.
func TestMigrationToAnotherPartner(t *testing.T) {
	primary, _, _, _ := migrationPair(t)
	declareAndEstablish(t, primary, PartnerSystem{
		ID: stateSystem, SecurityDomain: stateKMS, Gateway: "mcgw.state.example:5061",
		Migration: MigrationBilateral,
	}, stateKMS)
	mustNoErr(t, primary.PermitMigration(userAtCounty, profile, []mcxid.MCSystemID{citySystem, stateSystem}))

	if _, err := primary.AuthoriseMigration(migrationRequest()); err != nil {
		t.Fatalf("first AuthoriseMigration: %v", err)
	}
	auth, err := primary.AuthoriseMigration(MigrationRequest{
		PartnerID: userAtState, PrimaryID: userAtCounty, ProfileIndex: profile,
		Partner: stateSystem, Primary: countySystem,
	})
	if err != nil {
		t.Fatalf("second AuthoriseMigration: %v", err)
	}
	if auth.Deauthorise == nil {
		t.Fatal("moving to another partner produced no de-authorization for the one being left")
	}
	if auth.Deauthorise.Partner != citySystem || auth.Deauthorise.PartnerID != userAtCity {
		t.Fatalf("de-authorization is for %+v, want the city system", auth.Deauthorise)
	}
	m, err := primary.MigrationOf(userAtCounty)
	if err != nil {
		t.Fatalf("MigrationOf: %v", err)
	}
	if m.Partner != stateSystem {
		t.Fatalf("the recorded partner is %q, want %q", m.Partner, stateSystem)
	}
}

func TestAuthoriseMigrationRefusals(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*MigrationRequest)
		prepare func(t *testing.T, primary *Registry)
		want    Reason
	}{
		{
			name:   "partner-issued MC service ID is not a URI",
			mutate: func(r *MigrationRequest) { r.PartnerID = "visitor331" },
			want:   ReasonInvalidIdentity,
		},
		{
			name:   "no MC service user profile index",
			mutate: func(r *MigrationRequest) { r.ProfileIndex = "" },
			want:   ReasonNotConfigured,
		},
		{
			name:   "primary and partner are the same system",
			mutate: func(r *MigrationRequest) { r.Partner = countySystem },
			want:   ReasonNotAddressedToThisSystem,
		},
		{
			name:   "this system is not the named primary",
			mutate: func(r *MigrationRequest) { r.Primary = stateSystem },
			want:   ReasonNotPrimarySystem,
		},
		{
			name:   "the named partner is not declared",
			mutate: func(r *MigrationRequest) { r.Partner = stateSystem; r.Primary = countySystem },
			want:   ReasonPartnerUnknown,
		},
		{
			name: "the migration agreement does not permit outbound",
			prepare: func(t *testing.T, primary *Registry) {
				if _, err := primary.Withdraw(citySystem); err != nil {
					t.Fatalf("Withdraw: %v", err)
				}
				declareAndEstablish(t, primary, cityPartner(MigrationInbound), cityKMS)
				mustNoErr(t, primary.PermitMigration(userAtCounty, profile, []mcxid.MCSystemID{citySystem}))
			},
			want: ReasonMigrationNotPermitted,
		},
		{
			name:   "the user has no permitted-partner list at all",
			mutate: func(r *MigrationRequest) { r.PrimaryID = "sip:ladder.3@county.example" },
			want:   ReasonMigrationNotProvisioned,
		},
		{
			name:   "the profile index is not one this system provisioned",
			mutate: func(r *MigrationRequest) { r.ProfileIndex = "day-to-day" },
			want:   ReasonMigrationProfileIndexUnknown,
		},
		{
			name: "the profile does not list that partner",
			prepare: func(t *testing.T, primary *Registry) {
				declareAndEstablish(t, primary, PartnerSystem{
					ID: stateSystem, SecurityDomain: stateKMS, Gateway: "mcgw.state.example:5061",
					Migration: MigrationBilateral,
				}, stateKMS)
			},
			mutate: func(r *MigrationRequest) { r.Partner = stateSystem; r.PartnerID = userAtState },
			want:   ReasonMigrationNotPermitted,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			primary, _, _, _ := migrationPair(t)
			if tc.prepare != nil {
				tc.prepare(t, primary)
			}
			req := migrationRequest()
			if tc.mutate != nil {
				tc.mutate(&req)
			}
			_, err := primary.AuthoriseMigration(req)
			requireReason(t, err, tc.want)
		})
	}
}

func TestPartnerSideMigrationRefusals(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*MigrationRequest)
		prepare func(t *testing.T, partner *Registry)
		// response, when non-nil, replaces the granted response passed to
		// StoreMigration.
		response *MigrationResponse
		want     Reason
		// storeOnly says the case is about StoreMigration rather than
		// CheckMigrant.
		storeOnly bool
	}{
		{
			name:   "the request names another partner system",
			mutate: func(r *MigrationRequest) { r.Partner = stateSystem },
			want:   ReasonNotAddressedToThisSystem,
		},
		{
			name:   "the named primary is not a declared partner",
			mutate: func(r *MigrationRequest) { r.Primary = stateSystem },
			want:   ReasonPartnerUnknown,
		},
		{
			name: "the migration agreement does not permit inbound",
			prepare: func(t *testing.T, partner *Registry) {
				if _, err := partner.Withdraw(countySystem); err != nil {
					t.Fatalf("Withdraw: %v", err)
				}
				declareAndEstablish(t, partner, countyPartner(MigrationOutbound), countyKMS)
				mustNoErr(t, partner.ExpectMigrant(userAtCity, userAtCounty, countySystem))
			},
			want: ReasonMigrationNotPermitted,
		},
		{
			name:   "the migrant is not expected here",
			mutate: func(r *MigrationRequest) { r.PartnerID = "sip:visitor.999@city.example" },
			want:   ReasonMigrantNotExpected,
		},
		{
			name:   "the migrant is expected under a different primary identity",
			mutate: func(r *MigrationRequest) { r.PrimaryID = "sip:ladder.3@county.example" },
			want:   ReasonIdentityMismatch,
		},
		{
			name:      "the response carries different identities from the request",
			response:  &MigrationResponse{PartnerID: userAtCity, PrimaryID: "sip:ladder.3@county.example", Granted: true},
			want:      ReasonIdentityMismatch,
			storeOnly: true,
		},
		{
			name:      "the primary refused",
			response:  &MigrationResponse{PartnerID: userAtCity, PrimaryID: userAtCounty, Granted: false},
			want:      ReasonMigrationRefusedByPrimary,
			storeOnly: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, partner, _, _ := migrationPair(t)
			if tc.prepare != nil {
				tc.prepare(t, partner)
			}
			req := migrationRequest()
			if tc.mutate != nil {
				tc.mutate(&req)
			}
			if !tc.storeOnly {
				requireReason(t, partner.CheckMigrant(req), tc.want)
			}
			resp := MigrationResponse{PartnerID: req.PartnerID, PrimaryID: req.PrimaryID, Granted: true}
			if tc.response != nil {
				resp = *tc.response
			}
			_, err := partner.StoreMigration(req, resp)
			requireReason(t, err, tc.want)
		})
	}
}

func TestPermitMigrationRefusals(t *testing.T) {
	r, _ := newRegistry(t, countySystem, countyKMS)
	declareAndEstablish(t, r, cityPartner(MigrationBilateral), cityKMS)

	cases := []struct {
		name     string
		user     mcxid.MCServiceID
		index    string
		partners []mcxid.MCSystemID
		want     Reason
	}{
		{"user identity is not a URI", "engine12", profile, []mcxid.MCSystemID{citySystem}, ReasonInvalidIdentity},
		{"no profile index", userAtCounty, "", []mcxid.MCSystemID{citySystem}, ReasonNotConfigured},
		{"empty permitted-partner list", userAtCounty, profile, nil, ReasonNotConfigured},
		{"a partner that is not declared", userAtCounty, profile, []mcxid.MCSystemID{stateSystem}, ReasonPartnerUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireReason(t, r.PermitMigration(tc.user, tc.index, tc.partners), tc.want)
		})
	}
}

func TestMigrationLookupsRefuseWhenNothingIsRecorded(t *testing.T) {
	primary, partner, _, _ := migrationPair(t)

	_, err := primary.MigrationOf(userAtCounty)
	requireReason(t, err, ReasonMigrationUnknown)
	_, _, err = primary.MigratedTo(userAtCounty)
	requireReason(t, err, ReasonMigrationUnknown)
	_, err = primary.DeauthoriseMigration(userAtCounty)
	requireReason(t, err, ReasonMigrationUnknown)
	requireReason(t, primary.RecordServiceAuthorization(ServiceAuthorizationNotification{
		PartnerID: userAtCity, Authorized: true,
	}), ReasonMigrationUnknown)

	_, err = partner.MigrantOf(userAtCity)
	requireReason(t, err, ReasonMigrationUnknown)
	_, err = partner.CompleteServiceAuthorization(userAtCity)
	requireReason(t, err, ReasonMigrationUnknown)
	requireReason(t, partner.EndMigration(DeauthorizationNotification{
		PartnerID: userAtCity, PrimaryID: userAtCounty, Partner: citySystem,
	}, countySystem), ReasonMigrationUnknown)

	// A system that is neither the user's primary nor its partner is not
	// a profile authority for it, and says so rather than answering.
	_, err = partner.ProfileAuthority("sip:stranger@state.example")
	requireReason(t, err, ReasonMigrationUnknown)
}

// TestServiceAuthorizationRefusedEndsTheMigration covers the negative
// form of the step-14 notification: the migrated user did not complete
// MC service authorization at the partner, so the primary does not keep
// a mapping it must never use.
func TestServiceAuthorizationRefusedEndsTheMigration(t *testing.T) {
	primary, _, _, _ := migrationPair(t)
	auth, err := primary.AuthoriseMigration(migrationRequest())
	if err != nil {
		t.Fatalf("AuthoriseMigration: %v", err)
	}
	if err := primary.RecordServiceAuthorization(ServiceAuthorizationNotification{
		PartnerID: auth.Migration.PartnerID, Authorized: false,
	}); err != nil {
		t.Fatalf("RecordServiceAuthorization: %v", err)
	}
	if _, err := primary.MigrationOf(userAtCounty); !errors.Is(err, ReasonMigrationUnknown) {
		t.Fatalf("the migration survived a failed service authorization: %v", err)
	}
}

// TestMigrationTimestampsComeFromTheInjectedClock guards against a
// stray time.Now creeping in.
func TestMigrationTimestampsComeFromTheInjectedClock(t *testing.T) {
	primary, _, pc, _ := migrationPair(t)
	pc.advance(90 * time.Minute)
	auth, err := primary.AuthoriseMigration(migrationRequest())
	if err != nil {
		t.Fatalf("AuthoriseMigration: %v", err)
	}
	if want := epoch.Add(90 * time.Minute); !auth.Migration.Since.Equal(want) {
		t.Fatalf("Since = %v, want %v", auth.Migration.Since, want)
	}
}
