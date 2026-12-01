// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// IDTokenClaims is the ID Token body defined in TS 33.180 B.2.1.
// Standard claims (Table B.2.1.2-1) and MCX claims (Table B.2.1.3-1)
// are both present here; MCX claims are required per service the
// user is authorised for (e.g. mcptt_id REQUIRED for MCPTT).
type IDTokenClaims struct {
	// Standard claims (B.2.1.2).
	Issuer   string `json:"iss"`
	Subject  string `json:"sub"`
	Audience string `json:"aud"`
	Expires  int64  `json:"exp"`
	IssuedAt int64  `json:"iat"`

	// MCX claims (B.2.1.3). Populated per authorised service.
	MCPTTID   string `json:"mcptt_id,omitempty"`
	MCVideoID string `json:"mcvideo_id,omitempty"`
	MCDataID  string `json:"mcdata_id,omitempty"`
	MCRecID   string `json:"mcrec_id,omitempty"`
}

// AccessTokenClaims is the access-token body defined in TS 33.180
// B.2.2. The access token is opaque to the MCX client but MCX
// resource servers consume it per RFC 7662 standard claims plus the
// MCX-specific claims in Table B.2.2.3-1.
type AccessTokenClaims struct {
	// Standard claims (B.2.2.2).
	Expires  int64  `json:"exp"`
	Scope    string `json:"scope"`
	ClientID string `json:"client_id"`

	// Registered JWT claims (RFC 7519 4.1). B.2.2.2 does not
	// enumerate these because it inherits them, but a resource
	// server that does not check them accepts a token minted by
	// any issuer for any audience, which is the same as checking
	// nothing. VerifyAccessTokenFor below checks them; the plain
	// VerifyAccessToken does not, and says so.
	Issuer    string    `json:"iss,omitempty"`
	Subject   string    `json:"sub,omitempty"`
	Audience  Audiences `json:"aud,omitempty"`
	IssuedAt  int64     `json:"iat,omitempty"`
	NotBefore int64     `json:"nbf,omitempty"`

	// MCX claims (B.2.2.3). REQUIRED for the matching service.
	MCPTTID   string `json:"mcptt_id,omitempty"`
	MCVideoID string `json:"mcvideo_id,omitempty"`
	MCDataID  string `json:"mcdata_id,omitempty"`
	MCRecID   string `json:"mcrec_id,omitempty"`
}

// Scopes decodes the space-delimited scope claim.
func (c AccessTokenClaims) Scopes() []Scope { return ScopesOfString(c.Scope) }

// SecurityTokenClaims is defined in TS 33.180 B.8 — used for OAuth
// 2.0 token exchange (RFC 8693) against a partner IdMS.
type SecurityTokenClaims struct {
	Issuer   string `json:"iss"`
	Subject  string `json:"sub"`
	Audience string `json:"aud"` // partner IdMS URL
	Expires  int64  `json:"exp"`
	IssuedAt int64  `json:"iat"`
}

// TokenResponse is the body of the Access Token Response (B.4.2.5)
// and also of the refresh-token response (B.5.3).
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"` // SHALL be "Bearer" per B.4.2.5
	ExpiresIn    int    `json:"expires_in"`
	IDToken      string `json:"id_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// TokenExchangeRequest is the body of the Token Exchange Request
// (B.7.2) — used to obtain a security token for a partner IdMS.
type TokenExchangeRequest struct {
	GrantType       string `json:"grant_type"`   // MUST be "urn:ietf:params:oauth:grant-type:token-exchange"
	Resource        string `json:"resource"`     // partner authorization server token endpoint
	SubjectToken    string `json:"subject_token"` // previously issued access token
	SubjectTokenKey string `json:"subject_token_type"` // MUST be "urn:ietf:params:oauth:token-type:jwt"
}

// TokenExchangeResponse is the body of the Token Exchange Response
// (B.7.3).
type TokenExchangeResponse struct {
	AccessToken     string `json:"access_token"`     // security token for partner IdMS
	IssuedTokenType string `json:"issued_token_type"` // SHALL be "urn:ietf:params:oauth:token-type:jwt"
	TokenType       string `json:"token_type"`       // SHALL be "bearer"
	ExpiresIn       int    `json:"expires_in,omitempty"`
}

// Token exchange grant type constants per TS 33.180 B.7.2.
const (
	GrantTypeTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	TokenTypeJWT           = "urn:ietf:params:oauth:token-type:jwt"
	GrantTypeJWTBearer     = "urn:ietf:params:oauth:grant-type:jwt-bearer"
)

// ─────────────────────────────────────────────────────────────
// JWT claim extraction
// ─────────────────────────────────────────────────────────────

// ParseIDToken decodes the claim set of a JWT compact-serialisation
// ID token. Signature verification is NOT performed — the returned
// claims must be considered untrusted until validated against the
// IdMS signing key per TS 33.180 B.11.1.
func ParseIDToken(jwt string) (IDTokenClaims, error) {
	var c IDTokenClaims
	if err := decodeJWTClaims(jwt, &c); err != nil {
		return IDTokenClaims{}, err
	}
	return c, nil
}

// ParseAccessToken decodes the claim set of a JWT access token.
// Signature verification is NOT performed.
func ParseAccessToken(jwt string) (AccessTokenClaims, error) {
	var c AccessTokenClaims
	if err := decodeJWTClaims(jwt, &c); err != nil {
		return AccessTokenClaims{}, err
	}
	return c, nil
}

// ParseSecurityToken decodes the claim set of a JWT security token
// per TS 33.180 B.8.
func ParseSecurityToken(jwt string) (SecurityTokenClaims, error) {
	var c SecurityTokenClaims
	if err := decodeJWTClaims(jwt, &c); err != nil {
		return SecurityTokenClaims{}, err
	}
	return c, nil
}

// decodeJWTClaims extracts the payload segment of a compact JWT
// (header.payload.signature) and unmarshals it as JSON into out.
func decodeJWTClaims(jwt string, out any) error {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return fmt.Errorf("mcxauth: JWT must have 3 segments, got %d", len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("mcxauth: decode JWT payload: %w", err)
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("mcxauth: parse JWT claims: %w", err)
	}
	return nil
}
