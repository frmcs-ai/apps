// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"sort"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// SecurityDomain is a KMS URI. TS 33.180 clause 5.2.8.1.2: "The KMS URI
// is the URI used to identify a logical KMS. This represents a security
// domain of users with shared trust. A logical KMS supports exactly one
// security domain, hence there is a one-to-one correspondence between
// KMS URIs, security domains and logical KMSs." The type exists so that
// a KMS URI cannot be passed where an MC system identity is expected:
// the two are different things and a system may be reachable without
// being trusted.
type SecurityDomain string

func (d SecurityDomain) String() string { return string(d) }

// MigrationAgreement is what the two MC service providers have agreed
// about migration. TS 23.280 clause 5.2.9.1: "Migration of MC service
// users between any two MC systems can be on a bilateral or unilateral
// basis", and NOTE 1 leaves which one to the business agreement. There
// is therefore nothing to default it to, and the zero value is not an
// agreement.
type MigrationAgreement string

const (
	// MigrationNone: interconnection only. Users of neither system may
	// migrate to the other.
	MigrationNone MigrationAgreement = "none"
	// MigrationOutbound: this system's users may migrate to the
	// partner; the partner's users may not migrate here.
	MigrationOutbound MigrationAgreement = "outbound"
	// MigrationInbound: the partner's users may migrate here; this
	// system's users may not migrate there.
	MigrationInbound MigrationAgreement = "inbound"
	// MigrationBilateral: both directions.
	MigrationBilateral MigrationAgreement = "bilateral"
)

func (a MigrationAgreement) permitsOutbound() bool {
	return a == MigrationOutbound || a == MigrationBilateral
}

func (a MigrationAgreement) permitsInbound() bool {
	return a == MigrationInbound || a == MigrationBilateral
}

// PartnerSystem is another MC system this system has an interconnection
// arrangement with (TS 23.280 clause 5.2.10.1: a second MC system in a
// different trust domain).
type PartnerSystem struct {
	// ID is the partner's MC system identity (TS 23.280 clause 8.1.4).
	ID mcxid.MCSystemID

	// SecurityDomain is the partner's KMS URI. It must differ from this
	// system's: interconnection is defined as reaching a system in a
	// different trust domain.
	SecurityDomain SecurityDomain

	// TopologyHiding records that the partner requires its internal
	// topology to be hidden (TS 23.280 clause 5.2.10.7), which is done
	// with signalling proxies and gateway MC service servers. This
	// package does not hide anything; it only refuses to establish a
	// partner that requires hiding without an address to send to.
	TopologyHiding bool

	// Gateway is the address of the partner's MC gateway server
	// (TS 33.180 clause 11.1.3) or, where topology hiding is not
	// required, of the peer server this system will talk to
	// (TS 23.280 clause 10.2.7.2 precondition: "The primary MC system
	// ... has been configured with addressing information for the group
	// management server in the partner MC system"). Required when
	// TopologyHiding is set; this package never derives an address.
	Gateway string

	// Migration is the migration agreement in force with this partner.
	Migration MigrationAgreement
}

// Establishment is what has actually been established with a partner,
// as opposed to what has been agreed. The distinction is the point of
// this type: a signed agreement and a configured address do not make an
// interconnection usable.
type Establishment struct {
	// IPConnectivity records that IP connectivity between the two MC
	// systems exists (TS 23.280 clause 5.2.10.2: "IP connectivity is
	// required between MC systems wishing to interconnect").
	IPConnectivity bool
	// KMSCertificate is the partner security domain's KMS certificate
	// as cached by this system (TS 33.180 clause 5.2.7.3). nil means it
	// has not been obtained.
	KMSCertificate *kmsmsg.KmsCertificate
	// Established is when Establish last succeeded. Zero means never.
	Established time.Time
}

// partnerState is the stored form.
type partnerState struct {
	PartnerSystem
	est Establishment
}

