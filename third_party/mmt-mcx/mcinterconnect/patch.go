// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"sort"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// PatchID identifies one patch within this registry. It is supplied by
// the caller: this package generates no identifiers, because an
// identifier it invented would not match the one the dispatch record,
// the incident log and the partner system already use.
type PatchID string

// TransmissionID identifies one transmission entering a patch — a
// talk spurt, an SDS message, a video burst. It too is the caller's:
// the media plane already has an identifier for the thing being
// delivered (an RTP synchronisation source and sequence, an MCData
// message identity, a floor request), and reusing it is what makes the
// fan-out below idempotent.
type TransmissionID string

// Patch joins two or more MC service groups so that a transmission on
// any of them reaches all of them.
//
// "Patch" is the public-safety word for it. The 3GPP construct is group
// regroup: TS 23.280 clause 10.2.4 forms a temporary group from a set of
// existing groups, clause 10.2.4.1 within one MC system and clause
// 10.2.4.2 across several. This type is that temporary group plus two
// things the operational practice of mutual aid requires and TS 23.280
// does not state — a named owner and a stated lifetime.
type Patch struct {
	ID PatchID
	// TemporaryGroup is the MC service group identity of the regrouped
	// group itself (TS 23.280 clause 10.2.4.1). It is a group in its own
	// right: users may transmit on it, and it receives everything the
	// member groups carry.
	TemporaryGroup mcxid.MCServiceGroupID
	// Owner is the MC service user who created the patch and is the only
	// one who may tear it down. TS 23.280 clause 10.2.2.5 has a group
	// regroup teardown request without saying whose it is; naming an
	// owner is this package's rule, taken from the practice that a
	// mutual-aid patch belongs to the incident commander who made it.
	Owner mcxid.MCServiceID
	// Controller is the MC system whose MC service server holds the
	// controlling role for the temporary group (TS 23.280 clause
	// 10.2.4.4; clause 5.2.10.5 puts the controlling function for a
	// group with the group's home MC system).
	Controller mcxid.MCSystemID
	// Groups are the member groups, in identity order.
	Groups  []mcxid.MCServiceGroupID
	Created time.Time
	// Expires is when the patch stops delivering. There is no
	// indefinite patch: see PatchSpec.Lifetime.
	Expires time.Time
}

// PatchSpec asks for a patch. Every field is required.
type PatchSpec struct {
	ID             PatchID
	TemporaryGroup mcxid.MCServiceGroupID
	Owner          mcxid.MCServiceID
	Controller     mcxid.MCSystemID
	Groups         []mcxid.MCServiceGroupID
	// Lifetime is how long the patch delivers for. It must be stated and
	// positive. A patch with no lifetime outlives the incident that
	// justified it and keeps two agencies cross-connected after everyone
	// who knew about it has gone off shift; refusing to create one is
	// cheaper than discovering it later.
	Lifetime time.Duration
}

type patchState struct {
	Patch
	members map[mcxid.MCServiceGroupID]bool
}

// transmission is the record that makes fan-out idempotent.
type transmission struct {
	patch PatchID
	at    time.Time
}

