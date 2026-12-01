// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"errors"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

const (
	fireTG    = mcxid.MCServiceGroupID("sip:tg.county.fire@county.example")
	emsTG     = mcxid.MCServiceGroupID("sip:tg.county.ems@county.example")
	policeTG  = mcxid.MCServiceGroupID("sip:tg.city.police@city.example")
	patchTG   = mcxid.MCServiceGroupID("sip:tg.patch.incident-114@county.example")
	patchTG2  = mcxid.MCServiceGroupID("sip:tg.patch.incident-115@county.example")
	commander = mcxid.MCServiceID("sip:ic.114@county.example")
	deputy    = mcxid.MCServiceID("sip:deputy@county.example")
)

// patchRegistry is the county system with three groups: two of its own
// and one homed in the established city partner.
func patchRegistry(t *testing.T) (*Registry, *clock) {
	t.Helper()
	r, c := newRegistry(t, countySystem, countyKMS)
	declareAndEstablish(t, r, cityPartner(MigrationNone), cityKMS)
	for _, g := range []Group{
		{ID: fireTG, Home: countySystem, Media: MediaUnprotected},
		{ID: emsTG, Home: countySystem, Media: MediaUnprotected},
		{ID: policeTG, Home: citySystem, Media: MediaUnprotected},
	} {
		mustNoErr(t, r.DefineGroup(g))
	}
	return r, c
}

func threeWayPatch(t *testing.T, r *Registry, lifetime time.Duration) Patch {
	t.Helper()
	p, err := r.CreatePatch(PatchSpec{
		ID:             "incident-114",
		TemporaryGroup: patchTG,
		Owner:          commander,
		Controller:     countySystem,
		Groups:         []mcxid.MCServiceGroupID{fireTG, emsTG, policeTG},
		Lifetime:       lifetime,
	})
	if err != nil {
		t.Fatalf("CreatePatch: %v", err)
	}
	return p
}