// DeclarePartner records an interconnection arrangement with another MC
// system. Declaring is not establishing: the partner cannot be used
// until Establish succeeds.
func (r *Registry) DeclarePartner(p PartnerSystem) error {
	if err := p.ID.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.4",
			"partner MC system identity: %v", err)
	}
	if p.ID == r.cfg.SystemID {
		return refuse(ReasonPartnerIncomplete, "TS 23.280 clause 5.2.10.1",
			"partner MC system %q is this system; interconnection is between two MC systems", p.ID)
	}
	if p.SecurityDomain == "" {
		return refuse(ReasonPartnerIncomplete, "TS 33.180 clause 5.2.7.2",
			"partner MC system %q: no security domain (KMS URI) declared", p.ID)
	}
	if p.SecurityDomain == r.cfg.SecurityDomain {
		return refuse(ReasonSecurityDomainNotDistinct, "TS 33.180 clause 5.2.8.1.2",
			"partner MC system %q declares KMS URI %q, which is this system's own security domain",
			p.ID, p.SecurityDomain)
	}
	if p.TopologyHiding && p.Gateway == "" {
		return refuse(ReasonPartnerIncomplete, "TS 23.280 clause 5.2.10.7; TS 33.180 clause 11.1.3",
			"partner MC system %q requires topology hiding but no MC gateway server address is configured", p.ID)
	}
	switch p.Migration {
	case MigrationNone, MigrationOutbound, MigrationInbound, MigrationBilateral:
	default:
		return refuse(ReasonPartnerIncomplete, "TS 23.280 clause 5.2.9.1 NOTE 1",
			"partner MC system %q: the migration agreement must be stated as one of %q, %q, %q or %q, got %q",
			p.ID, MigrationNone, MigrationOutbound, MigrationInbound, MigrationBilateral, p.Migration)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.partners[p.ID]; ok {
		return refuse(ReasonPartnerAlreadyDeclared, "operational practice",
			"partner MC system %q is already declared; withdraw it before redeclaring", p.ID)
	}
	r.partners[p.ID] = &partnerState{PartnerSystem: p}
	return nil
}

// RecordIPConnectivity records that IP connectivity to the partner
// exists (TS 23.280 clause 5.2.10.2). The check itself is a network
// operation this package does not perform; the caller asserts it.
func (r *Registry) RecordIPConnectivity(id mcxid.MCSystemID, reachable bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.partner(id)
	if err != nil {
		return err
	}
	p.est.IPConnectivity = reachable
	if !reachable {
		p.est.Established = time.Time{}
	}
	return nil
}

