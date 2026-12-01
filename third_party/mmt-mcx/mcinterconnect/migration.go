// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"sort"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// MigrationState is how far a migration has got. TS 23.280 clause
// 10.6.3.3.1 makes the distinction load-bearing: the primary and the
// partner both store the identity mapping at steps 7 and 11, but NOTE 3
// says that mapping is used for communication redirection only after MC
// service authorization completes at the partner (steps 13 and 14).
type MigrationState string

const (
	// MigrationAuthorised: the primary has authorised the migration and
	// both systems hold the identity mapping, but the user has not yet
	// completed MC service authorization in the partner system. No
	// communication is redirected in this state.
	MigrationAuthorised MigrationState = "authorised"
	// MigrationServiceAuthorised: step 14 has happened and redirection
	// applies.
	MigrationServiceAuthorised MigrationState = "service-authorised"
)

// Migration is one user receiving MC service from a partner MC system
// (TS 23.280 clause 5.2.9.1). The same struct is held by both systems,
// with the fields meaning the same thing on each side.
type Migration struct {
	// PrimaryID is the user's MC service ID in its primary MC system.
	PrimaryID mcxid.MCServiceID
	// PartnerID is the MC service ID the partner MC system's identity
	// management server issued the user during authentication there
	// (TS 23.280 table 10.6.3.2.1-1 NOTE 1). The two are different
	// identities for the same person, which is why the mapping has to be
	// stored on both sides.
	PartnerID mcxid.MCServiceID
	Primary   mcxid.MCSystemID
	Partner   mcxid.MCSystemID
	// ProfileIndex is the MC service user profile index the user
	// selected for migrated service (table 10.6.3.2.1-1 NOTE 2). The
	// profile itself stays with the primary: TS 23.280 clause 10.1.4.4
	// has a user receiving service from a partner MC system still
	// obtaining its profile from its primary MC system.
	ProfileIndex string
	State        MigrationState
	Since        time.Time
}

// MigrationRequest is the migration service authorization request of
// TS 23.280 table 10.6.3.2.1-1. The three information elements of that
// table are all mandatory. The two MC system identities are carried
// explicitly rather than derived from the MC service IDs: steps 3 and 4
// of clause 10.6.3.3.1 have the servers "identify the primary MC system
// of the MC service user" from the MC service ID, and the mapping from
// an MC service ID URI to an MC system identity is deployment
// configuration this package does not hold.
type MigrationRequest struct {
	PartnerID    mcxid.MCServiceID
	PrimaryID    mcxid.MCServiceID
	ProfileIndex string
	Partner      mcxid.MCSystemID
	Primary      mcxid.MCSystemID
}

// MigrationResponse is the migration service authorization response of
// TS 23.280 table 10.6.3.2.2-1: the same two MC service IDs the request
// carried, and a Result.
type MigrationResponse struct {
	PartnerID mcxid.MCServiceID
	PrimaryID mcxid.MCServiceID
	// Granted is the Result element. There is no third value: a response
	// that did not arrive is not a response, and a caller that has none
	// must not treat it as either outcome.
	Granted bool
}

// Refused builds the failure form of the response for a request the
// primary would not authorise, so that a caller relaying the refusal
// does not have to restate the identities.
func (req MigrationRequest) Refused() MigrationResponse {
	return MigrationResponse{PartnerID: req.PartnerID, PrimaryID: req.PrimaryID, Granted: false}
}

// DeauthorizationNotification is the migration service de-authorization
// notification of TS 23.280 table 10.6.3.2.3-1, sent by the primary MC
// system to the partner system the user is migrating out of.
type DeauthorizationNotification struct {
	PartnerID mcxid.MCServiceID
	PrimaryID mcxid.MCServiceID
	// Partner is the system the notification goes to.
	Partner mcxid.MCSystemID
}

// ServiceAuthorizationNotification is the MC service authorization
// notification of TS 23.280 table 10.6.3.2.4-1, sent by the partner to
// the primary once the migrated user has completed MC service
// authorization in the partner system (step 14).
type ServiceAuthorizationNotification struct {
	PartnerID mcxid.MCServiceID
	// Authorized is the Service authorization Indication element.
	Authorized bool
}

