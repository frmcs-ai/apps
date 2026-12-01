// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcgroup tracks the two MC group-membership concepts the VAS
// needs at call time: functional-alias resolution (TS 23.280 §8.1.5 /
// TS 24.379 §9A — a role URI like "sip:driver.4711@rail" resolves to
// the MC service ID currently holding that role) and group affiliation
// (TS 24.379 §9 — an MC user must be affiliated to a group before it
// may originate or receive that group's calls).
//
// The full protocol carries affiliation in SIP PUBLISH/SUBSCRIBE and
// functional-alias binding in dedicated requests; this registry is the
// state those procedures maintain, seedable from configuration so a
// deployment works before the full signalling lands.
package mcgroup

import (
	"sort"
	"sync"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// Registry is the in-memory MC group/alias state. Safe for concurrent
// use. The zero value is not usable; call New.
type Registry struct {
	mu    sync.RWMutex
	alias map[mcxid.FunctionalAlias]mcxid.MCServiceID
	affil map[mcxid.MCServiceID]map[mcxid.MCServiceGroupID]bool
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{
		alias: map[mcxid.FunctionalAlias]mcxid.MCServiceID{},
		affil: map[mcxid.MCServiceID]map[mcxid.MCServiceGroupID]bool{},
	}
}

// BindAlias binds a functional alias to the MC service ID currently
// taking that role (TS 24.379 §9A activation). Rebinding moves the
// alias to a new holder.
func (r *Registry) BindAlias(fa mcxid.FunctionalAlias, svc mcxid.MCServiceID) {
	r.mu.Lock()
	r.alias[fa] = svc
	r.mu.Unlock()
}

// UnbindAlias releases a functional alias (§9A deactivation).
func (r *Registry) UnbindAlias(fa mcxid.FunctionalAlias) {
	r.mu.Lock()
	delete(r.alias, fa)
	r.mu.Unlock()
}

// Resolve maps a caller/callee URI to a concrete MC service ID: a
// currently-bound functional alias (§9A) resolves to its holder; any
// other URI passes through unchanged (it is already an MC service ID,
// or an alias nobody holds — indistinguishable by grammar, so routed
// as-is). resolved reports whether an alias binding was applied, for
// logging.
func (r *Registry) Resolve(uri string) (svc mcxid.MCServiceID, resolved bool) {
	fa := mcxid.FunctionalAlias(uri)
	if fa.Validate() == nil {
		r.mu.RLock()
		holder, ok := r.alias[fa]
		r.mu.RUnlock()
		if ok {
			return holder, true
		}
	}
	return mcxid.MCServiceID(uri), false
}

// Affiliate records that svc is affiliated to group (§9 affiliation).
func (r *Registry) Affiliate(svc mcxid.MCServiceID, group mcxid.MCServiceGroupID) {
	r.mu.Lock()
	if r.affil[svc] == nil {
		r.affil[svc] = map[mcxid.MCServiceGroupID]bool{}
	}
	r.affil[svc][group] = true
	r.mu.Unlock()
}

// Deaffiliate removes an affiliation (§9 de-affiliation).
func (r *Registry) Deaffiliate(svc mcxid.MCServiceID, group mcxid.MCServiceGroupID) {
	r.mu.Lock()
	if g := r.affil[svc]; g != nil {
		delete(g, group)
	}
	r.mu.Unlock()
}

// IsAffiliated reports whether svc may originate/receive group's
// calls (§9). A group with no recorded affiliations at all is treated
// as open (returns true) so point-to-point and un-provisioned
// deployments are unaffected; once any member affiliates to a group,
// membership is enforced for that group.
func (r *Registry) IsAffiliated(svc mcxid.MCServiceID, group mcxid.MCServiceGroupID) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.groupHasMembers(group) {
		return true
	}
	return r.affil[svc][group]
}

// groupHasMembers reports whether any service is affiliated to group.
// Caller holds at least RLock.
func (r *Registry) groupHasMembers(group mcxid.MCServiceGroupID) bool {
	for _, groups := range r.affil {
		if groups[group] {
			return true
		}
	}
	return false
}

// Groups returns the groups svc is currently affiliated to (§9), in
// no particular order.
func (r *Registry) Groups(svc mcxid.MCServiceID) []mcxid.MCServiceGroupID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]mcxid.MCServiceGroupID, 0, len(r.affil[svc]))
	for g := range r.affil[svc] {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Members returns the MC service IDs currently affiliated to group (§9).
// The deterministic order keeps notifications and controlled evidence stable.
func (r *Registry) Members(group mcxid.MCServiceGroupID) []mcxid.MCServiceID {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]mcxid.MCServiceID, 0)
	for svc, groups := range r.affil {
		if groups[group] {
			out = append(out, svc)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// AliasesFor returns every functional alias currently activated by svc (§9A).
func (r *Registry) AliasesFor(svc mcxid.MCServiceID) []mcxid.FunctionalAlias {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]mcxid.FunctionalAlias, 0)
	for alias, holder := range r.alias {
		if holder == svc {
			out = append(out, alias)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
