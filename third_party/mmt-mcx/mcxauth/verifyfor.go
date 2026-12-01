// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrTokenRejected is the sentinel every rejection below wraps, so a
// caller can distinguish "this token is not acceptable" (answer 401)
// from a transport or key-distribution failure (the resource server
// is broken, not the caller). A guard that cannot reach the JWKS
// endpoint must not answer 401: that tells the operator their
// credentials are wrong when the truth is that the service cannot
// check them at all.
var ErrTokenRejected = errors.New("mcxauth: access token rejected")

// VerifyAccessTokenFor verifies jwt and returns its claims only if
// the token was minted by expectedIssuer, is addressed to
// expectedAudience, carries every scope in required, and is valid at
// the current instant.
//
// It differs from VerifyAccessToken in three ways, each of which is
// the difference between a check and the appearance of one:
//
//   - issuer and audience are checked. A signature check alone
//     accepts a token minted by any issuer whose key happens to be
//     in the configured JWKS, addressed to any resource server.
//   - an absent "exp" is a rejection, not an indefinitely valid
//     token. RFC 7519 4.1.4 makes exp optional; for an operator
//     surface that can change what a radio does, a credential that
//     never expires is not acceptable, so this profile requires it.
//   - "nbf" (RFC 7519 4.1.5) is honoured if present.
//
// expectedIssuer and expectedAudience are required. Passing an empty
// string for either is a configuration error and is reported as one,
// rather than silently skipping that check the way
// VerifyIDToken's empty-string convention does — a resource server
// that skips the audience check because a flag was left unset is
// exactly the failure this function exists to prevent.
func (v *Verifier) VerifyAccessTokenFor(ctx context.Context, jwt, expectedIssuer, expectedAudience string, required ...Scope) (AccessTokenClaims, error) {
	if expectedIssuer == "" {
		return AccessTokenClaims{}, errors.New("mcxauth: expectedIssuer is empty; an access token must be checked against the issuer that is trusted to mint it")
	}
	if expectedAudience == "" {
		return AccessTokenClaims{}, errors.New("mcxauth: expectedAudience is empty; an access token must be checked against the resource server it was addressed to")
	}
	_, payload, err := v.Verify(ctx, jwt)
	if err != nil {
		// Verify's failures are a mix of "bad token" and "cannot
		// reach the key set". JWKSClient.Get reports the latter, so
		// only wrap the rejection sentinel around what came from
		// the token itself.
		if errors.Is(err, ErrJWKSUnavailable) {
			return AccessTokenClaims{}, err
		}
		return AccessTokenClaims{}, fmt.Errorf("%w: %v", ErrTokenRejected, err)
	}
	var c AccessTokenClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return AccessTokenClaims{}, fmt.Errorf("%w: parse access token claims: %v", ErrTokenRejected, err)
	}
	if c.Issuer != expectedIssuer {
		return AccessTokenClaims{}, fmt.Errorf("%w: iss %q is not the trusted issuer %q", ErrTokenRejected, c.Issuer, expectedIssuer)
	}
	if !c.Audience.Contains(expectedAudience) {
		return AccessTokenClaims{}, fmt.Errorf("%w: aud %v does not include this service %q", ErrTokenRejected, []string(c.Audience), expectedAudience)
	}
	if c.Expires == 0 {
		return AccessTokenClaims{}, fmt.Errorf("%w: no exp claim; this profile does not accept a credential that never expires", ErrTokenRejected)
	}
	now := v.now()
	if time.Unix(c.Expires, 0).Add(v.Leeway).Before(now) {
		return AccessTokenClaims{}, fmt.Errorf("%w: expired at %s", ErrTokenRejected, time.Unix(c.Expires, 0).UTC().Format(time.RFC3339))
	}
	if c.NotBefore != 0 && now.Add(v.Leeway).Before(time.Unix(c.NotBefore, 0)) {
		return AccessTokenClaims{}, fmt.Errorf("%w: not valid before %s", ErrTokenRejected, time.Unix(c.NotBefore, 0).UTC().Format(time.RFC3339))
	}
	held := c.Scopes()
	for _, want := range required {
		if !Contains(held, want) {
			return AccessTokenClaims{}, fmt.Errorf("%w: scope %q is required for this operation and the token carries %q", ErrTokenRejected, want, c.Scope)
		}
	}
	return c, nil
}