// MigrationAuthorization is what the primary MC system produces at
// steps 7 and 8 of TS 23.280 clause 10.6.3.3.1.
type MigrationAuthorization struct {
	Response  MigrationResponse
	Migration Migration
	// Deauthorise is set when the user was already migrated to a
	// different partner MC system and is now migrating to this one:
	// TS 23.280 clause 10.6.3.3.2.2 has the primary notify the system
	// being left. It is nil when there was nothing to leave.
	Deauthorise *DeauthorizationNotification
}

// PermitMigration provisions, for a user this system is primary for,
// the partner MC systems that user may migrate to under one of its MC
// service user profiles. TS 23.280 clause 5.2.9.1: "Each user profile
// contains a list of partner MC systems that the user is permitted to
// migrate to".
//
// An empty list is refused. An absent list and an empty list would
// otherwise be indistinguishable at the point of decision, and the
// difference matters: one is a user who is not provisioned for
// migration, the other is a provisioning mistake.
func (r *Registry) PermitMigration(user mcxid.MCServiceID, profileIndex string, partners []mcxid.MCSystemID) error {
	if err := user.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.2", "migrating user: %v", err)
	}
	if profileIndex == "" {
		return refuse(ReasonNotConfigured, "TS 23.280 table 10.6.3.2.1-1 NOTE 2",
			"user %q: an MC service user profile index must be stated", user)
	}
	if len(partners) == 0 {
		return refuse(ReasonNotConfigured, "TS 23.280 clause 5.2.9.1",
			"user %q profile %q: the list of permitted partner MC systems is empty; "+
				"to provision no migration, do not call PermitMigration", user, profileIndex)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range partners {
		if _, err := r.establishedPartner(id); err != nil {
			return err
		}
	}
	if r.permitted[user] == nil {
		r.permitted[user] = map[string][]mcxid.MCSystemID{}
	}
	list := append([]mcxid.MCSystemID(nil), partners...)
	sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
	r.permitted[user][profileIndex] = list
	return nil
}

