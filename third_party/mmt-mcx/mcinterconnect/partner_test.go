// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

func TestNewRefusesIncompleteConfig(t *testing.T) {
	c := &clock{t: epoch}
	full := Config{
		SystemID:              countySystem,
		SecurityDomain:        countyKMS,
		MaxAffiliations:       4,
		CrossSystemPatch:      CrossSystemPatchAllowed,
		TransmissionRetention: time.Minute,
		Now:                   c.now,
	}
	cases := []struct {
		name  string
		mutID func(*Config)
	}{
		{"no system identity", func(c *Config) { c.SystemID = "" }},
		{"system identity not a URI", func(c *Config) { c.SystemID = "county" }},
		{"no security domain", func(c *Config) { c.SecurityDomain = "" }},
		{"no N2 limit", func(c *Config) { c.MaxAffiliations = 0 }},
		{"no cross-system patch policy", func(c *Config) { c.CrossSystemPatch = "" }},
		{"no transmission retention", func(c *Config) { c.TransmissionRetention = 0 }},
		{"no clock", func(c *Config) { c.Now = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := full
			tc.mutID(&cfg)
			r, err := New(cfg)
			if err == nil {
				t.Fatalf("want a refusal, got a registry for %s", cfg.SystemID)
			}
			if r != nil {
				t.Fatal("a refused Config must not yield a registry")
			}
			if !errors.Is(err, ReasonNotConfigured) {
				t.Fatalf("want ReasonNotConfigured, got %v", err)
			}
		})
	}
	if _, err := New(full); err != nil {
		t.Fatalf("complete config refused: %v", err)
	}
}

func TestDeclarePartnerRefusals(t *testing.T) {
	cases := []struct {
		name    string
		partner PartnerSystem
		want    Reason
	}{
		{
			name:    "no identity",
			partner: PartnerSystem{SecurityDomain: cityKMS, Migration: MigrationNone},
			want:    ReasonInvalidIdentity,
		},
		{
			name:    "the partner is this system",
			partner: PartnerSystem{ID: countySystem, SecurityDomain: cityKMS, Migration: MigrationNone},
			want:    ReasonPartnerIncomplete,
		},
		{
			name:    "no security domain",
			partner: PartnerSystem{ID: citySystem, Migration: MigrationNone},
			want:    ReasonPartnerIncomplete,
		},
		{
			name:    "same security domain as this system",
			partner: PartnerSystem{ID: citySystem, SecurityDomain: countyKMS, Migration: MigrationNone},
			want:    ReasonSecurityDomainNotDistinct,
		},
		{
			name:    "topology hiding without a gateway address",
			partner: PartnerSystem{ID: citySystem, SecurityDomain: cityKMS, TopologyHiding: true, Migration: MigrationNone},
			want:    ReasonPartnerIncomplete,
		},
		{
			name:    "migration agreement not stated",
			partner: PartnerSystem{ID: citySystem, SecurityDomain: cityKMS},
			want:    ReasonPartnerIncomplete,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newRegistry(t, countySystem, countyKMS)
			err := r.DeclarePartner(tc.partner)
			if err == nil {
				t.Fatal("want a refusal")
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
		})
	}
}