// CreatePatch forms a patch. The eligibility rules are those of
// TS 23.280 clause 10.2.4.4, which exist, in the words of that clause,
// "to prevent routing issues and complexity related to group
// regrouping": no member group may already be regrouped, and no member
// group may itself be a temporary group. Those two rules are what make
// a delivery cycle impossible to build, because they keep the patch
// membership relation a forest of depth one rather than a graph.
func (r *Registry) CreatePatch(spec PatchSpec) (Patch, error) {
	if spec.ID == "" {
		return Patch{}, refuse(ReasonNotConfigured, "operational practice",
			"PatchSpec.ID: a patch identifier must be supplied")
	}
	if err := spec.TemporaryGroup.Validate(); err != nil {
		return Patch{}, refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.3",
			"patch %q: temporary group identity: %v", spec.ID, err)
	}
	if spec.Owner == "" {
		return Patch{}, refuse(ReasonPatchOwnerMissing, "operational practice",
			"patch %q: no owner stated; a patch nobody owns is a patch nobody can tear down", spec.ID)
	}
	if err := spec.Owner.Validate(); err != nil {
		return Patch{}, refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.2",
			"patch %q: owner identity: %v", spec.ID, err)
	}
	if err := spec.Controller.Validate(); err != nil {
		return Patch{}, refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.4",
			"patch %q: controlling MC system identity: %v", spec.ID, err)
	}
	if spec.Lifetime <= 0 {
		return Patch{}, refuse(ReasonPatchLifetimeMissing, "operational practice",
			"patch %q: no lifetime stated", spec.ID)
	}
	if len(spec.Groups) < 2 {
		return Patch{}, refuse(ReasonPatchTooFewGroups, "TS 23.280 clause 10.2.4",
			"patch %q names %d group(s); a patch joins two or more", spec.ID, len(spec.Groups))
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.patches[spec.ID]; ok {
		return Patch{}, refuse(ReasonPatchAlreadyExists, "operational practice",
			"patch %q already exists", spec.ID)
	}
	if _, ok := r.groups[spec.TemporaryGroup]; ok {
		return Patch{}, refuse(ReasonGroupAlreadyDefined, "TS 23.280 clause 10.2.4.1",
			"patch %q: %q is already a defined MC service group, so it cannot be this patch's temporary group",
			spec.ID, spec.TemporaryGroup)
	}
	if pid, ok := r.groupPatch[spec.TemporaryGroup]; ok {
		return Patch{}, refuse(ReasonPatchGroupAlreadyPatched, "TS 23.280 clause 10.2.4.4",
			"patch %q: %q is already in live patch %q", spec.ID, spec.TemporaryGroup, pid)
	}

	seen := map[mcxid.MCServiceGroupID]bool{}
	homes := map[mcxid.MCSystemID]bool{}
	for _, gid := range spec.Groups {
		if gid == spec.TemporaryGroup {
			return Patch{}, refuse(ReasonPatchDuplicateGroup, "TS 23.280 clause 10.2.4.4",
				"patch %q: the temporary group %q cannot also be one of its own member groups", spec.ID, gid)
		}
		if seen[gid] {
			return Patch{}, refuse(ReasonPatchDuplicateGroup, "operational practice",
				"patch %q names group %q twice", spec.ID, gid)
		}
		seen[gid] = true

		// The two clause 10.2.4.4 exclusions are checked before the group
		// is looked up, because a patch's temporary group is a real group
		// to its users but is not a defined group in this registry:
		// reporting it as unknown would hide the reason it is refused.
		if pid, patched := r.groupPatch[gid]; patched {
			// TS 23.280 clause 10.2.4.4 distinguishes the two cases, and
			// so does the refusal: a group that is itself a patch's
			// temporary group is a different mistake from a group that
			// is merely a member of one.
			if r.patches[pid].TemporaryGroup == gid {
				return Patch{}, refuse(ReasonPatchGroupIsTemporary, "TS 23.280 clause 10.2.4.4",
					"patch %q: group %q is the temporary group of patch %q and may not itself be regrouped",
					spec.ID, gid, pid)
			}
			return Patch{}, refuse(ReasonPatchGroupAlreadyPatched, "TS 23.280 clause 10.2.4.4",
				"patch %q: group %q is already regrouped into patch %q", spec.ID, gid, pid)
		}
		g, ok := r.groups[gid]
		if !ok {
			return Patch{}, refuse(ReasonGroupUnknown, "TS 23.280 clause 8.1.3",
				"patch %q: MC service group %q is not defined in this registry", spec.ID, gid)
		}
		if g.home != r.cfg.SystemID {
			if _, err := r.establishedPartner(g.home); err != nil {
				return Patch{}, err
			}
		}
		homes[g.home] = true
	}

	// TS 23.280 clause 10.2.4.4 makes a temporary group spanning MC
	// systems conditional on the policy of the MC system. The clause
	// separates "groups from other MC systems" from "groups with members
	// spanning multiple MC systems"; this package models the controlling
	// function at MC-system granularity rather than per MC service
	// server, so the two collapse into the single test below. A
	// deployment that needs the finer distinction does not have it here.
	if len(homes) > 1 && r.cfg.CrossSystemPatch != CrossSystemPatchAllowed {
		return Patch{}, refuse(ReasonPatchCrossSystemNotAllowed, "TS 23.280 clause 10.2.4.4",
			"patch %q spans %d MC systems and the policy of %q is %q",
			spec.ID, len(homes), r.cfg.SystemID, r.cfg.CrossSystemPatch)
	}
	if !homes[spec.Controller] {
		return Patch{}, refuse(ReasonPatchControllerNotEligible, "TS 23.280 clauses 10.2.4.4 and 5.2.10.5",
			"patch %q: MC system %q is not the home of any of its member groups, so it holds the controlling role for none of them",
			spec.ID, spec.Controller)
	}

	groups := append([]mcxid.MCServiceGroupID(nil), spec.Groups...)
	sort.Slice(groups, func(i, j int) bool { return groups[i] < groups[j] })
	now := r.now()
	p := &patchState{
		Patch: Patch{
			ID:             spec.ID,
			TemporaryGroup: spec.TemporaryGroup,
			Owner:          spec.Owner,
			Controller:     spec.Controller,
			Groups:         groups,
			Created:        now,
			Expires:        now.Add(spec.Lifetime),
		},
		members: seen,
	}
	r.patches[spec.ID] = p
	for gid := range seen {
		r.groupPatch[gid] = spec.ID
	}
	r.groupPatch[spec.TemporaryGroup] = spec.ID
	return p.Patch, nil
}