// AuthoriseMigration is the primary MC system's part of TS 23.280
// clause 10.6.3.3.1: the authorization check of step 6, marking the
// user as migrated and recording the partner and the identity mapping
// at step 7, and the response of step 8.
func (r *Registry) AuthoriseMigration(req MigrationRequest) (MigrationAuthorization, error) {
	if err := validateMigrationRequest(req); err != nil {
		return MigrationAuthorization{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if req.Primary != r.cfg.SystemID {
		return MigrationAuthorization{}, refuse(ReasonNotPrimarySystem, "TS 23.280 clause 10.6.3.3.1 step 5",
			"the request names %q as the primary MC system of %q; this system is %q",
			req.Primary, req.PrimaryID, r.cfg.SystemID)
	}
	p, err := r.establishedPartner(req.Partner)
	if err != nil {
		return MigrationAuthorization{}, err
	}
	if !p.Migration.permitsOutbound() {
		return MigrationAuthorization{}, refuse(ReasonMigrationNotPermitted, "TS 23.280 clause 5.2.9.1 NOTE 1",
			"the migration agreement with partner MC system %q is %q, which does not permit this system's users to migrate there",
			req.Partner, p.Migration)
	}
	profiles, ok := r.permitted[req.PrimaryID]
	if !ok {
		return MigrationAuthorization{}, refuse(ReasonMigrationNotProvisioned, "TS 23.280 clause 5.2.9.1",
			"user %q has no MC service user profile provisioned with a permitted partner MC system list", req.PrimaryID)
	}
	list, ok := profiles[req.ProfileIndex]
	if !ok {
		return MigrationAuthorization{}, refuse(ReasonMigrationProfileIndexUnknown, "TS 23.280 table 10.6.3.2.1-1 NOTE 2",
			"user %q has no MC service user profile with index %q", req.PrimaryID, req.ProfileIndex)
	}
	permitted := false
	for _, id := range list {
		if id == req.Partner {
			permitted = true
			break
		}
	}
	if !permitted {
		return MigrationAuthorization{}, refuse(ReasonMigrationNotPermitted, "TS 23.280 clause 10.6.3.3.1 step 6",
			"profile %q of user %q does not list partner MC system %q as permitted for migration",
			req.ProfileIndex, req.PrimaryID, req.Partner)
	}

	var deauth *DeauthorizationNotification
	if prev, ok := r.migrationsOut[req.PrimaryID]; ok && prev.Partner != req.Partner {
		// TS 23.280 clause 10.6.3.3.2.2: a migrated user moving to
		// another partner MC system leaves the previous one, and the
		// primary is the system that tells it so.
		deauth = &DeauthorizationNotification{
			PartnerID: prev.PartnerID,
			PrimaryID: prev.PrimaryID,
			Partner:   prev.Partner,
		}
	}
	m := &Migration{
		PrimaryID:    req.PrimaryID,
		PartnerID:    req.PartnerID,
		Primary:      req.Primary,
		Partner:      req.Partner,
		ProfileIndex: req.ProfileIndex,
		State:        MigrationAuthorised,
		Since:        r.now(),
	}
	r.migrationsOut[req.PrimaryID] = m
	return MigrationAuthorization{
		Response:    MigrationResponse{PartnerID: req.PartnerID, PrimaryID: req.PrimaryID, Granted: true},
		Migration:   *m,
		Deauthorise: deauth,
	}, nil
}

// DeauthoriseMigration ends a migration from the primary side and
// returns the notification of TS 23.280 table 10.6.3.2.3-1 for the
// partner. It covers both clause 10.6.3.3.2.1, where the user returns
// to its primary MC system, and the primary withdrawing the
// authorisation on its own initiative.
//
// This method is the concrete form of the authority the primary keeps
// while a user is migrated: the partner is serving the user, but it is
// not the system that decides whether the user may keep being served.
// A registry that is the partner rather than the primary is refused
// here by name.
func (r *Registry) DeauthoriseMigration(primaryID mcxid.MCServiceID) (DeauthorizationNotification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.migrationsOut[primaryID]
	if !ok {
		if in, isMigrant := r.migrationsIn[primaryID]; isMigrant {
			return DeauthorizationNotification{}, refuse(ReasonNotPrimarySystem, "TS 23.280 clause 10.6.3.2.3",
				"user %q is migrated into this system from primary MC system %q; only that system de-authorises the migration",
				primaryID, in.Primary)
		}
		return DeauthorizationNotification{}, refuse(ReasonMigrationUnknown, "TS 23.280 clause 10.6.3.2.3",
			"no migration is recorded for user %q in this system", primaryID)
	}
	n := DeauthorizationNotification{PartnerID: m.PartnerID, PrimaryID: m.PrimaryID, Partner: m.Partner}
	delete(r.migrationsOut, primaryID)
	return n, nil
}

// MigrationOf returns the migration this system holds as the primary MC
// system of the user.
func (r *Registry) MigrationOf(primaryID mcxid.MCServiceID) (Migration, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.migrationsOut[primaryID]
	if !ok {
		return Migration{}, refuse(ReasonMigrationUnknown, "TS 23.280 clause 10.6.3.3.1 step 7",
			"no migration is recorded for user %q in this system", primaryID)
	}
	return *m, nil
}

// MigratedTo says where a communication addressed to a migrated user in
// this, their primary, system must be redirected: their MC service ID
// in the partner system and that partner. It refuses until the partner
// has reported that MC service authorization completed there, because
// TS 23.280 clause 10.6.3.3.1 NOTE 3 permits redirection only then, and
// a communication redirected earlier arrives at a system that is not yet
// serving the user.
func (r *Registry) MigratedTo(primaryID mcxid.MCServiceID) (mcxid.MCServiceID, mcxid.MCSystemID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.migrationsOut[primaryID]
	if !ok {
		return "", "", refuse(ReasonMigrationUnknown, "TS 23.280 clause 10.6.3.3.1 step 7",
			"no migration is recorded for user %q in this system", primaryID)
	}
	if m.State != MigrationServiceAuthorised {
		return "", "", refuse(ReasonMigrationNotServiceAuthorised, "TS 23.280 clause 10.6.3.3.1 NOTE 3",
			"user %q is %q at partner MC system %q; redirection applies only after MC service authorization completes there",
			primaryID, m.State, m.Partner)
	}
	return m.PartnerID, m.Partner, nil
}

// RecordServiceAuthorization is the primary MC system receiving the MC
// service authorization notification of TS 23.280 table 10.6.3.2.4-1
// (step 14), after which redirection applies.
func (r *Registry) RecordServiceAuthorization(n ServiceAuthorizationNotification) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.migrationsOut {
		if m.PartnerID != n.PartnerID {
			continue
		}
		if !n.Authorized {
			delete(r.migrationsOut, m.PrimaryID)
			return nil
		}
		m.State = MigrationServiceAuthorised
		m.Since = r.now()
		return nil
	}
	return refuse(ReasonMigrationUnknown, "TS 23.280 table 10.6.3.2.4-1",
		"no migration is recorded in this system for the partner-issued MC service ID %q", n.PartnerID)
}

// ProfileAuthority returns the MC system that is the source of a user's
// MC service user profile. For a user migrated into this system it is
// that user's primary MC system, not this one: TS 23.280 clause 10.1.4.4
// has an MC service user receiving service from a partner MC system
// still obtaining the profile from the primary. For a user this system
// is primary for it is this system, migrated or not.
func (r *Registry) ProfileAuthority(user mcxid.MCServiceID) (mcxid.MCSystemID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if m, ok := r.migrationsIn[user]; ok {
		return m.Primary, nil
	}
	if _, ok := r.migrationsOut[user]; ok {
		return r.cfg.SystemID, nil
	}
	if _, ok := r.permitted[user]; ok {
		return r.cfg.SystemID, nil
	}
	return "", refuse(ReasonMigrationUnknown, "TS 23.280 clause 10.1.4.4",
		"user %q is neither provisioned in this system nor migrated into it, so this system is not a profile authority for it", user)
}

// ExpectMigrant provisions, on the partner side, one user this system
// is willing to accept as a migrant. TS 23.280 clause 10.6.3.3.1 step 2
// requires an initial authorization check by the partner MC service
// server and its NOTE 2 puts the criteria out of scope, offering "a
// pre-configured list of users who are expected to request migrated
// service authorization" as an example. This package uses exactly that
// list and nothing else; a deployment with a different criterion has to
// apply it before calling in.
func (r *Registry) ExpectMigrant(partnerID, primaryID mcxid.MCServiceID, primary mcxid.MCSystemID) error {
	if err := partnerID.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.2",
			"migrant MC service ID issued by this system: %v", err)
	}
	if err := primaryID.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.2",
			"migrant MC service ID in its primary MC system: %v", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.establishedPartner(primary); err != nil {
		return err
	}
	r.expected[partnerID] = expectedMigrant{PrimaryID: primaryID, Primary: primary}
	return nil
}