// TestPatchDeliversToEveryMemberExactlyOnce drives the patch the way a
// naive relay would: take everything the patch says to deliver to, and
// feed each of those groups straight back in as a new origin. A
// hop-by-hop fan-out would run forever and deliver each group many
// copies, including one back to the origin. The transmission identifier
// makes the second and later calls empty, so the relay terminates and
// the delivery counts prove it.
func TestPatchDeliversToEveryMemberExactlyOnce(t *testing.T) {
	r, _ := patchRegistry(t)
	p := threeWayPatch(t, r, time.Hour)

	const tx = TransmissionID("ssrc-0x51ab-seq-7712")
	delivered := map[mcxid.MCServiceGroupID]int{}
	calls := 0
	queue := []mcxid.MCServiceGroupID{fireTG}

	for len(queue) > 0 {
		if calls > 64 {
			t.Fatalf("relay did not terminate: %d Deliver calls, counts %v", calls, delivered)
		}
		origin := queue[0]
		queue = queue[1:]
		calls++
		out, err := r.Deliver(tx, origin)
		if err != nil {
			t.Fatalf("Deliver(%s): %v", origin, err)
		}
		for _, g := range out {
			if g == origin {
				t.Fatalf("Deliver(%s) returned its own origin", origin)
			}
			delivered[g]++
			queue = append(queue, g)
		}
	}

	if delivered[fireTG] != 0 {
		t.Fatalf("the origin group received %d copies; a patch must not re-inject traffic into the group it came from",
			delivered[fireTG])
	}
	for _, g := range []mcxid.MCServiceGroupID{emsTG, policeTG, p.TemporaryGroup} {
		if delivered[g] != 1 {
			t.Fatalf("group %s received %d copies, want exactly 1 (all counts: %v)", g, delivered[g], delivered)
		}
	}
	if len(delivered) != 3 {
		t.Fatalf("delivered to %d groups, want 3: %v", len(delivered), delivered)
	}

	// A second, genuinely different transmission fans out again: the
	// suppression is per transmission, not a one-shot patch.
	out, err := r.Deliver("ssrc-0x51ab-seq-7713", emsTG)
	if err != nil {
		t.Fatalf("Deliver(second transmission): %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("second transmission delivered to %d groups, want 3: %v", len(out), out)
	}

	// Traffic originating on the temporary group itself reaches every
	// member group and nothing else.
	out, err = r.Deliver("dispatch-console-1", p.TemporaryGroup)
	if err != nil {
		t.Fatalf("Deliver(from the temporary group): %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("from the temporary group: delivered to %v, want the three member groups", out)
	}
	for _, g := range out {
		if g == p.TemporaryGroup {
			t.Fatal("delivery from the temporary group included the temporary group")
		}
	}
}

// TestPatchesCannotFormACycle is the other half of loop prevention: the
// data cannot be arranged into two patches sharing a group, so there is
// no cycle for a transmission to travel around even across patches.
func TestPatchesCannotFormACycle(t *testing.T) {
	r, _ := patchRegistry(t)
	threeWayPatch(t, r, time.Hour)
	mustNoErr(t, r.DefineGroup(Group{
		ID: "sip:tg.county.public-works@county.example", Home: countySystem, Media: MediaUnprotected,
	}))

	// A second patch reusing a group of the first.
	_, err := r.CreatePatch(PatchSpec{
		ID: "incident-115", TemporaryGroup: patchTG2, Owner: deputy, Controller: countySystem,
		Groups:   []mcxid.MCServiceGroupID{emsTG, "sip:tg.county.public-works@county.example"},
		Lifetime: time.Hour,
	})
	requireReason(t, err, ReasonPatchGroupAlreadyPatched)

	// A second patch built on the first patch's temporary group, which
	// is the nesting case TS 23.280 clause 10.2.4.4 forbids separately.
	_, err = r.CreatePatch(PatchSpec{
		ID: "incident-115", TemporaryGroup: patchTG2, Owner: deputy, Controller: countySystem,
		Groups:   []mcxid.MCServiceGroupID{patchTG, "sip:tg.county.public-works@county.example"},
		Lifetime: time.Hour,
	})
	requireReason(t, err, ReasonPatchGroupIsTemporary)
}

// TestPatchExpiresAtItsStatedLifetime pins the lifetime to the second:
// the patch delivers right up to its expiry instant and refuses from it.
func TestPatchExpiresAtItsStatedLifetime(t *testing.T) {
	r, c := patchRegistry(t)
	p := threeWayPatch(t, r, 30*time.Minute)
	if got, want := p.Expires, epoch.Add(30*time.Minute); !got.Equal(want) {
		t.Fatalf("Expires = %v, want %v", got, want)
	}

	c.advance(30*time.Minute - time.Second)
	if _, err := r.Deliver("tx-before", fireTG); err != nil {
		t.Fatalf("Deliver one second before expiry: %v", err)
	}
	if _, err := r.LivePatch("incident-114"); err != nil {
		t.Fatalf("LivePatch one second before expiry: %v", err)
	}

	c.advance(time.Second)
	_, err := r.Deliver("tx-at", fireTG)
	requireReason(t, err, ReasonPatchExpired)
	_, err = r.LivePatch("incident-114")
	requireReason(t, err, ReasonPatchExpired)

	// Expire releases the member groups, and reports what it tore down
	// so the caller can send the teardown notifications.
	expired := r.Expire()
	if len(expired) != 1 || expired[0].ID != "incident-114" {
		t.Fatalf("Expire returned %+v, want the one expired patch", expired)
	}
	if _, err := r.PatchOf(fireTG); !errors.Is(err, ReasonGroupNotInPatch) {
		t.Fatalf("member group still held after Expire: %v", err)
	}
	// And the groups can be patched again, which is the operational
	// point of a lifetime.
	if _, err := r.CreatePatch(PatchSpec{
		ID: "incident-115", TemporaryGroup: patchTG2, Owner: deputy, Controller: countySystem,
		Groups: []mcxid.MCServiceGroupID{fireTG, emsTG}, Lifetime: time.Hour,
	}); err != nil {
		t.Fatalf("CreatePatch after expiry: %v", err)
	}
}

func TestCreatePatchRefusals(t *testing.T) {
	good := PatchSpec{
		ID: "incident-114", TemporaryGroup: patchTG, Owner: commander, Controller: countySystem,
		Groups: []mcxid.MCServiceGroupID{fireTG, emsTG}, Lifetime: time.Hour,
	}
	cases := []struct {
		name string
		// mutate turns the good spec into the case under test.
		mutate func(*PatchSpec)
		// prepare runs before CreatePatch.
		prepare func(t *testing.T, r *Registry)
		// crossSystem builds the registry with cross-system patches
		// disallowed.
		crossSystemDisallowed bool
		want                  Reason
	}{
		{
			name:   "no patch identifier",
			mutate: func(s *PatchSpec) { s.ID = "" },
			want:   ReasonNotConfigured,
		},
		{
			name:   "temporary group identity is not a URI",
			mutate: func(s *PatchSpec) { s.TemporaryGroup = "patch114" },
			want:   ReasonInvalidIdentity,
		},
		{
			name:   "no owner",
			mutate: func(s *PatchSpec) { s.Owner = "" },
			want:   ReasonPatchOwnerMissing,
		},
		{
			name:   "owner identity is not a URI",
			mutate: func(s *PatchSpec) { s.Owner = "ic114" },
			want:   ReasonInvalidIdentity,
		},
		{
			name:   "controller identity is not a URI",
			mutate: func(s *PatchSpec) { s.Controller = "county" },
			want:   ReasonInvalidIdentity,
		},
		{
			name:   "no lifetime",
			mutate: func(s *PatchSpec) { s.Lifetime = 0 },
			want:   ReasonPatchLifetimeMissing,
		},
		{
			name:   "negative lifetime",
			mutate: func(s *PatchSpec) { s.Lifetime = -time.Minute },
			want:   ReasonPatchLifetimeMissing,
		},
		{
			name:   "only one group",
			mutate: func(s *PatchSpec) { s.Groups = []mcxid.MCServiceGroupID{fireTG} },
			want:   ReasonPatchTooFewGroups,
		},
		{
			name:   "the same group twice",
			mutate: func(s *PatchSpec) { s.Groups = []mcxid.MCServiceGroupID{fireTG, fireTG} },
			want:   ReasonPatchDuplicateGroup,
		},
		{
			name:   "the temporary group is also a member group",
			mutate: func(s *PatchSpec) { s.Groups = []mcxid.MCServiceGroupID{fireTG, patchTG} },
			want:   ReasonPatchDuplicateGroup,
		},
		{
			name:   "a member group is not defined",
			mutate: func(s *PatchSpec) { s.Groups = []mcxid.MCServiceGroupID{fireTG, "sip:tg.ghost@county.example"} },
			want:   ReasonGroupUnknown,
		},
		{
			name:   "the temporary group is an existing group",
			mutate: func(s *PatchSpec) { s.TemporaryGroup = policeTG },
			want:   ReasonGroupAlreadyDefined,
		},
		{
			name:   "the controller is the home of no member group",
			mutate: func(s *PatchSpec) { s.Controller = citySystem },
			want:   ReasonPatchControllerNotEligible,
		},
		{
			name:                  "cross-system patch where the policy disallows it",
			mutate:                func(s *PatchSpec) { s.Groups = []mcxid.MCServiceGroupID{fireTG, policeTG} },
			crossSystemDisallowed: true,
			want:                  ReasonPatchCrossSystemNotAllowed,
		},
		{
			name: "patch identifier already in use",
			prepare: func(t *testing.T, r *Registry) {
				if _, err := r.CreatePatch(PatchSpec{
					ID: "incident-114", TemporaryGroup: patchTG2, Owner: commander, Controller: countySystem,
					Groups: []mcxid.MCServiceGroupID{fireTG, policeTG}, Lifetime: time.Hour,
				}); err != nil {
					t.Fatalf("CreatePatch(setup): %v", err)
				}
			},
			mutate: func(s *PatchSpec) { s.Groups = []mcxid.MCServiceGroupID{emsTG, policeTG} },
			want:   ReasonPatchAlreadyExists,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var r *Registry
			if tc.crossSystemDisallowed {
				c := &clock{t: epoch}
				var err error
				r, err = New(Config{
					SystemID: countySystem, SecurityDomain: countyKMS, MaxAffiliations: 4,
					CrossSystemPatch: CrossSystemPatchDisallowed, TransmissionRetention: time.Minute,
					Now: c.now,
				})
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				declareAndEstablish(t, r, cityPartner(MigrationNone), cityKMS)
				for _, g := range []Group{
					{ID: fireTG, Home: countySystem, Media: MediaUnprotected},
					{ID: emsTG, Home: countySystem, Media: MediaUnprotected},
					{ID: policeTG, Home: citySystem, Media: MediaUnprotected},
				} {
					mustNoErr(t, r.DefineGroup(g))
				}
			} else {
				r, _ = patchRegistry(t)
			}
			if tc.prepare != nil {
				tc.prepare(t, r)
			}
			spec := good
			spec.Groups = append([]mcxid.MCServiceGroupID(nil), good.Groups...)
			tc.mutate(&spec)
			_, err := r.CreatePatch(spec)
			requireReason(t, err, tc.want)
		})
	}
}

func TestTearDownIsTheOwnersAlone(t *testing.T) {
	r, _ := patchRegistry(t)
	threeWayPatch(t, r, time.Hour)

	requireReason(t, r.TearDown("incident-114", deputy), ReasonNotPatchOwner)
	requireReason(t, r.TearDown("incident-999", commander), ReasonPatchUnknown)

	mustNoErr(t, r.TearDown("incident-114", commander))
	if _, err := r.PatchOf(fireTG); !errors.Is(err, ReasonGroupNotInPatch) {
		t.Fatalf("group still patched after teardown: %v", err)
	}
	// The transmission records of a torn-down patch go with it, so a
	// group patched again is not silenced by an old transmission id.
	if _, err := r.CreatePatch(PatchSpec{
		ID: "incident-115", TemporaryGroup: patchTG2, Owner: deputy, Controller: countySystem,
		Groups: []mcxid.MCServiceGroupID{fireTG, emsTG}, Lifetime: time.Hour,
	}); err != nil {
		t.Fatalf("CreatePatch after teardown: %v", err)
	}
}

func TestDeliverRefusals(t *testing.T) {
	r, _ := patchRegistry(t)
	threeWayPatch(t, r, time.Hour)

	_, err := r.Deliver("", fireTG)
	requireReason(t, err, ReasonTransmissionIDMissing)

	mustNoErr(t, r.DefineGroup(Group{
		ID: "sip:tg.county.unpatched@county.example", Home: countySystem, Media: MediaUnprotected,
	}))
	_, err = r.Deliver("tx-1", "sip:tg.county.unpatched@county.example")
	requireReason(t, err, ReasonGroupNotInPatch)
}

// TestTransmissionRetentionIsBounded shows the loop-suppression records
// do not accumulate without limit: past the configured retention a
// transmission identifier is forgotten. The window is a stated
// configuration value, so a caller can size it against its own longest
// transmission rather than discover the behaviour.
func TestTransmissionRetentionIsBounded(t *testing.T) {
	r, c := patchRegistry(t)
	threeWayPatch(t, r, 4*time.Hour)

	if _, err := r.Deliver("tx-long", fireTG); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	out, err := r.Deliver("tx-long", emsTG)
	if err != nil {
		t.Fatalf("Deliver(repeat): %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("repeat within the retention window fanned out to %v", out)
	}

	c.advance(31 * time.Second) // retention is 30s in newRegistry
	out, err = r.Deliver("tx-long", emsTG)
	if err != nil {
		t.Fatalf("Deliver(after retention): %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("after the retention window the identifier should be forgotten; got %v", out)
	}
}
