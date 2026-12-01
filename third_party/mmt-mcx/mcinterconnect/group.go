// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import (
	"sort"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// MediaProtection says whether a group's media is protected by a GMK.
// It mirrors the <protect-media> element of the group document
// (TS 24.481 clause 7.2; mcgms.Group.ProtectMedia carries the same
// fact). It is a stated value rather than a bool because the
// consequence of getting it wrong differs by direction: an unprotected
// group wrongly marked protected refuses to share, and a protected
// group wrongly left unmarked shares without the GMK ever crossing.
type MediaProtection string

const (
	// MediaProtected: the group has a GMK, so TS 33.180 clause 11.1.2.2
	// applies before any partner system can key its own members.
	MediaProtected MediaProtection = "protected"
	// MediaUnprotected: the group has no GMK.
	MediaUnprotected MediaProtection = "unprotected"
)

// Group is an MC service group as this MC system knows it.
type Group struct {
	// ID is the MC service group identity (TS 23.280 clause 8.1.3).
	ID mcxid.MCServiceGroupID
	// Home is the MC system the group is defined in — its "group home
	// MC system" in the words of TS 23.280 clause 5.2.10.5, the
	// "primary MC system of the MC service group" in clause 10.2.7.
	// That system is authoritative for the group's membership and its
	// keying, and provides the controlling function for its calls.
	Home mcxid.MCSystemID
	// Members is the membership the home system holds. It is
	// meaningful only when Home is this system: for a group homed
	// elsewhere this registry holds whatever the home chose to share,
	// which under clause 10.2.7.1 may be nothing.
	Members []mcxid.MCServiceID
	// Media says whether the group is GMK-protected.
	Media MediaProtection
	// Disabled is the group policy check of TS 23.280 clause 10.8.3.2.2
	// step 5: a disabled group accepts no affiliation.
	Disabled bool
}

// Affiliation is one user's affiliation to a group, with the MC system
// that user is receiving service from. TS 23.280 clause 10.8.3.2.2
// stores this at the MC service server of the system where the group is
// defined (step 6) as well as at the user's own (step 8); this registry
// holds the copy belonging to whichever role it is playing.
type Affiliation struct {
	User mcxid.MCServiceID
	// ServingSystem is the MC system providing service to the user. For
	// a partner-system user affiliating to a group homed here, this is
	// the partner.
	ServingSystem mcxid.MCSystemID
	Group         mcxid.MCServiceGroupID
	Since         time.Time
}

// Share is one group made available to one partner MC system under
// TS 23.280 clause 10.2.7.
type Share struct {
	Group   mcxid.MCServiceGroupID
	Partner mcxid.MCSystemID
	// MembersExposed records whether the home system included the
	// member list in the configuration it provided. TS 23.280 clause
	// 10.2.7.1 explicitly allows the home to withhold it ("the list of
	// members of the group within the primary MC system or within other
	// partner MC systems might not be exposed to that partner system").
	// Withholding it does not move authority: the home still decides
	// who may affiliate.
	MembersExposed bool
	// GMKTransferred records that the GMK has been transferred from the
	// home group management server to the partner's group management
	// server (TS 33.180 clause 11.1.2.2). This package records the fact;
	// it does not perform the transfer.
	GMKTransferred bool
	Shared         time.Time
}

// ShareSpec asks for a group to be shared with a partner MC system.
type ShareSpec struct {
	Group   mcxid.MCServiceGroupID
	Partner mcxid.MCSystemID
	// ExposeMembers chooses whether the member list crosses the
	// boundary (TS 23.280 clause 10.2.7.1).
	ExposeMembers bool
}

// AffiliationRequest is an MC service group affiliation request as it
// reaches the MC service server of the system where the group is
// defined (TS 23.280 clause 10.8.3.2.2 step 3).
type AffiliationRequest struct {
	User mcxid.MCServiceID
	// ServingSystem is the MC system the user is receiving service
	// from, which for the case this package exists for is a partner.
	ServingSystem mcxid.MCSystemID
	Group         mcxid.MCServiceGroupID
}

type groupState struct {
	id         mcxid.MCServiceGroupID
	home       mcxid.MCSystemID
	media      MediaProtection
	disabled   bool
	members    map[mcxid.MCServiceID]bool
	shares     map[mcxid.MCSystemID]*Share
	affiliated map[mcxid.MCServiceID]Affiliation
}

