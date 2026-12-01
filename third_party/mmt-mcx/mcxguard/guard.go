// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxauth"
)

// Config is what a service must know before it can judge a
// credential. Every field except the optional ones marked below is
// required; there is no default for any of them, because a guard
// configured by omission is not a guard.
type Config struct {
	// Issuer is the identity management server this service trusts
	// to mint access tokens — the exact value the "iss" claim must
	// carry (TS 33.180 B.2.2.2).
	Issuer string

	// Audience is this service's own identifier, which a token must
	// name in "aud" to be usable here. Without it, a token minted for
	// any other resource server in the same domain opens this one.
	Audience string

	// JWKSURL is the issuer's JSON Web Key Set endpoint, from which
	// the signing keys are fetched and re-fetched on key rotation.
	JWKSURL string

	// HTTP, if set, fetches the JWKS. A deployment serving its JWKS
	// over TLS with a private CA supplies a client configured for
	// that CA here; nil uses http.DefaultClient.
	HTTP *http.Client

	// Leeway is the clock skew tolerated on exp and nbf. Zero means
	// zero: no skew is allowed unless a deployment states one.
	Leeway time.Duration

	// Now, if non-nil, overrides the clock. Tests only.
	Now func() time.Time
}

// Guard admits or refuses requests to the operations a service wraps
// with it. The zero value is not usable; build one with New or
// NotDeployed.
type Guard struct {
	cfg      Config
	verifier *mcxauth.Verifier

	// notDeployed is the operator's written statement that this
	// service runs without authentication, and why. Empty means the
	// guard verifies.
	notDeployed string
}

// New builds a Guard that verifies. It refuses a Config with any
// required field missing, naming the field: a service that cannot
// state who it trusts, what it is called, or where the keys are must
// not start with an opening it believes is closed.
func New(cfg Config) (*Guard, error) {
	var missing []string
	if strings.TrimSpace(cfg.Issuer) == "" {
		missing = append(missing, "Issuer (the IdMS this service trusts to mint tokens)")
	}
	if strings.TrimSpace(cfg.Audience) == "" {
		missing = append(missing, "Audience (this service's own identifier, which a token must name in aud)")
	}
	if strings.TrimSpace(cfg.JWKSURL) == "" {
		missing = append(missing, "JWKSURL (where the issuer publishes its signing keys)")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("mcxguard: cannot guard this service: %s not configured", strings.Join(missing, "; "))
	}
	return &Guard{
		cfg: cfg,
		verifier: &mcxauth.Verifier{
			JWKS:   &mcxauth.JWKSClient{JWKSURL: cfg.JWKSURL, HTTP: cfg.HTTP},
			Leeway: cfg.Leeway,
			Now:    cfg.Now,
		},
	}, nil
}

// NotDeployed builds a Guard that admits every request, for the
// deployments where that is the right answer: a bench rig, an
// isolated deployable with no identity service in reach, a lab.
//
// It requires the operator to write down why. An unauthenticated
// system is a defensible choice and an undisclosed one is not, so the
// reason is required, appears in Status for the service's /status
// document, and is attached to every response through the
// X-MCX-Authentication header.
func NotDeployed(reason string) (*Guard, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, errors.New("mcxguard: running without authentication requires a stated reason; it is recorded in /status and returned on every response, so that nobody mistakes this service for a guarded one")
	}
	return &Guard{notDeployed: strings.TrimSpace(reason)}, nil
}

// Verifies reports whether this guard actually checks credentials.
func (g *Guard) Verifies() bool { return g != nil && g.notDeployed == "" }

// Status is the disclosure a service puts in its /status document. It
// never contains a credential, and it always says which of the two
// states the service is in.
func (g *Guard) Status() map[string]any {
	if g == nil {
		// A nil guard is a programming error, not a deployment mode;
		// report it as one rather than as "authentication off", which
		// would read as a decision somebody made.
		return map[string]any{
			"authentication": "BROKEN: no guard was constructed for this service",
		}
	}
	if g.notDeployed != "" {
		return map[string]any{
			"authentication":         "not deployed",
			"unauthenticated":        true,
			"reason":                 g.notDeployed,
			"operations_unprotected": "every operation this service exposes can be performed by any caller that can reach this port",
		}
	}
	return map[string]any{
		"authentication":  "3GPP TS 33.180 Annex B access token, RFC 6750 bearer",
		"unauthenticated": false,
		"issuer":          g.cfg.Issuer,
		"audience":        g.cfg.Audience,
		"jwks_url":        g.cfg.JWKSURL,
		"not_implemented": []string{
			"token revocation: RFC 7662 introspection is not called, so a token is valid until its exp",
			"per-object authorisation: a scope says what class of operation, not on which group, unit or area",
			"transport protection: this service does not verify that its own listener is TLS",
		},
	}
}

