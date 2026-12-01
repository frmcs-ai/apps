// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// mcgroups.go — group affiliation state for group SDS (TS 24.282
// §9.2.2.4.2 items 6j/6k; affiliation per §6.3.5, targeted members per
// §6.3.4), backed by the shared mcgroup.Registry and seeded from a flag
// so a deployment works before the SIP affiliation signalling lands.
package main

import (
	"flag"
	"fmt"
	"strings"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

var affiliations = flag.String("mcdata-affiliations", "",
	"Seed group affiliations (TS 24.282 §9.2.2.4.2 items 6j/6k): comma-separated mcdataId=group[;group], e.g. 'sip:cab-0042@frmcs=sip:group.line-1@frmcs'")

func newMCGroups() (*mcgroup.Registry, error) {
	r := mcgroup.New()
	for _, pair := range splitNonEmpty(*affiliations, ",") {
		eq := strings.Index(pair, "=")
		if eq <= 0 {
			return nil, fmt.Errorf("-mcdata-affiliations entry %q is not mcdataId=group[;group]", pair)
		}
		svc, err := mcxid.NewMCServiceID(strings.TrimSpace(pair[:eq]))
		if err != nil {
			return nil, fmt.Errorf("-mcdata-affiliations: %w", err)
		}
		for _, g := range splitNonEmpty(pair[eq+1:], ";") {
			gid, err := mcxid.NewMCServiceGroupID(strings.TrimSpace(g))
			if err != nil {
				return nil, fmt.Errorf("-mcdata-affiliations: %w", err)
			}
			r.Affiliate(svc, gid)
		}
	}
	return r, nil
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
