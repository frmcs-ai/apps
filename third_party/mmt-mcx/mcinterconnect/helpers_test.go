// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// The two systems used throughout: a county public-safety MC system and
// a neighbouring city one, the shape the register's multi-agency case
// takes.
const (
	countySystem = mcxid.MCSystemID("sip:mc.county.example")
	countyKMS    = SecurityDomain("kms.county.example")
	citySystem   = mcxid.MCSystemID("sip:mc.city.example")
	cityKMS      = SecurityDomain("kms.city.example")
	stateSystem  = mcxid.MCSystemID("sip:mc.state.example")
	stateKMS     = SecurityDomain("kms.state.example")
)

var epoch = time.Date(2026, 9, 7, 8, 0, 0, 0, time.UTC)

// clock is the injected time source. Config.Now is required, so every
// test controls it and none is timing-dependent.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// newRegistry builds a registry for systemID with a fresh clock.
func newRegistry(t *testing.T, systemID mcxid.MCSystemID, domain SecurityDomain) (*Registry, *clock) {
	t.Helper()
	c := &clock{t: epoch}
	r, err := New(Config{
		SystemID:              systemID,
		SecurityDomain:        domain,
		MaxAffiliations:       4,
		CrossSystemPatch:      CrossSystemPatchAllowed,
		TransmissionRetention: 30 * time.Second,
		Now:                   c.now,
	})
	if err != nil {
		t.Fatalf("New(%s): %v", systemID, err)
	}
	return r, c
}

// externalCert builds a well-formed external KMS certificate for a
// security domain. validTo of nil means no stated expiry.
func externalCert(domain SecurityDomain, validTo *time.Time) *kmsmsg.KmsCertificate {
	return &kmsmsg.KmsCertificate{
		Version:       "1.1.0",
		Role:          kmsmsg.RoleExternal,
		KmsUri:        string(domain),
		UserIdFormat:  "2",
		UserKeyPeriod: 2592000,
		UserKeyOffset: 0,
		PubAuthKey:    "0450D4670BDE75244F28D2838A0D25558A7A72686D4522D4C8273FB644",
		PubEncKey:     "0453FB3B152D2C3B0B7C9C05D8B4B0E3C8B4A2F0C1D2E3F405162738",
		ValidTo:       validTo,
	}
}

// declareAndEstablish declares a partner and takes it all the way to
// established, which every test that is not about establishment needs.
func declareAndEstablish(t *testing.T, r *Registry, p PartnerSystem, domain SecurityDomain) {
	t.Helper()
	if err := r.DeclarePartner(p); err != nil {
		t.Fatalf("DeclarePartner(%s): %v", p.ID, err)
	}
	if err := r.RecordIPConnectivity(p.ID, true); err != nil {
		t.Fatalf("RecordIPConnectivity(%s): %v", p.ID, err)
	}
	if err := r.RecordPartnerKMSCertificate(p.ID, externalCert(domain, nil)); err != nil {
		t.Fatalf("RecordPartnerKMSCertificate(%s): %v", p.ID, err)
	}
	if err := r.Establish(p.ID); err != nil {
		t.Fatalf("Establish(%s): %v", p.ID, err)
	}
}

// cityPartner is the city system as the county declares it.
func cityPartner(migration MigrationAgreement) PartnerSystem {
	return PartnerSystem{
		ID:             citySystem,
		SecurityDomain: cityKMS,
		Gateway:        "mcgw.city.example:5061",
		Migration:      migration,
	}
}

// countyPartner is the county system as the city declares it.
func countyPartner(migration MigrationAgreement) PartnerSystem {
	return PartnerSystem{
		ID:             countySystem,
		SecurityDomain: countyKMS,
		Gateway:        "mcgw.county.example:5061",
		Migration:      migration,
	}
}