// CheckMigrant is the partner MC service server's initial authorization
// check, TS 23.280 clause 10.6.3.3.1 step 2, performed before the
// request is relayed on to the user's primary MC system. It is exposed
// separately from StoreMigration so that a partner can refuse a migrant
// it does not expect without troubling the primary system for an answer.
func (r *Registry) CheckMigrant(req MigrationRequest) error {
	if err := validateMigrationRequest(req); err != nil {
		return err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.checkMigrant(req)
}

// checkMigrant is the body of CheckMigrant. Caller holds at least a
// read lock.
func (r *Registry) checkMigrant(req MigrationRequest) error {
	if req.Partner != r.cfg.SystemID {
		return refuse(ReasonNotAddressedToThisSystem, "TS 23.280 clause 10.6.3.3.1 step 1",
			"the request names %q as the partner MC system; this system is %q", req.Partner, r.cfg.SystemID)
	}
	p, err := r.partner(req.Primary)
	if err != nil {
		return err
	}
	if p.est.Established.IsZero() {
		return refuse(ReasonPartnerNotEstablished, "TS 23.280 clause 5.2.10.2",
			"partner MC system %q is declared but not established; call Establish", req.Primary)
	}
	if !p.Migration.permitsInbound() {
		return refuse(ReasonMigrationNotPermitted, "TS 23.280 clause 5.2.9.1 NOTE 1",
			"the migration agreement with MC system %q is %q, which does not permit its users to migrate here",
			req.Primary, p.Migration)
	}
	exp, ok := r.expected[req.PartnerID]
	if !ok {
		return refuse(ReasonMigrantNotExpected, "TS 23.280 clause 10.6.3.3.1 step 2 NOTE 2",
			"MC service ID %q is not on this system's list of expected migrants", req.PartnerID)
	}
	if exp.PrimaryID != req.PrimaryID || exp.Primary != req.Primary {
		return refuse(ReasonIdentityMismatch, "TS 23.280 clause 10.6.3.3.1 step 2",
			"migrant %q is expected as %q from MC system %q, but the request presents %q from %q",
			req.PartnerID, exp.PrimaryID, exp.Primary, req.PrimaryID, req.Primary)
	}
	return nil
}

// StoreMigration is the partner MC service server storing the migrated
// user's information at TS 23.280 clause 10.6.3.3.1 step 11, on the
// strength of the primary's response. The initial authorization check
// of step 2 is repeated here rather than assumed, because between the
// two steps the request travelled through two gateway servers.
//
// The user is not yet redirectable: step 11 stores the mapping, and
// NOTE 3 defers its use to after step 14.
func (r *Registry) StoreMigration(req MigrationRequest, resp MigrationResponse) (Migration, error) {
	if err := validateMigrationRequest(req); err != nil {
		return Migration{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.checkMigrant(req); err != nil {
		return Migration{}, err
	}
	if resp.PartnerID != req.PartnerID || resp.PrimaryID != req.PrimaryID {
		return Migration{}, refuse(ReasonIdentityMismatch, "TS 23.280 table 10.6.3.2.2-1 NOTE",
			"the response carries (%q, %q); the request carried (%q, %q)",
			resp.PartnerID, resp.PrimaryID, req.PartnerID, req.PrimaryID)
	}
	if !resp.Granted {
		return Migration{}, refuse(ReasonMigrationRefusedByPrimary, "TS 23.280 table 10.6.3.2.2-1",
			"primary MC system %q returned a failure Result for the migration of %q", req.Primary, req.PrimaryID)
	}
	m := &Migration{
		PrimaryID:    req.PrimaryID,
		PartnerID:    req.PartnerID,
		Primary:      req.Primary,
		Partner:      req.Partner,
		ProfileIndex: req.ProfileIndex,
		State:        MigrationAuthorised,
		Since:        r.now(),
	}
	r.migrationsIn[req.PartnerID] = m
	return *m, nil
}

// CompleteServiceAuthorization records that the migrated user has
// completed MC service authorization in this partner system (TS 23.280
// clause 10.6.3.3.1 step 13) and returns the notification to send to the
// primary (step 14, table 10.6.3.2.4-1).
func (r *Registry) CompleteServiceAuthorization(partnerID mcxid.MCServiceID) (ServiceAuthorizationNotification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.migrationsIn[partnerID]
	if !ok {
		return ServiceAuthorizationNotification{}, refuse(ReasonMigrationUnknown, "TS 23.280 clause 10.6.3.3.1 step 11",
			"no migration is stored in this system for MC service ID %q", partnerID)
	}
	m.State = MigrationServiceAuthorised
	m.Since = r.now()
	return ServiceAuthorizationNotification{PartnerID: partnerID, Authorized: true}, nil
}

// MigrantOf returns the migration this system holds as the partner MC
// system serving the user.
func (r *Registry) MigrantOf(partnerID mcxid.MCServiceID) (Migration, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.migrationsIn[partnerID]
	if !ok {
		return Migration{}, refuse(ReasonMigrationUnknown, "TS 23.280 clause 10.6.3.3.1 step 11",
			"no migration is stored in this system for MC service ID %q", partnerID)
	}
	return *m, nil
}

// HomeOf says where a communication involving a migrated user must be
// redirected back to: the user's MC service ID in its primary MC system
// and that system. As on the primary side it refuses before service
// authorization completes (TS 23.280 clause 10.6.3.3.1 NOTE 3).
func (r *Registry) HomeOf(partnerID mcxid.MCServiceID) (mcxid.MCServiceID, mcxid.MCSystemID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.migrationsIn[partnerID]
	if !ok {
		return "", "", refuse(ReasonMigrationUnknown, "TS 23.280 clause 10.6.3.3.1 step 11",
			"no migration is stored in this system for MC service ID %q", partnerID)
	}
	if m.State != MigrationServiceAuthorised {
		return "", "", refuse(ReasonMigrationNotServiceAuthorised, "TS 23.280 clause 10.6.3.3.1 NOTE 3",
			"migrant %q is %q; redirection applies only after MC service authorization completes here",
			partnerID, m.State)
	}
	return m.PrimaryID, m.Primary, nil
}

// EndMigration is the partner MC system acting on the de-authorization
// notification of TS 23.280 table 10.6.3.2.3-1: the user is no longer
// migrated here. It refuses a notification from a system that is not the
// recorded primary of that migrant, because a partner acting on such a
// notification would let one MC system end another's migration.
func (r *Registry) EndMigration(n DeauthorizationNotification, from mcxid.MCSystemID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.migrationsIn[n.PartnerID]
	if !ok {
		return refuse(ReasonMigrationUnknown, "TS 23.280 table 10.6.3.2.3-1",
			"no migration is stored in this system for MC service ID %q", n.PartnerID)
	}
	if from != m.Primary {
		return refuse(ReasonNotPrimarySystem, "TS 23.280 clause 10.6.3.2.3",
			"MC system %q sent the de-authorization for %q, whose primary MC system is %q",
			from, n.PartnerID, m.Primary)
	}
	if n.PrimaryID != m.PrimaryID {
		return refuse(ReasonIdentityMismatch, "TS 23.280 table 10.6.3.2.3-1",
			"the notification names primary MC service ID %q; the stored migration has %q",
			n.PrimaryID, m.PrimaryID)
	}
	delete(r.migrationsIn, n.PartnerID)
	return nil
}

// Migrants lists the users migrated into this system, in identity order.
func (r *Registry) Migrants() []mcxid.MCServiceID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]mcxid.MCServiceID, 0, len(r.migrationsIn))
	for id := range r.migrationsIn {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// validateMigrationRequest checks the mandatory information elements of
// TS 23.280 table 10.6.3.2.1-1 and the two MC system identities.
func validateMigrationRequest(req MigrationRequest) error {
	if err := req.PartnerID.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 table 10.6.3.2.1-1 NOTE 1",
			"MC service ID provided by the partner MC system: %v", err)
	}
	if err := req.PrimaryID.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 table 10.6.3.2.1-1",
			"MC service ID in the primary MC system: %v", err)
	}
	if req.ProfileIndex == "" {
		return refuse(ReasonNotConfigured, "TS 23.280 table 10.6.3.2.1-1 NOTE 2",
			"migration service authorization request for %q carries no MC service user profile index, which is mandatory",
			req.PrimaryID)
	}
	if err := req.Partner.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.4",
			"partner MC system identity: %v", err)
	}
	if err := req.Primary.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.4",
			"primary MC system identity: %v", err)
	}
	if req.Partner == req.Primary {
		return refuse(ReasonNotAddressedToThisSystem, "TS 23.280 clause 5.2.9.1",
			"the request names %q as both the primary and the partner MC system; migration is between two MC systems", req.Partner)
	}
	return nil
}