// TestEstablishRefusedWithoutKMSCertificate is the case the package
// exists to make loud: an interconnection whose partner KMS certificate
// has never been obtained. Nothing about it is visible until the first
// group-keyed transmission crosses the boundary, so it must be refused
// at establishment, by name, in a message that says so.
func TestEstablishRefusedWithoutKMSCertificate(t *testing.T) {
	r, _ := newRegistry(t, countySystem, countyKMS)
	if err := r.DeclarePartner(cityPartner(MigrationNone)); err != nil {
		t.Fatalf("DeclarePartner: %v", err)
	}
	if err := r.RecordIPConnectivity(citySystem, true); err != nil {
		t.Fatalf("RecordIPConnectivity: %v", err)
	}

	err := r.Establish(citySystem)
	if err == nil {
		t.Fatal("Establish succeeded without the partner KMS certificate")
	}
	if !errors.Is(err, ReasonKMSCertificateAbsent) {
		t.Fatalf("want ReasonKMSCertificateAbsent, got %v", err)
	}
	msg := err.Error()
	for _, want := range []string{"KMS certificate", string(cityKMS), string(citySystem), "TS 33.180 clause 5.2.7.3"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal message does not name %q: %s", want, msg)
		}
	}
	if r.IsEstablished(citySystem) {
		t.Fatal("partner reported established after a refused Establish")
	}

	// Everything that depends on the interconnection stays refused too,
	// rather than half-working.
	if err := r.DefineGroup(Group{
		ID: "sip:tg.city.mutual-aid@city.example", Home: citySystem, Media: MediaUnprotected,
	}); !errors.Is(err, ReasonPartnerNotEstablished) {
		t.Fatalf("DefineGroup homed at an unestablished partner: want ReasonPartnerNotEstablished, got %v", err)
	}

	// Supplying the certificate is the whole of the fix.
	if err := r.RecordPartnerKMSCertificate(citySystem, externalCert(cityKMS, nil)); err != nil {
		t.Fatalf("RecordPartnerKMSCertificate: %v", err)
	}
	if err := r.Establish(citySystem); err != nil {
		t.Fatalf("Establish after recording the certificate: %v", err)
	}
	if !r.IsEstablished(citySystem) {
		t.Fatal("partner not established after a successful Establish")
	}
}

func TestEstablishRefusals(t *testing.T) {
	expired := epoch.Add(-time.Hour)
	future := epoch.Add(24 * time.Hour)
	revoked := true

	cases := []struct {
		name string
		// prepare runs against a registry with the city partner already
		// declared.
		prepare func(t *testing.T, r *Registry)
		want    Reason
		// certRefusal says the refusal is expected from
		// RecordPartnerKMSCertificate rather than from Establish.
		certRefusal bool
		// advance moves the clock between prepare and Establish.
		advance time.Duration
	}{
		{
			name:    "no IP connectivity recorded",
			prepare: func(t *testing.T, r *Registry) {},
			want:    ReasonNoIPConnectivity,
		},
		{
			name: "IP connectivity but no certificate",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.RecordIPConnectivity(citySystem, true))
			},
			want: ReasonKMSCertificateAbsent,
		},
		{
			name: "certificate for the wrong security domain",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.RecordIPConnectivity(citySystem, true))
				err := r.RecordPartnerKMSCertificate(citySystem, externalCert(stateKMS, nil))
				requireReason(t, err, ReasonKMSCertificateMismatch)
			},
			want:        ReasonKMSCertificateMismatch,
			certRefusal: true,
		},
		{
			name: "a Root certificate recorded as a partner's",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.RecordIPConnectivity(citySystem, true))
				c := externalCert(cityKMS, nil)
				c.Role = kmsmsg.RoleRoot
				requireReason(t, r.RecordPartnerKMSCertificate(citySystem, c), ReasonKMSCertificateRole)
			},
			want:        ReasonKMSCertificateRole,
			certRefusal: true,
		},
		{
			name: "revoked certificate",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.RecordIPConnectivity(citySystem, true))
				c := externalCert(cityKMS, nil)
				c.Revoked = &revoked
				requireReason(t, r.RecordPartnerKMSCertificate(citySystem, c), ReasonKMSCertificateRevoked)
			},
			want:        ReasonKMSCertificateRevoked,
			certRefusal: true,
		},
		{
			name: "certificate already expired",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.RecordIPConnectivity(citySystem, true))
				requireReason(t, r.RecordPartnerKMSCertificate(citySystem, externalCert(cityKMS, &expired)),
					ReasonKMSCertificateExpired)
			},
			want:        ReasonKMSCertificateExpired,
			certRefusal: true,
		},
		{
			name: "certificate expires while cached",
			prepare: func(t *testing.T, r *Registry) {
				mustNoErr(t, r.RecordIPConnectivity(citySystem, true))
				mustNoErr(t, r.RecordPartnerKMSCertificate(citySystem, externalCert(cityKMS, &future)))
			},
			want:    ReasonKMSCertificateExpired,
			advance: 48 * time.Hour,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, c := newRegistry(t, countySystem, countyKMS)
			mustNoErr(t, r.DeclarePartner(cityPartner(MigrationNone)))
			tc.prepare(t, r)
			c.advance(tc.advance)
			err := r.Establish(citySystem)
			if err == nil {
				t.Fatal("Establish succeeded where it should have refused")
			}
			if tc.certRefusal {
				// The certificate never reached the cache, so Establish
				// reports the absence rather than the fault in it.
				requireReason(t, err, ReasonKMSCertificateAbsent)
				return
			}
			requireReason(t, err, tc.want)
		})
	}
}