// DefineGroup records a group and which MC system is its home. A group
// homed in another MC system may be recorded so that this system knows
// where its authority lies; that home must be an established partner,
// because a group homed in a system this one has not established is a
// group nobody here can reach.
func (r *Registry) DefineGroup(g Group) error {
	if err := g.ID.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.3",
			"MC service group identity: %v", err)
	}
	if err := g.Home.Validate(); err != nil {
		return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.4",
			"group %q: home MC system identity: %v", g.ID, err)
	}
	switch g.Media {
	case MediaProtected, MediaUnprotected:
	default:
		return refuse(ReasonNotConfigured, "TS 24.481 clause 7.2",
			"group %q: media protection must be stated as %q or %q, got %q",
			g.ID, MediaProtected, MediaUnprotected, g.Media)
	}
	for _, m := range g.Members {
		if err := m.Validate(); err != nil {
			return refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.2",
				"group %q: member identity: %v", g.ID, err)
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.groups[g.ID]; ok {
		return refuse(ReasonGroupAlreadyDefined, "operational practice",
			"group %q is already defined in this registry", g.ID)
	}
	if g.Home != r.cfg.SystemID {
		if _, err := r.establishedPartner(g.Home); err != nil {
			return err
		}
	}
	st := &groupState{
		id:         g.ID,
		home:       g.Home,
		media:      g.Media,
		disabled:   g.Disabled,
		members:    map[mcxid.MCServiceID]bool{},
		shares:     map[mcxid.MCSystemID]*Share{},
		affiliated: map[mcxid.MCServiceID]Affiliation{},
	}
	for _, m := range g.Members {
		st.members[m] = true
	}
	r.groups[g.ID] = st
	return nil
}

