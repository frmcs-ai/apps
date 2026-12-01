// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
)

// AuthRequest holds the standard required parameters of the MCX
// Connect Authentication Request (TS 33.180 B.4.2.2, Table B.4.2.2-1).
type AuthRequest struct {
	ResponseType        string   // MUST be "code" for native clients
	ClientID            string   // registered client identifier
	Scopes              []Scope  // space-delimited scope list — must include ScopeOpenID
	RedirectURI         string   // client redirect URI
	State               string   // opaque anti-CSRF value
	ACRValues           []string // e.g. ["3gpp:acr:password"]
	CodeChallenge       string   // base64url(SHA-256(code_verifier))
	CodeChallengeMethod string   // MUST be "S256" in this profile
}

// URL builds the GET /as/authorization URL for the IdMS per
// B.4.2.2. endpoint is the IdMS authorization endpoint (e.g.
// "https://idms.example.com:9031/as/authorization.oauth2").
func (r AuthRequest) URL(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("mcxauth: parse endpoint: %w", err)
	}
	q := u.Query()
	q.Set("response_type", r.ResponseType)
	q.Set("client_id", r.ClientID)
	q.Set("scope", ScopesToString(r.Scopes))
	q.Set("redirect_uri", r.RedirectURI)
	q.Set("state", r.State)
	if len(r.ACRValues) > 0 {
		acr := r.ACRValues[0]
		for _, v := range r.ACRValues[1:] {
			acr += " " + v
		}
		q.Set("acr_values", acr)
	}
	q.Set("code_challenge", r.CodeChallenge)
	q.Set("code_challenge_method", r.CodeChallengeMethod)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ACR value constants per TS 33.180 B.4.2.2.
const ACRPassword = "3gpp:acr:password"

// ─────────────────────────────────────────────────────────────
// PKCE (RFC 7636) helpers — required by native MCX clients
// per TS 33.180 B.4.2.1 (uses PKCE extension).
// ─────────────────────────────────────────────────────────────

// PKCECodes bundles a code_verifier with its derived S256 challenge.
type PKCECodes struct {
	Verifier  string
	Challenge string
}

// NewPKCECodes generates a cryptographically random 64-byte verifier
// (43 base64url characters after encoding truncation to 32 bytes;
// the spec example uses a short hex verifier but RFC 7636 recommends
// 43..128 characters) and the matching S256 challenge required by
// B.4.2.2.
func NewPKCECodes() (PKCECodes, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return PKCECodes{}, fmt.Errorf("mcxauth: generate PKCE verifier: %w", err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(b[:])
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return PKCECodes{Verifier: verifier, Challenge: challenge}, nil
}

// NewState returns a random opaque value suitable for the state
// parameter. 16 bytes of entropy, base64url-encoded.
func NewState() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("mcxauth: generate state: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