func TestPartnerUnknownIsDistinctFromNotEstablished(t *testing.T) {
	r, _ := newRegistry(t, countySystem, countyKMS)
	if err := r.Establish(stateSystem); !errors.Is(err, ReasonPartnerUnknown) {
		t.Fatalf("want ReasonPartnerUnknown for an undeclared system, got %v", err)
	}
	mustNoErr(t, r.DeclarePartner(cityPartner(MigrationNone)))
	if _, _, err := r.Partner(citySystem); err != nil {
		t.Fatalf("Partner: %v", err)
	}
	if err := r.DefineGroup(Group{ID: "sip:tg.a@city.example", Home: citySystem, Media: MediaUnprotected}); !errors.Is(err, ReasonPartnerNotEstablished) {
		t.Fatalf("want ReasonPartnerNotEstablished for a declared-only partner, got %v", err)
	}
}

func TestWithdrawRemovesEverythingThatDependedOnThePartner(t *testing.T) {
	r, _ := newRegistry(t, countySystem, countyKMS)
	declareAndEstablish(t, r, cityPartner(MigrationBilateral), cityKMS)

	local := mcxid.MCServiceGroupID("sip:tg.county.fire@county.example")
	remote := mcxid.MCServiceGroupID("sip:tg.city.police@city.example")
	mustNoErr(t, r.DefineGroup(Group{ID: local, Home: countySystem, Media: MediaUnprotected,
		Members: []mcxid.MCServiceID{"sip:chief@county.example"}}))
	mustNoErr(t, r.DefineGroup(Group{ID: remote, Home: citySystem, Media: MediaUnprotected}))
	if _, err := r.CreatePatch(PatchSpec{
		ID: "p1", TemporaryGroup: "sip:tg.patch1@county.example",
		Owner: "sip:chief@county.example", Controller: countySystem,
		Groups: []mcxid.MCServiceGroupID{local, remote}, Lifetime: time.Hour,
	}); err != nil {
		t.Fatalf("CreatePatch: %v", err)
	}

	torn, err := r.Withdraw(citySystem)
	if err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if len(torn) != 1 || torn[0].ID != "p1" {
		t.Fatalf("want patch p1 torn down, got %+v", torn)
	}
	if _, err := r.GroupHome(remote); !errors.Is(err, ReasonGroupUnknown) {
		t.Fatalf("group homed at the withdrawn partner survived: %v", err)
	}
	if _, err := r.PatchOf(local); !errors.Is(err, ReasonGroupNotInPatch) {
		t.Fatalf("local group still held by the torn-down patch: %v", err)
	}
	if _, err := r.GroupHome(local); err != nil {
		t.Fatalf("locally homed group removed by Withdraw: %v", err)
	}
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected refusal: %v", err)
	}
}

func requireReason(t *testing.T, err error, want Reason) {
	t.Helper()
	if err == nil {
		t.Fatalf("want refusal %v, got success", want)
	}
	if !errors.Is(err, want) {
		t.Fatalf("want refusal %v, got %v", want, err)
	}
	var f *Fault
	if !errors.As(err, &f) {
		t.Fatalf("refusal %v is not a *Fault: %T", want, err)
	}
	if f.Detail == "" {
		t.Errorf("refusal %v carries no detail", want)
	}
	if f.Basis == "" {
		t.Errorf("refusal %v cites neither a clause nor operational practice", want)
	}
}
