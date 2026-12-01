// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// mcgroups.go — functional-alias resolution (TS 24.379 §9A) and group
// affiliation (§9) in the server admission path, backed by the shared
// mcgroup.Registry. Bindings/affiliations are seeded from flags so a
// deployment works before the full SIP affiliation signalling lands;
// the registry is the same state that signalling would maintain.
package mcpttsrv

import (
	"strings"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// groups is the process-wide MC group/alias registry (nil until
// newMCGroups runs in OnReady).
var groups *mcgroup.Registry

// newMCGroups builds the registry from the seed flags.
func newMCGroups() *mcgroup.Registry {
	r := mcgroup.New()
	for _, pair := range splitNonEmpty(cfg.Groups.FuncAliases, ",") {
		if eq := strings.Index(pair, "="); eq > 0 {
			r.BindAlias(
				mcxid.FunctionalAlias(strings.TrimSpace(pair[:eq])),
				mcxid.MCServiceID(strings.TrimSpace(pair[eq+1:])))
		}
	}
	for _, pair := range splitNonEmpty(cfg.Groups.Affiliations, ",") {
		eq := strings.Index(pair, "=")
		if eq <= 0 {
			continue
		}
		svc := mcxid.MCServiceID(strings.TrimSpace(pair[:eq]))
		for _, g := range splitNonEmpty(pair[eq+1:], ";") {
			r.Affiliate(svc, mcxid.MCServiceGroupID(strings.TrimSpace(g)))
		}
	}
	return r
}

func splitNonEmpty(s, sep string) []string {
	var out []string
	for _, p := range strings.Split(s, sep) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// admit applies functional-alias resolution and group affiliation to
// an inbound call. It returns the resolved caller identity (for the
// floor + QoS) and whether the call is admitted. Group affiliation is
// enforced only for group sub-apps and never for the mandatory-accept
// emergency ones (REC / Safety-Device — FRS §10.11 / §5.1). group is
// the target group URI (the INVITE To/Request-URI); empty ⇒ no group
// gate.
func admit(r *mcgroup.Registry, sub SubApp, fromURI, group string) (caller string, ok bool) {
	if r == nil {
		return fromURI, true
	}
	svc, _ := r.Resolve(fromURI)
	caller = string(svc)
	// The plane names the sub-apps that bypass the affiliation gate
	// (railway: REC and safety device, FRS §10.11 / §5.1).
	if cfg.Policy.AffiliationBypass != nil && cfg.Policy.AffiliationBypass(sub) {
		return caller, true
	}
	if group != "" {
		return caller, r.IsAffiliated(svc, mcxid.MCServiceGroupID(group))
	}
	return caller, true
}
