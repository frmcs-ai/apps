// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcserver

import (
	"context"
	"fmt"

	"github.com/makemytechnology/mmt-mcx/mcxauth"
)

// IdMSAuth gates MC management requests on a valid MCX access token
// (TS 33.180 §5.1.3), verified against the IdMS JWKS via the mcxauth
// Verifier. requiredScope, when set, must appear in the token's scope
// claim (TS 33.180 B.2.2 — e.g. the group-management scope for GMS
// writes). Pass to New as the TokenAuth.
type IdMSAuth struct {
	Verifier      *mcxauth.Verifier
	RequiredScope mcxauth.Scope
}

// NewIdMSAuth binds the mcxauth verifier as the server's IdMS gate.
func NewIdMSAuth(v *mcxauth.Verifier, requiredScope mcxauth.Scope) *IdMSAuth {
	return &IdMSAuth{Verifier: v, RequiredScope: requiredScope}
}

// Authorize verifies the bearer access token and, when configured,
// checks the required scope.
func (a *IdMSAuth) Authorize(ctx context.Context, bearer string) error {
	if bearer == "" {
		return fmt.Errorf("mcserver: missing bearer token")
	}
	claims, err := a.Verifier.VerifyAccessToken(ctx, bearer)
	if err != nil {
		return err
	}
	if a.RequiredScope == "" {
		return nil
	}
	for _, s := range claims.Scopes() {
		if s == a.RequiredScope {
			return nil
		}
	}
	return fmt.Errorf("mcserver: token missing required scope %q", a.RequiredScope)
}