// RecordPartnerKMSCertificate stores the partner security domain's KMS
// certificate (TS 33.180 clause 5.2.7.3: the sender looks up the KMS
// certificate for the receiver's KMS URI from the cache downloaded from
// its home KMS). The certificate is supplied by the caller — kmsmsg
// parses it out of a KmsCertCache and kmsrun serves it — and this
// package checks only the things a configuration error gets wrong.
// Its XML signature is not verified here.
func (r *Registry) RecordPartnerKMSCertificate(id mcxid.MCSystemID, cert *kmsmsg.KmsCertificate) error {
	if cert == nil {
		return refuse(ReasonKMSCertificateAbsent, "TS 33.180 clause 5.2.7.3",
			"partner MC system %q: no KMS certificate supplied", id)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.partner(id)
	if err != nil {
		return err
	}
	if SecurityDomain(cert.KmsUri) != p.SecurityDomain {
		return refuse(ReasonKMSCertificateMismatch, "TS 33.180 clause 5.2.7.3",
			"partner MC system %q declares security domain %q but the certificate is for KMS URI %q",
			id, p.SecurityDomain, cert.KmsUri)
	}
	// A partner's certificate is by definition external to this
	// system's own security domain (TS 33.180 clause 3.1: "External KMS:
	// The KMS which is the root of trust for a specific External
	// Security Domain"; D.3.2.2 carries the distinction in the Role
	// attribute). A Root certificate here means this system's own KMS
	// certificate was recorded against a partner by mistake, which
	// would make traffic to the partner encrypt to ourselves.
	if cert.Role != kmsmsg.RoleExternal {
		return refuse(ReasonKMSCertificateRole, "TS 33.180 clause D.3.2.2",
			"partner MC system %q: KMS certificate Role is %q, an interconnected partner's certificate is %q",
			id, cert.Role, kmsmsg.RoleExternal)
	}
	if cert.Revoked != nil && *cert.Revoked {
		return refuse(ReasonKMSCertificateRevoked, "TS 33.180 clause D.3.2.2",
			"partner MC system %q: KMS certificate for %q is marked revoked", id, cert.KmsUri)
	}
	now := r.now()
	if cert.ValidFrom != nil && now.Before(*cert.ValidFrom) {
		return refuse(ReasonKMSCertificateExpired, "TS 33.180 clause D.3.2.2",
			"partner MC system %q: KMS certificate for %q is not valid until %s",
			id, cert.KmsUri, cert.ValidFrom.Format(time.RFC3339))
	}
	if cert.ValidTo != nil && !now.Before(*cert.ValidTo) {
		return refuse(ReasonKMSCertificateExpired, "TS 33.180 clause D.3.2.2",
			"partner MC system %q: KMS certificate for %q expired at %s",
			id, cert.KmsUri, cert.ValidTo.Format(time.RFC3339))
	}
	c := *cert
	p.est.KMSCertificate = &c
	return nil
}

// Establish makes a declared partner usable. It refuses, naming what is
// missing, until everything interconnection needs is present. The KMS
// certificate is checked here as well as at recording time because a
// certificate can fall out of its validity window while sitting in the
// cache, and the failure that produces — group-keyed traffic that
// cannot be encrypted to the partner — is silent at the point of use.
func (r *Registry) Establish(id mcxid.MCSystemID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, err := r.partner(id)
	if err != nil {
		return err
	}
	if !p.est.IPConnectivity {
		return refuse(ReasonNoIPConnectivity, "TS 23.280 clause 5.2.10.2",
			"partner MC system %q: IP connectivity between the two MC systems has not been recorded", id)
	}
	cert := p.est.KMSCertificate
	if cert == nil {
		return refuse(ReasonKMSCertificateAbsent, "TS 33.180 clause 5.2.7.3",
			"partner MC system %q: the KMS certificate for its security domain %q has not been obtained, "+
				"so nothing can be encrypted to that domain and group-keyed traffic across this boundary would fail at first use",
			id, p.SecurityDomain)
	}
	now := r.now()
	if cert.ValidTo != nil && !now.Before(*cert.ValidTo) {
		return refuse(ReasonKMSCertificateExpired, "TS 33.180 clause D.3.2.2",
			"partner MC system %q: the cached KMS certificate for %q expired at %s",
			id, cert.KmsUri, cert.ValidTo.Format(time.RFC3339))
	}
	if cert.Revoked != nil && *cert.Revoked {
		return refuse(ReasonKMSCertificateRevoked, "TS 33.180 clause D.3.2.2",
			"partner MC system %q: the cached KMS certificate for %q is marked revoked", id, cert.KmsUri)
	}
	p.est.Established = now
	return nil
}

// Withdraw removes a partner and everything that depended on it: the
// group shares made to it, the affiliations its users held, the groups
// it was the home of, any patch that had one of those groups in it, and
// the migrations in either direction. Nothing is left pointing at a
// partner that is no longer established, because a stale share is a
// share whose keying nobody is maintaining and a patch with an
// unreachable member group delivers to nowhere while still occupying
// the groups that are reachable.
//
// The patches torn down are returned so the caller can send the
// teardown notifications of TS 23.280 clause 10.2.2.9.
func (r *Registry) Withdraw(id mcxid.MCSystemID) ([]Patch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.partner(id); err != nil {
		return nil, err
	}
	delete(r.partners, id)

	orphaned := map[mcxid.MCServiceGroupID]bool{}
	for gid, g := range r.groups {
		delete(g.shares, id)
		for user, aff := range g.affiliated {
			if aff.ServingSystem == id {
				delete(g.affiliated, user)
			}
		}
		if g.home == id {
			orphaned[gid] = true
		}
	}
	torn := []Patch{}
	for pid, p := range r.patches {
		affected := orphaned[p.TemporaryGroup]
		for gid := range p.members {
			if orphaned[gid] {
				affected = true
				break
			}
		}
		if affected {
			torn = append(torn, p.Patch)
			r.removePatch(pid)
		}
	}
	sort.Slice(torn, func(i, j int) bool { return torn[i].ID < torn[j].ID })
	for gid := range orphaned {
		delete(r.groups, gid)
	}

	for user, m := range r.migrationsOut {
		if m.Partner == id {
			delete(r.migrationsOut, user)
		}
	}
	for user, m := range r.migrationsIn {
		if m.Primary == id {
			delete(r.migrationsIn, user)
		}
	}
	return torn, nil
}

// Partner returns a declared partner and what has been established with
// it.
func (r *Registry) Partner(id mcxid.MCSystemID) (PartnerSystem, Establishment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, err := r.partner(id)
	if err != nil {
		return PartnerSystem{}, Establishment{}, err
	}
	return p.PartnerSystem, p.est, nil
}

// Partners lists the declared partner MC systems, ordered by identity
// so that status output and evidence are stable.
func (r *Registry) Partners() []mcxid.MCSystemID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]mcxid.MCSystemID, 0, len(r.partners))
	for id := range r.partners {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// IsEstablished reports whether the partner may be used.
func (r *Registry) IsEstablished(id mcxid.MCSystemID) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.partners[id]
	return ok && !p.est.Established.IsZero()
}

// partner looks up a declared partner. Caller holds the lock.
func (r *Registry) partner(id mcxid.MCSystemID) (*partnerState, error) {
	p, ok := r.partners[id]
	if !ok {
		return nil, refuse(ReasonPartnerUnknown, "TS 23.280 clause 5.2.10.1",
			"MC system %q has not been declared as an interconnection partner of %q", id, r.cfg.SystemID)
	}
	return p, nil
}

// establishedPartner looks up a partner that has been established.
// Caller holds the lock.
func (r *Registry) establishedPartner(id mcxid.MCSystemID) (*partnerState, error) {
	p, err := r.partner(id)
	if err != nil {
		return nil, err
	}
	if p.est.Established.IsZero() {
		return nil, refuse(ReasonPartnerNotEstablished, "TS 23.280 clause 5.2.10.2",
			"partner MC system %q is declared but not established; call Establish", id)
	}
	return p, nil
}
