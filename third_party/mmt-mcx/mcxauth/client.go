// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Client is an HTTP client for the MCX Connect IdMS token endpoint
// per 3GPP TS 33.180 Annex B. It drives the grants required by a
// trackside service:
//
//   - Authorization Code with PKCE (B.4.2.4) — ExchangeAuthCode
//   - Refresh token (B.5.2) — RefreshToken
//   - OAuth 2.0 Token Exchange (B.7.2) — ExchangeToken
//   - JWT Bearer assertion for partner domain (B.7.4) — RedeemAssertion
//
// The Client is transport-only: callers are responsible for supplying
// an *http.Client with the right TLS material (TS 33.180 B.12 mandates
// TLS per TS 33.310 Annex E for the IdMS interface).
type Client struct {
	// TokenEndpoint is the IdMS token endpoint URL, e.g.
	// "https://idms.example.com:9031/as/token.oauth2".
	TokenEndpoint string

	// ClientID is the client identifier registered with the IdMS.
	ClientID string

	// ClientSecret is the optional client secret. When empty the
	// client is treated as a public (PKCE-only) client.
	ClientSecret string

	// HTTP is the HTTP client to use for token requests. If nil,
	// http.DefaultClient is used.
	HTTP *http.Client
}

// ExchangeAuthCode performs the Access Token Request of TS 33.180
// B.4.2.4 — exchanges an authorization code (received at the redirect
// URI after the user-auth step) for access + ID + refresh tokens.
// codeVerifier is the PKCE verifier originally generated for the
// matching AuthRequest.
func (c *Client) ExchangeAuthCode(ctx context.Context, code, redirectURI, codeVerifier string) (TokenResponse, error) {
	body := url.Values{}
	body.Set("grant_type", "authorization_code")
	body.Set("code", code)
	body.Set("client_id", c.ClientID)
	body.Set("redirect_uri", redirectURI)
	body.Set("code_verifier", codeVerifier)
	return c.postToken(ctx, body)
}

// RefreshToken performs the Access Token Request of TS 33.180 B.5.2
// using grant_type=refresh_token. scopes is optional — if nil, the
// IdMS returns a token with the original scopes.
func (c *Client) RefreshToken(ctx context.Context, refreshToken string, scopes []Scope) (TokenResponse, error) {
	body := url.Values{}
	body.Set("grant_type", "refresh_token")
	body.Set("refresh_token", refreshToken)
	if len(scopes) > 0 {
		body.Set("scope", ScopesToString(scopes))
	}
	return c.postToken(ctx, body)
}

// ExchangeToken performs the Token Exchange Request of TS 33.180
// B.7.2 (RFC 8693) against the primary IdMS to obtain a security
// token for a partner IdMS. subjectToken is the access token from a
// prior B.4.2.5 response. resource is the partner authorization
// server token endpoint.
func (c *Client) ExchangeToken(ctx context.Context, subjectToken, resource string) (TokenExchangeResponse, error) {
	body := url.Values{}
	body.Set("grant_type", GrantTypeTokenExchange)
	body.Set("resource", resource)
	body.Set("subject_token", subjectToken)
	body.Set("subject_token_type", TokenTypeJWT)

	var out TokenExchangeResponse
	if err := c.postForm(ctx, body, &out); err != nil {
		return TokenExchangeResponse{}, err
	}
	return out, nil
}

// RedeemAssertion performs the Token Request of TS 33.180 B.7.4 —
// exchanges a security token assertion for an access token at a
// partner IdMS. The receiver's TokenEndpoint must point at the
// partner IdMS token endpoint.
func (c *Client) RedeemAssertion(ctx context.Context, assertion string, scopes []Scope) (TokenResponse, error) {
	body := url.Values{}
	body.Set("grant_type", GrantTypeJWTBearer)
	body.Set("assertion", assertion)
	body.Set("client_id", c.ClientID)
	if len(scopes) > 0 {
		body.Set("scope", ScopesToString(scopes))
	}
	return c.postToken(ctx, body)
}

// postToken posts form-encoded parameters to the token endpoint and
// decodes a TokenResponse.
func (c *Client) postToken(ctx context.Context, body url.Values) (TokenResponse, error) {
	var out TokenResponse
	if err := c.postForm(ctx, body, &out); err != nil {
		return TokenResponse{}, err
	}
	return out, nil
}

// postForm sends body to TokenEndpoint as application/x-www-form-
// urlencoded and decodes the JSON response. On non-2xx, parses the
// OAuth 2.0 error body per RFC 6749 §5.2 and returns it as an *Error.
func (c *Client) postForm(ctx context.Context, body url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenEndpoint, strings.NewReader(body.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if c.ClientSecret != "" {
		req.SetBasicAuth(c.ClientID, c.ClientSecret)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("mcxauth: POST %s: %w", c.TokenEndpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return c.decodeError(resp)
}

func (c *Client) decodeError(resp *http.Response) error {
	const max = 4 << 10
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, max))
	var e Error
	if jsonErr := json.Unmarshal(raw, &e); jsonErr == nil && e.Code != "" {
		e.HTTPStatus = resp.StatusCode
		return &e
	}
	return fmt.Errorf("mcxauth: %d %s (unparseable body: %q)", resp.StatusCode, resp.Status, raw)
}

// Error is the OAuth 2.0 error body per RFC 6749 §5.2.
type Error struct {
	HTTPStatus       int    `json:"-"`
	Code             string `json:"error"`
	Description      string `json:"error_description,omitempty"`
	URI              string `json:"error_uri,omitempty"`
}

func (e *Error) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("mcxauth: %d %s: %s", e.HTTPStatus, e.Code, e.Description)
	}
	return fmt.Sprintf("mcxauth: %d %s", e.HTTPStatus, e.Code)
}