// Deliver returns the groups a transmission entering the patch on
// origin must be delivered to: every other member group, plus the
// temporary group itself, in identity order. The origin is never in the
// result.
//
// The transmission identifier is what prevents loops. A patch remembers
// that it has already fanned a transmission out, so a relay that feeds
// each delivered group back in — which is exactly what a naive
// implementation of "traffic on any of them reaches all of them" does —
// gets an empty set on every call after the first, for any origin, and
// the relay terminates. Loop prevention is therefore a property of this
// data structure and not of the caller's discipline: there is no
// sequence of Deliver calls, in any order, that delivers one
// transmission to one group twice or delivers it back to its origin.
//
// Two structural rules stand behind it, both from TS 23.280 clause
// 10.2.4.4: a group belongs to at most one live patch, so no group can
// bridge two patches into a cycle, and a patch's temporary group cannot
// be a member group of another patch, so patches cannot nest.
//
// Nothing is transmitted. The caller carries the media.
func (r *Registry) Deliver(tx TransmissionID, origin mcxid.MCServiceGroupID) ([]mcxid.MCServiceGroupID, error) {
	if tx == "" {
		return nil, refuse(ReasonTransmissionIDMissing, "operational practice",
			"Deliver: no transmission identifier supplied, so a repeat delivery could not be told from a new one")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.pruneTransmissions(now)

	pid, ok := r.groupPatch[origin]
	if !ok {
		return nil, refuse(ReasonGroupNotInPatch, "TS 23.280 clause 10.2.4",
			"group %q is not a member of any live patch", origin)
	}
	p := r.patches[pid]
	if !now.Before(p.Expires) {
		return nil, refuse(ReasonPatchExpired, "operational practice",
			"patch %q expired at %s", pid, p.Expires.Format(time.RFC3339))
	}
	if _, already := r.transmitted[tx]; already {
		return []mcxid.MCServiceGroupID{}, nil
	}
	r.transmitted[tx] = transmission{patch: pid, at: now}

	out := make([]mcxid.MCServiceGroupID, 0, len(p.members))
	for gid := range p.members {
		if gid != origin {
			out = append(out, gid)
		}
	}
	if p.TemporaryGroup != origin {
		out = append(out, p.TemporaryGroup)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// TearDown ends a patch (TS 23.280 clause 10.2.4.2a, group regroup
// teardown). Only the owner may: see Patch.Owner for why this package
// insists on one.
func (r *Registry) TearDown(id PatchID, by mcxid.MCServiceID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.patches[id]
	if !ok {
		return refuse(ReasonPatchUnknown, "TS 23.280 clause 10.2.4.2a",
			"patch %q does not exist", id)
	}
	if p.Owner != by {
		return refuse(ReasonNotPatchOwner, "operational practice",
			"patch %q is owned by %q; %q may not tear it down", id, p.Owner, by)
	}
	r.removePatch(id)
	return nil
}

// Expire removes every patch whose lifetime has run out and returns
// them in identity order, so that the caller can send the teardown
// notifications of TS 23.280 clause 10.2.2.9. The member groups are
// released and may be patched again.
func (r *Registry) Expire() []Patch {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.pruneTransmissions(now)
	expired := []Patch{}
	for id, p := range r.patches {
		if !now.Before(p.Expires) {
			expired = append(expired, p.Patch)
			r.removePatch(id)
		}
	}
	sort.Slice(expired, func(i, j int) bool { return expired[i].ID < expired[j].ID })
	return expired
}

// LivePatch returns a patch that has not been torn down. A patch past
// its lifetime is reported as expired rather than returned, because a
// caller that reads it and acts on it is bridging two agencies on a
// patch that should have ended.
func (r *Registry) LivePatch(id PatchID) (Patch, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.patches[id]
	if !ok {
		return Patch{}, refuse(ReasonPatchUnknown, "TS 23.280 clause 10.2.4",
			"patch %q does not exist", id)
	}
	if !r.now().Before(p.Expires) {
		return Patch{}, refuse(ReasonPatchExpired, "operational practice",
			"patch %q expired at %s", id, p.Expires.Format(time.RFC3339))
	}
	return p.Patch, nil
}

// PatchOf returns the patch a group is currently in.
func (r *Registry) PatchOf(group mcxid.MCServiceGroupID) (PatchID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	pid, ok := r.groupPatch[group]
	if !ok {
		return "", refuse(ReasonGroupNotInPatch, "TS 23.280 clause 10.2.4",
			"group %q is not a member of any live patch", group)
	}
	return pid, nil
}

// Patches lists the patches held, expired or not, in identity order.
func (r *Registry) Patches() []PatchID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PatchID, 0, len(r.patches))
	for id := range r.patches {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// removePatch deletes a patch and releases its groups. Caller holds the
// lock.
func (r *Registry) removePatch(id PatchID) {
	p, ok := r.patches[id]
	if !ok {
		return
	}
	for gid := range p.members {
		if r.groupPatch[gid] == id {
			delete(r.groupPatch, gid)
		}
	}
	if r.groupPatch[p.TemporaryGroup] == id {
		delete(r.groupPatch, p.TemporaryGroup)
	}
	delete(r.patches, id)
	for tx, t := range r.transmitted {
		if t.patch == id {
			delete(r.transmitted, tx)
		}
	}
}

// pruneTransmissions drops loop-suppression records older than the
// configured retention. Caller holds the lock.
func (r *Registry) pruneTransmissions(now time.Time) {
	cutoff := now.Add(-r.cfg.TransmissionRetention)
	for tx, t := range r.transmitted {
		if t.at.Before(cutoff) {
			delete(r.transmitted, tx)
		}
	}
}
