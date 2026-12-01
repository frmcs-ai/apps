// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// CrossSystemPatchPolicy is this MC system's policy on temporary
// groups that span MC systems. TS 23.280 clause 10.2.4.4 splits its
// regroup rules on exactly this condition ("If the policy of the MC
// system allows a temporary group to include groups from other MC
// systems ..." / "If the policy of the MC system does not allow ...")
// and does not say which way a system is configured. The zero value is
// therefore not a policy, and New refuses a Config that leaves it
// unset rather than picking the permissive or the restrictive branch.
type CrossSystemPatchPolicy string

const (
	// CrossSystemPatchAllowed: a temporary group may include groups
	// homed in other MC systems, subject to the controlling-server
	// rules of clause 10.2.4.4.
	CrossSystemPatchAllowed CrossSystemPatchPolicy = "allowed"
	// CrossSystemPatchDisallowed: every group in a temporary group must
	// be homed in this MC system.
	CrossSystemPatchDisallowed CrossSystemPatchPolicy = "disallowed"
)

// Config is one MC system's own configuration. Every field is
// required; see ReasonNotConfigured.
type Config struct {
	// SystemID is this MC system's identity (TS 23.280 clause 8.1.4).
	// It is what "local" means in every method below: the registry
	// answers as this system, never as a neutral observer.
	SystemID mcxid.MCSystemID

	// SecurityDomain is the KMS URI of this system's home security
	// domain (TS 33.180 clause 5.2.8.1.2: KMS URI, logical KMS and
	// security domain are one-to-one).
	SecurityDomain SecurityDomain

	// MaxAffiliations is N2, the maximum number of MC service groups a
	// user may be affiliated to simultaneously (TS 23.280 clause
	// 10.8.3.2.2 step 2). TS 23.280 does not fix a value, so there is
	// nothing to default it to; it must be stated and must be positive.
	MaxAffiliations int

	// CrossSystemPatch is the policy of TS 23.280 clause 10.2.4.4 on
	// temporary groups spanning MC systems.
	CrossSystemPatch CrossSystemPatchPolicy

	// TransmissionRetention is how long a transmission identifier is
	// remembered for the purpose of suppressing a second fan-out of the
	// same transmission (see Deliver). It bounds the memory the loop
	// suppression costs. There is no clause behind the value: it is an
	// engineering bound on this package's own mechanism and must be
	// stated by the deployment, which knows how long its longest
	// transmission can take.
	TransmissionRetention time.Duration

	// Now is the clock. It is required rather than defaulted to
	// time.Now so that patch lifetimes, certificate validity and
	// migration timestamps are all read from one source the caller
	// controls, and so tests are not timing-dependent.
	Now func() time.Time
}

// Registry is one MC system's interconnection and migration state.
// Safe for concurrent use. The zero value is not usable; call New.
type Registry struct {
	mu  sync.RWMutex
	cfg Config

	partners map[mcxid.MCSystemID]*partnerState
	groups   map[mcxid.MCServiceGroupID]*groupState

	patches     map[PatchID]*patchState
	groupPatch  map[mcxid.MCServiceGroupID]PatchID // a group is in at most one live patch
	transmitted map[TransmissionID]transmission

	// migrationsOut are users this system is primary for who are
	// migrated to a partner, keyed by their MC service ID in this
	// system (TS 23.280 clause 10.6.3.3.1 step 7).
	migrationsOut map[mcxid.MCServiceID]*Migration
	// migrationsIn are users migrated into this system, keyed by the MC
	// service ID this system's identity management server issued them
	// (step 11).
	migrationsIn map[mcxid.MCServiceID]*Migration
	// permitted is the per-user list of partner MC systems the user may
	// migrate to (TS 23.280 clause 5.2.9.1, carried in the user
	// profile), keyed by MC service ID then by profile index.
	permitted map[mcxid.MCServiceID]map[string][]mcxid.MCSystemID
	// expected is the partner-side list of users this system is willing
	// to accept as migrants (clause 10.6.3.3.1 step 2 NOTE 2).
	expected map[mcxid.MCServiceID]expectedMigrant
}

// expectedMigrant is one entry of the partner-side pre-configured list.
type expectedMigrant struct {
	// PrimaryID is the migrant's MC service ID in its primary MC system.
	PrimaryID mcxid.MCServiceID
	// Primary is the migrant's primary MC system.
	Primary mcxid.MCSystemID
}

// New validates the configuration and returns an empty registry. It
// refuses rather than filling anything in.
func New(cfg Config) (*Registry, error) {
	if err := cfg.SystemID.Validate(); err != nil {
		return nil, refuse(ReasonNotConfigured, "TS 23.280 clause 8.1.4",
			"Config.SystemID: %v", err)
	}
	if cfg.SecurityDomain == "" {
		return nil, refuse(ReasonNotConfigured, "TS 33.180 clause 5.2.8.1.2",
			"Config.SecurityDomain: this system's KMS URI is not set")
	}
	if cfg.MaxAffiliations <= 0 {
		return nil, refuse(ReasonNotConfigured, "TS 23.280 clause 10.8.3.2.2 step 2",
			"Config.MaxAffiliations: N2 must be stated and positive, got %d", cfg.MaxAffiliations)
	}
	switch cfg.CrossSystemPatch {
	case CrossSystemPatchAllowed, CrossSystemPatchDisallowed:
	default:
		return nil, refuse(ReasonNotConfigured, "TS 23.280 clause 10.2.4.4",
			"Config.CrossSystemPatch: the policy on temporary groups spanning MC systems must be %q or %q, got %q",
			CrossSystemPatchAllowed, CrossSystemPatchDisallowed, cfg.CrossSystemPatch)
	}
	if cfg.TransmissionRetention <= 0 {
		return nil, refuse(ReasonNotConfigured, "operational practice",
			"Config.TransmissionRetention: the window over which a transmission id is remembered must be stated and positive")
	}
	if cfg.Now == nil {
		return nil, refuse(ReasonNotConfigured, "operational practice",
			"Config.Now: no clock supplied")
	}
	return &Registry{
		cfg:           cfg,
		partners:      map[mcxid.MCSystemID]*partnerState{},
		groups:        map[mcxid.MCServiceGroupID]*groupState{},
		patches:       map[PatchID]*patchState{},
		groupPatch:    map[mcxid.MCServiceGroupID]PatchID{},
		transmitted:   map[TransmissionID]transmission{},
		migrationsOut: map[mcxid.MCServiceID]*Migration{},
		migrationsIn:  map[mcxid.MCServiceID]*Migration{},
		permitted:     map[mcxid.MCServiceID]map[string][]mcxid.MCSystemID{},
		expected:      map[mcxid.MCServiceID]expectedMigrant{},
	}, nil
}

// SystemID is this MC system's identity.
func (r *Registry) SystemID() mcxid.MCSystemID { return r.cfg.SystemID }

// SecurityDomain is this MC system's home security domain.
func (r *Registry) SecurityDomain() SecurityDomain { return r.cfg.SecurityDomain }

// now reads the configured clock.
func (r *Registry) now() time.Time { return r.cfg.Now() }
