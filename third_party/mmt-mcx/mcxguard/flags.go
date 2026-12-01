// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxguard

import (
	"flag"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Options are the guard's command-line flags. Flags registers them
// on the standard flag set; Build turns them into a Guard or into the
// refusal that stops the service from starting.
//
// There are exactly two acceptable configurations and no third:
//
//	-<prefix>-auth-issuer + -<prefix>-auth-audience + -<prefix>-auth-jwks-url
//	-<prefix>-auth-not-deployed "<why>"
//
// Neither is a default. A service started with no authentication
// flags at all does not start, because the alternative — starting
// unguarded because nobody said otherwise — is how every operator
// surface in this estate came to answer any caller that could reach
// the port (docs/PS-FEATURE-GAPS-2026-09-07.md).
type Options struct {
	Issuer      string
	Audience    string
	JWKSURL     string
	Leeway      time.Duration
	NotDeployed string

	// HTTP is not a flag. A deployment whose JWKS endpoint uses a
	// private CA sets it in code, from whatever CA material that
	// service already loads.
	HTTP *http.Client
}

// Flags registers the guard's flags with the given prefix (for
// example "mcptt" produces -mcptt-auth-issuer) and returns the
// Options they populate.
func Flags(prefix string) *Options {
	o := &Options{}
	p := func(name string) string { return prefix + "-auth-" + name }
	flag.StringVar(&o.Issuer, p("issuer"), "", "Identity management server trusted to mint access tokens for this service — the exact iss claim value (TS 33.180 B.2.2.2). Required unless -"+p("not-deployed")+" is given.")
	flag.StringVar(&o.Audience, p("audience"), "", "This service's own identifier, which an access token must name in aud to be usable here. Required unless -"+p("not-deployed")+" is given; without it a token minted for any other service in the same domain opens this one.")
	flag.StringVar(&o.JWKSURL, p("jwks-url"), "", "The issuer's JWKS endpoint, from which signing keys are fetched and re-fetched on rotation. Required unless -"+p("not-deployed")+" is given.")
	flag.DurationVar(&o.Leeway, p("leeway"), 0, "Clock skew tolerated on a token's exp and nbf. Default 0: no skew unless this deployment states one.")
	flag.StringVar(&o.NotDeployed, p("not-deployed"), "", "Run this service WITHOUT authentication, stating why (for example \"bench rig, no IdMS in reach\"). The reason is published in /status and every response carries X-MCX-Authentication: not-deployed. Mutually exclusive with the three flags above; supplying neither form is a startup refusal, never an unguarded default.")
	return o
}

// Build returns the Guard the flags describe, or the error that must
// stop the service from starting.
func (o *Options) Build() (*Guard, error) {
	partial := o.Issuer != "" || o.Audience != "" || o.JWKSURL != ""
	switch {
	case o.NotDeployed != "" && partial:
		return nil, fmt.Errorf("mcxguard: authentication is configured both ways: %q was given alongside %s; supply exactly one", o.NotDeployed, strings.Join(o.given(), " and "))
	case o.NotDeployed != "":
		return NotDeployed(o.NotDeployed)
	case partial:
		return New(Config{
			Issuer:   o.Issuer,
			Audience: o.Audience,
			JWKSURL:  o.JWKSURL,
			Leeway:   o.Leeway,
			HTTP:     o.HTTP,
		})
	default:
		return nil, fmt.Errorf("mcxguard: authentication is not configured; supply the issuer, audience and JWKS URL, or state why this deployment runs without authentication. This service does not start unguarded by omission")
	}
}

func (o *Options) given() []string {
	var out []string
	if o.Issuer != "" {
		out = append(out, "an issuer")
	}
	if o.Audience != "" {
		out = append(out, "an audience")
	}
	if o.JWKSURL != "" {
		out = append(out, "a JWKS URL")
	}
	return out
}