type contextKey struct{}

// ClaimsFrom returns the verified claims of the caller that reached
// this handler, and whether there were any. There are none when the
// guard is in the not-deployed state — a handler that records who
// acted must therefore handle the absent case explicitly rather than
// assume an identity it was never given.
func ClaimsFrom(ctx context.Context) (mcxauth.AccessTokenClaims, bool) {
	c, ok := ctx.Value(contextKey{}).(mcxauth.AccessTokenClaims)
	return c, ok
}

// Protect wraps next so it runs only for a caller holding a token
// this service accepts and carrying every scope in required.
//
// required must be non-empty. An operation that names no scope is one
// nobody decided the authorisation for, and admitting any valid token
// to it would make the guard weaker the more services adopted it, so
// it panics at wrap time — a programming error visible at startup,
// not a runtime condition a request can reach.
func (g *Guard) Protect(next http.Handler, required ...mcxauth.Scope) http.Handler {
	if g == nil {
		panic("mcxguard: Protect called on a nil Guard; build one with New or NotDeployed")
	}
	if len(required) == 0 {
		panic("mcxguard: Protect requires at least one scope; state which authorisation this operation needs")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.notDeployed != "" {
			w.Header().Set("X-MCX-Authentication", "not-deployed")
			next.ServeHTTP(w, r)
			return
		}
		raw, err := bearerToken(r)
		if err != nil {
			g.refuse(w, required, err)
			return
		}
		claims, err := g.verifier.VerifyAccessTokenFor(r.Context(), raw, g.cfg.Issuer, g.cfg.Audience, required...)
		if err != nil {
			if errors.Is(err, mcxauth.ErrJWKSUnavailable) {
				// The service cannot judge this or any credential.
				// Answering 401 here would blame the caller for our
				// own outage, and an operator would spend the
				// incident re-issuing credentials that already work.
				w.Header().Set("X-MCX-Authentication", "unavailable")
				writeProblem(w, http.StatusServiceUnavailable, err.Error())
				return
			}
			g.refuse(w, required, err)
			return
		}
		w.Header().Set("X-MCX-Authentication", "verified")
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, claims)))
	})
}

// ProtectFunc is Protect for a bare handler function.
func (g *Guard) ProtectFunc(next http.HandlerFunc, required ...mcxauth.Scope) http.Handler {
	return g.Protect(next, required...)
}

// refuse answers 401 with the WWW-Authenticate challenge RFC 6750 3
// requires, naming the scopes the operation needs so the caller can
// ask its IdMS for the right ones rather than guess.
func (g *Guard) refuse(w http.ResponseWriter, required []mcxauth.Scope, cause error) {
	scopes := make([]string, 0, len(required))
	for _, s := range required {
		scopes = append(scopes, string(s))
	}
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(
		"Bearer realm=%q, scope=%q, error=%q, error_description=%q",
		g.cfg.Audience, strings.Join(scopes, " "), "invalid_token", cause.Error()))
	w.Header().Set("X-MCX-Authentication", "refused")
	writeProblem(w, http.StatusUnauthorized, cause.Error())
}

// bearerToken extracts the credential from the Authorization header
// per RFC 6750 2.1. The other two transmission forms of RFC 6750 —
// the form body (2.2) and the URI query parameter (2.3) — are not
// accepted: 2.3 puts a credential into URLs, proxy logs and browser
// history, and RFC 6750 says itself that it SHOULD NOT be used.
func bearerToken(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", errors.New("no Authorization header; this operation requires a bearer access token")
	}
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", errors.New("Authorization header is not a Bearer credential (RFC 6750 2.1)")
	}
	tok := strings.TrimSpace(h[len(prefix):])
	if tok == "" {
		return "", errors.New("Bearer credential is empty")
	}
	return tok, nil
}

func writeProblem(w http.ResponseWriter, code int, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": detail})
}

// ProtectScopes is Protect for callers that name scopes as plain
// strings — the shape mmt-app-commons/statusserver states its Guard
// interface in, so that the shared operator HTTP surface can depend on
// a guard without depending on this module.
//
// An unknown scope string is not rejected here. The IdMS decides which
// scopes exist; a service that requires one no IdMS ever mints simply
// admits nobody, which is a visible failure, whereas silently dropping
// an unrecognised requirement would be an invisible one.
func (g *Guard) ProtectScopes(next http.Handler, scopes []string) http.Handler {
	required := make([]mcxauth.Scope, 0, len(scopes))
	for _, s := range scopes {
		required = append(required, mcxauth.Scope(s))
	}
	return g.Protect(next, required...)
}