// SetMembers replaces the group's membership. Only the group's home MC
// system may do this: TS 23.280 clause 10.2.7.1 makes the group
// management server in the primary MC system of the group the source of
// the configuration, and clause 10.2.6 puts every membership change at
// that server. A partner system holds a copy, not the record.
//
// Users who were affiliated and are no longer members lose the
// affiliation, and are returned so the caller can send the
// de-affiliation notification of clause 10.8.2.13. This is the
// mechanism by which the home's authority is actually felt: a partner
// system cannot keep a user affiliated to a group the home has removed
// them from.
func (r *Registry) SetMembers(id mcxid.MCServiceGroupID, members []mcxid.MCServiceID) ([]Affiliation, error) {
	for _, m := range members {
		if err := m.Validate(); err != nil {
			return nil, refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.2",
				"group %q: member identity: %v", id, err)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	g, err := r.homedGroup(id)
	if err != nil {
		return nil, err
	}
	g.members = map[mcxid.MCServiceID]bool{}
	for _, m := range members {
		g.members[m] = true
	}
	dropped := []Affiliation{}
	for user, aff := range g.affiliated {
		if !g.members[user] {
			dropped = append(dropped, aff)
			delete(g.affiliated, user)
		}
	}
	sort.Slice(dropped, func(i, j int) bool { return dropped[i].User < dropped[j].User })
	return dropped, nil
}

// SetGroupDisabled sets the group policy flag that TS 23.280 clause
// 10.8.3.2.2 step 5 checks. Only the home may set it, for the same
// reason as SetMembers.
func (r *Registry) SetGroupDisabled(id mcxid.MCServiceGroupID, disabled bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	g, err := r.homedGroup(id)
	if err != nil {
		return err
	}
	g.disabled = disabled
	return nil
}

// GroupHome returns the MC system authoritative for the group's
// membership, keying and controlling function (TS 23.280 clauses
// 5.2.10.5 and 10.2.7.1).
func (r *Registry) GroupHome(id mcxid.MCServiceGroupID) (mcxid.MCSystemID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	g, ok := r.groups[id]
	if !ok {
		return "", refuse(ReasonGroupUnknown, "TS 23.280 clause 8.1.3",
			"MC service group %q is not defined in this registry", id)
	}
	return g.home, nil
}

// Members returns the membership this registry holds for the group, in
// identity order. For a group homed in a partner system this is only
// what that partner chose to share, which clause 10.2.7.1 permits to be
// nothing; it is never a substitute for asking the home.
func (r *Registry) Members(id mcxid.MCServiceGroupID) ([]mcxid.MCServiceID, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	g, ok := r.groups[id]
	if !ok {
		return nil, refuse(ReasonGroupUnknown, "TS 23.280 clause 8.1.3",
			"MC service group %q is not defined in this registry", id)
	}
	out := make([]mcxid.MCServiceID, 0, len(g.members))
	for m := range g.members {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// ShareGroup makes a group defined here available to users of a partner
// MC system (TS 23.280 clause 10.2.7.2: the group management server in
// the primary MC system of the group provides the group configuration
// to the group management server in the partner MC system). Only the
// home may share, and only with an established partner.
//
// Sharing does not transfer the GMK. For a media-protected group the
// separate step of TS 33.180 clause 11.1.2.2 is still needed, recorded
// with RecordGMKTransfer.
func (r *Registry) ShareGroup(spec ShareSpec) (Share, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	g, err := r.homedGroup(spec.Group)
	if err != nil {
		return Share{}, err
	}
	if _, err := r.establishedPartner(spec.Partner); err != nil {
		return Share{}, err
	}
	s := &Share{
		Group:          spec.Group,
		Partner:        spec.Partner,
		MembersExposed: spec.ExposeMembers,
		Shared:         r.now(),
	}
	g.shares[spec.Partner] = s
	return *s, nil
}

// RecordGMKTransfer records that the GMK of a media-protected group has
// been transferred from this system's group management server to the
// partner's (TS 33.180 clause 11.1.2.2, where the primary GMS encrypts
// the GMK to the identity of the partner GMS inside a group information
// notify request). This package records the fact and does not perform
// the transfer; see the package doc.
func (r *Registry) RecordGMKTransfer(id mcxid.MCServiceGroupID, partner mcxid.MCSystemID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	g, err := r.homedGroup(id)
	if err != nil {
		return err
	}
	s, ok := g.shares[partner]
	if !ok {
		return refuse(ReasonGroupNotShared, "TS 23.280 clause 10.2.7",
			"group %q has not been shared with partner MC system %q, so there is no partner group management server to key",
			id, partner)
	}
	if g.media != MediaProtected {
		return refuse(ReasonNotConfigured, "TS 24.481 clause 7.2",
			"group %q is %q, so it has no GMK to transfer", id, g.media)
	}
	s.GMKTransferred = true
	return nil
}

// GroupShare returns the share of a group with a partner MC system.
func (r *Registry) GroupShare(id mcxid.MCServiceGroupID, partner mcxid.MCSystemID) (Share, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	g, ok := r.groups[id]
	if !ok {
		return Share{}, refuse(ReasonGroupUnknown, "TS 23.280 clause 8.1.3",
			"MC service group %q is not defined in this registry", id)
	}
	s, ok := g.shares[partner]
	if !ok {
		return Share{}, refuse(ReasonGroupNotShared, "TS 23.280 clause 10.2.7",
			"group %q has not been shared with partner MC system %q", id, partner)
	}
	return *s, nil
}

// Affiliate records the affiliation of a user served by another MC
// system to a group defined here — TS 23.280 clause 10.8.3.2.2 steps 4
// to 7, performed by the MC service server of the system where the
// group is defined. The checks are that clause's, in its order, and the
// membership check is made against the membership this system holds,
// never against anything the requesting system asserts.
func (r *Registry) Affiliate(req AffiliationRequest) (Affiliation, error) {
	if err := req.User.Validate(); err != nil {
		return Affiliation{}, refuse(ReasonInvalidIdentity, "TS 23.280 clause 8.1.2",
			"affiliating user: %v", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	g, err := r.homedGroup(req.Group)
	if err != nil {
		return Affiliation{}, err
	}
	// The requesting system is either this one or an established
	// partner. An unknown system is refused rather than trusted on the
	// strength of having asked.
	if req.ServingSystem != r.cfg.SystemID {
		p, err := r.establishedPartner(req.ServingSystem)
		if err != nil {
			if f, ok := err.(*Fault); ok && f.Reason == ReasonPartnerUnknown {
				return Affiliation{}, refuse(ReasonServingSystemUnknown, "TS 23.280 clause 10.8.3.2.2 step 3",
					"user %q is said to be served by MC system %q, which is not this system and not an established partner",
					req.User, req.ServingSystem)
			}
			return Affiliation{}, err
		}
		s, ok := g.shares[p.ID]
		if !ok {
			return Affiliation{}, refuse(ReasonGroupNotShared, "TS 23.280 clause 10.2.7.1",
				"group %q has not been shared with partner MC system %q, whose users therefore have no group configuration for it",
				req.Group, p.ID)
		}
		// A media-protected group whose GMK has not reached the partner
		// group management server can be affiliated to and then not
		// heard: the partner GMS has nothing to distribute to its own
		// members (TS 33.180 clause 11.1.2.2). Refusing here turns that
		// into a configuration error instead of silence on the talkgroup.
		if g.media == MediaProtected && !s.GMKTransferred {
			return Affiliation{}, refuse(ReasonGMKNotTransferred, "TS 33.180 clause 11.1.2.2",
				"group %q is media-protected and its GMK has not been transferred to the group management server of partner MC system %q",
				req.Group, p.ID)
		}
	}
	if g.disabled {
		return Affiliation{}, refuse(ReasonGroupDisabled, "TS 23.280 clause 10.8.3.2.2 step 5",
			"group %q is disabled by group policy", req.Group)
	}
	if !g.members[req.User] {
		return Affiliation{}, refuse(ReasonNotAMember, "TS 23.280 clause 10.8.3.2.2 steps 2 and 5",
			"user %q is not in the membership held by the group home MC system %q for group %q",
			req.User, g.home, req.Group)
	}
	if _, already := g.affiliated[req.User]; !already {
		if n := r.affiliationCount(req.User); n >= r.cfg.MaxAffiliations {
			return Affiliation{}, refuse(ReasonAffiliationLimit, "TS 23.280 clause 10.8.3.2.2 step 2",
				"user %q is affiliated to %d groups, the configured N2 limit", req.User, n)
		}
	}
	aff := Affiliation{
		User:          req.User,
		ServingSystem: req.ServingSystem,
		Group:         req.Group,
		Since:         r.now(),
	}
	g.affiliated[req.User] = aff
	return aff, nil
}

// Deaffiliate removes an affiliation (TS 23.280 clause 10.8.4).
func (r *Registry) Deaffiliate(user mcxid.MCServiceID, group mcxid.MCServiceGroupID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	g, err := r.homedGroup(group)
	if err != nil {
		return err
	}
	if _, ok := g.affiliated[user]; !ok {
		return refuse(ReasonNotAffiliated, "TS 23.280 clause 10.8.4",
			"user %q is not affiliated to group %q", user, group)
	}
	delete(g.affiliated, user)
	return nil
}

// Affiliations lists the affiliations recorded for a group, in user
// order.
func (r *Registry) Affiliations(group mcxid.MCServiceGroupID) ([]Affiliation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	g, ok := r.groups[group]
	if !ok {
		return nil, refuse(ReasonGroupUnknown, "TS 23.280 clause 8.1.3",
			"MC service group %q is not defined in this registry", group)
	}
	out := make([]Affiliation, 0, len(g.affiliated))
	for _, aff := range g.affiliated {
		out = append(out, aff)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].User < out[j].User })
	return out, nil
}

// homedGroup returns a group this system is the home of, refusing with
// the actual home named when it is not. Caller holds the lock.
func (r *Registry) homedGroup(id mcxid.MCServiceGroupID) (*groupState, error) {
	g, ok := r.groups[id]
	if !ok {
		return nil, refuse(ReasonGroupUnknown, "TS 23.280 clause 8.1.3",
			"MC service group %q is not defined in this registry", id)
	}
	if g.home != r.cfg.SystemID {
		return nil, refuse(ReasonNotGroupHome, "TS 23.280 clauses 10.2.7.1 and 5.2.10.5",
			"group %q is homed in MC system %q, not in %q; membership, keying and the controlling function stay with the home",
			id, g.home, r.cfg.SystemID)
	}
	return g, nil
}

// affiliationCount counts the groups a user is currently affiliated to
// in this registry. Caller holds the lock.
func (r *Registry) affiliationCount(user mcxid.MCServiceID) int {
	n := 0
	for _, g := range r.groups {
		if _, ok := g.affiliated[user]; ok {
			n++
		}
	}
	return n
}
