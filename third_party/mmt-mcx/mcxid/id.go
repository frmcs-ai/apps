// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxid

import (
	"fmt"
	"net/url"
	"strings"
)

// MCID is the Mission Critical user identity used against the IdM
// server (3GPP TS 23.280 §8.1.1). It is opaque to the MC services;
// only uniqueness to the IdMS is required.
type MCID string

func (id MCID) String() string { return string(id) }

// Validate checks that the MC ID is non-empty. The spec imposes no
// format other than "uniquely identifies the MC service user within
// the MCX server provider's domain" (TS 33.180 B.2.1.2 sub claim,
// ≤255 bytes).
func (id MCID) Validate() error {
	if id == "" {
		return fmt.Errorf("mcxid: MCID is empty")
	}
	if len(id) > 255 {
		return fmt.Errorf("mcxid: MCID exceeds 255 bytes (TS 33.180 B.2.1.2)")
	}
	return nil
}

// MCServiceID is the MC service user identity (TS 23.280 §8.1.2).
// SHALL be a URI. Identifies an MC service user within an MC system.
type MCServiceID string

func (id MCServiceID) String() string { return string(id) }

// Validate checks that the MC service ID parses as an absolute URI
// (TS 23.280 §8.1.2 — "The MC service ID shall be a URI").
func (id MCServiceID) Validate() error {
	return validateURI("MCServiceID", string(id))
}

// NewMCServiceID constructs an MCServiceID after validating the URI
// form.
func NewMCServiceID(s string) (MCServiceID, error) {
	if err := validateURI("MCServiceID", s); err != nil {
		return "", err
	}
	return MCServiceID(s), nil
}

// MCServiceGroupID is the MC service group identity (TS 23.280 §8.1.3).
// SHALL be a URI.
type MCServiceGroupID string

func (id MCServiceGroupID) String() string { return string(id) }

func (id MCServiceGroupID) Validate() error {
	return validateURI("MCServiceGroupID", string(id))
}

func NewMCServiceGroupID(s string) (MCServiceGroupID, error) {
	if err := validateURI("MCServiceGroupID", s); err != nil {
		return "", err
	}
	return MCServiceGroupID(s), nil
}

// MCSystemID is the MC system identity (TS 23.280 §8.1.4). SHALL be
// a URI. Globally unique identifier of an MC system.
type MCSystemID string

func (id MCSystemID) String() string { return string(id) }

func (id MCSystemID) Validate() error {
	return validateURI("MCSystemID", string(id))
}

func NewMCSystemID(s string) (MCSystemID, error) {
	if err := validateURI("MCSystemID", s); err != nil {
		return "", err
	}
	return MCSystemID(s), nil
}

// FunctionalAlias is a role-based user identifier (TS 23.280 §8.1.5).
// SHALL be a URI whose host component identifies the home MC system
// functional alias controlling server.
type FunctionalAlias string

func (a FunctionalAlias) String() string { return string(a) }

// Validate checks the URI form and that a host component is present.
// Host is extracted from either the authority form ("scheme://host/...")
// or the opaque SIP-style form ("scheme:user@host") — TS 23.280 §8.1.5
// does not restrict the URI scheme, so SIP URIs (where the host sits
// after '@' in the opaque part) are accepted.
func (a FunctionalAlias) Validate() error {
	if err := validateURI("FunctionalAlias", string(a)); err != nil {
		return err
	}
	u, _ := url.Parse(string(a))
	if hasHost(u) {
		return nil
	}
	return fmt.Errorf("mcxid: FunctionalAlias %q has no host (TS 23.280 §8.1.5 requires host = home FA controlling server)", a)
}

// hasHost reports whether u has a non-empty host component, accepting
// both the authority form and the opaque "user@host" form used by SIP
// and similar schemes.
func hasHost(u *url.URL) bool {
	if u.Host != "" {
		return true
	}
	if i := strings.IndexByte(u.Opaque, '@'); i >= 0 && i+1 < len(u.Opaque) {
		return true
	}
	return false
}

func NewFunctionalAlias(s string) (FunctionalAlias, error) {
	fa := FunctionalAlias(s)
	if err := fa.Validate(); err != nil {
		return "", err
	}
	return fa, nil
}

// validateURI enforces that s is a syntactically valid absolute URI
// per RFC 3986. Empty strings are rejected so that an unset named
// identifier surfaces as a validation error rather than silently.
func validateURI(kind, s string) error {
	if s == "" {
		return fmt.Errorf("mcxid: %s is empty", kind)
	}
	u, err := url.Parse(s)
	if err != nil {
		return fmt.Errorf("mcxid: %s %q not a valid URI: %w", kind, s, err)
	}
	if !u.IsAbs() {
		return fmt.Errorf("mcxid: %s %q is not absolute (scheme missing)", kind, s)
	}
	return nil
}
