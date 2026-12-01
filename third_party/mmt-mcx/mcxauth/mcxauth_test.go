// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestScopes_RoundTrip(t *testing.T) {
	in := []Scope{ScopeOpenID, ScopePTTService, ScopePTTKeyMgmt}
	raw := ScopesToString(in)
	if raw != "openid 3gpp:mc:ptt_service 3gpp:mc:ptt_key_management_service" {
		t.Fatalf("encode: %q", raw)
	}
	out := ScopesOfString(raw)
	if len(out) != 3 || out[0] != ScopeOpenID || out[1] != ScopePTTService {
		t.Fatalf("decode: %v", out)
	}
	if !Contains(out, ScopePTTKeyMgmt) {
		t.Fatal("Contains failed")
	}
}

func TestParseIDToken(t *testing.T) {
	claims := IDTokenClaims{
		Issuer:   "https://idms.example.com",
		Subject:  "user-123",
		Audience: "frmcs-client",
		Expires:  1800000000,
		IssuedAt: 1799993000,
		MCPTTID:  "sip:driver@mcptt.example.com",
	}
	jwt := makeJWT(t, claims)

	got, err := ParseIDToken(jwt)
	if err != nil {
		t.Fatal(err)
	}
	if got != claims {
		t.Fatalf("got %+v want %+v", got, claims)
	}
}

func TestParseAccessToken_ScopesHelper(t *testing.T) {
	claims := AccessTokenClaims{
		Expires:  1800000000,
		Scope:    "openid 3gpp:mc:ptt_service 3gpp:mc:ptt_key_management_service",
		ClientID: "native-mcptt",
		MCPTTID:  "sip:driver@mcptt.example.com",
	}
	jwt := makeJWT(t, claims)

	got, err := ParseAccessToken(jwt)
	if err != nil {
		t.Fatal(err)
	}
	scopes := got.Scopes()
	if len(scopes) != 3 {
		t.Fatalf("expected 3 scopes, got %v", scopes)
	}
	if !Contains(scopes, ScopePTTService) {
		t.Fatal("ptt_service missing")
	}
}

func TestParseJWT_Errors(t *testing.T) {
	if _, err := ParseIDToken("not-a-jwt"); err == nil {
		t.Fatal("expected segment-count error")
	}
	if _, err := ParseIDToken("a.b.c"); err == nil {
		t.Fatal("expected payload decode error")
	}
}

func TestAuthRequest_URL(t *testing.T) {
	pkce := PKCECodes{Verifier: "ver", Challenge: "chal"}
	req := AuthRequest{
		ResponseType:        "code",
		ClientID:            "native-mcptt",
		Scopes:              []Scope{ScopeOpenID, ScopePTTService},
		RedirectURI:         "https://mcptt.example.com/cb",
		State:               "abc123",
		ACRValues:           []string{ACRPassword},
		CodeChallenge:       pkce.Challenge,
		CodeChallengeMethod: "S256",
	}
	got, err := req.URL("https://idms.example.com/as/authorization.oauth2")
	if err != nil {
		t.Fatal(err)
	}
	// Parse and check salient params — map encoding order varies.
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("response_type") != "code" {
		t.Fatal("response_type")
	}
	if q.Get("scope") != "openid 3gpp:mc:ptt_service" {
		t.Fatalf("scope: %q", q.Get("scope"))
	}
	if q.Get("code_challenge_method") != "S256" {
		t.Fatal("code_challenge_method")
	}
	if q.Get("acr_values") != ACRPassword {
		t.Fatalf("acr_values: %q", q.Get("acr_values"))
	}
}

func TestPKCE_S256(t *testing.T) {
	p, err := NewPKCECodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Verifier) < 43 {
		t.Fatalf("verifier too short: %d", len(p.Verifier))
	}
	// The challenge must equal base64url(SHA-256(verifier)) per RFC 7636.
	sum := sha256.Sum256([]byte(p.Verifier))
	want := base64.RawURLEncoding.EncodeToString(sum[:])
	if p.Challenge != want {
		t.Fatalf("challenge mismatch\n got  %s\n want %s", p.Challenge, want)
	}
}

// makeJWT builds an unsigned JWT (signature segment is a fixed
// placeholder) suitable for exercising the claim parser.
func makeJWT(t *testing.T, claims any) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	body, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	payload := base64.RawURLEncoding.EncodeToString(body)
	// Use a non-empty base64url "signature" so the segment counter is happy.
	sig := strings.TrimRight(base64.RawURLEncoding.EncodeToString([]byte("sig")), "=")
	return header + "." + payload + "." + sig
}
