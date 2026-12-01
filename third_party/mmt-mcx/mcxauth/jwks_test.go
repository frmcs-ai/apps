// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestJWT_Verify_ES256(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	kid := "test-key-1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Build JWKS response from the public key.
		xb, yb := priv.X.Bytes(), priv.Y.Bytes()
		// Left-pad to 32 bytes so the base64url is consistent.
		xb = leftPad(xb, 32)
		yb = leftPad(yb, 32)
		set := JWKS{Keys: []JWK{{
			Kty: "EC", Kid: kid, Alg: "ES256", Crv: "P-256",
			X: base64.RawURLEncoding.EncodeToString(xb),
			Y: base64.RawURLEncoding.EncodeToString(yb),
		}}}
		_ = json.NewEncoder(w).Encode(set)
	}))
	defer srv.Close()

	jwt := buildJWT_ES256(t, priv, kid, map[string]any{
		"iss":      "https://idms.example.com",
		"sub":      "user-1",
		"aud":      "frmcs-client",
		"exp":      time.Now().Add(time.Hour).Unix(),
		"iat":      time.Now().Unix(),
		"mcptt_id": "sip:driver@mcptt.example.com",
	})

	v := &Verifier{JWKS: &JWKSClient{JWKSURL: srv.URL, HTTP: srv.Client()}}
	claims, err := v.VerifyIDToken(context.Background(), jwt, "https://idms.example.com", "frmcs-client")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if claims.MCPTTID != "sip:driver@mcptt.example.com" {
		t.Fatalf("mcptt_id: %q", claims.MCPTTID)
	}
}

func TestJWT_Verify_RS256(t *testing.T) {
	priv, _ := rsa.GenerateKey(rand.Reader, 2048)
	kid := "rsa-1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		set := JWKS{Keys: []JWK{{
			Kty: "RSA", Kid: kid, Alg: "RS256",
			N: base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
			E: base64.RawURLEncoding.EncodeToString(encodeE(priv.E)),
		}}}
		_ = json.NewEncoder(w).Encode(set)
	}))
	defer srv.Close()

	jwt := buildJWT_RS256(t, priv, kid, map[string]any{
		"exp":       time.Now().Add(time.Hour).Unix(),
		"scope":     "openid 3gpp:mc:ptt_service",
		"client_id": "svc",
		"mcptt_id":  "sip:ops@mcptt.example.com",
	})

	v := &Verifier{JWKS: &JWKSClient{JWKSURL: srv.URL, HTTP: srv.Client()}}
	tok, err := v.VerifyAccessToken(context.Background(), jwt)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !Contains(tok.Scopes(), ScopePTTService) {
		t.Fatalf("scopes: %v", tok.Scopes())
	}
}

func TestJWT_Reject_AlgNone(t *testing.T) {
	v := &Verifier{JWKS: &JWKSClient{}}
	jwt := unsignedJWT(map[string]any{"alg": "none"}, map[string]any{"sub": "x"})
	if _, _, err := v.Verify(context.Background(), jwt); err == nil {
		t.Fatal("alg=none must be rejected")
	}
}

func TestJWT_Reject_Expired(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	kid := "k"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		xb := leftPad(priv.X.Bytes(), 32)
		yb := leftPad(priv.Y.Bytes(), 32)
		_ = json.NewEncoder(w).Encode(JWKS{Keys: []JWK{{
			Kty: "EC", Kid: kid, Crv: "P-256",
			X: base64.RawURLEncoding.EncodeToString(xb),
			Y: base64.RawURLEncoding.EncodeToString(yb),
		}}})
	}))
	defer srv.Close()

	jwt := buildJWT_ES256(t, priv, kid, map[string]any{
		"exp": time.Now().Add(-time.Hour).Unix(),
	})
	v := &Verifier{JWKS: &JWKSClient{JWKSURL: srv.URL, HTTP: srv.Client()}}
	if _, err := v.VerifyAccessToken(context.Background(), jwt); err == nil {
		t.Fatal("expired token must be rejected")
	}
}

// ─────────────────────────────────────────────────────────────
// helpers
// ─────────────────────────────────────────────────────────────

func buildJWT_ES256(t *testing.T, priv *ecdsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdr := map[string]any{"alg": "ES256", "typ": "JWT", "kid": kid}
	h, _ := json.Marshal(hdr)
	c, _ := json.Marshal(claims)
	signing := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	rb := leftPad(r.Bytes(), 32)
	sb := leftPad(s.Bytes(), 32)
	return signing + "." + base64.RawURLEncoding.EncodeToString(append(rb, sb...))
}

func buildJWT_RS256(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdr := map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid}
	h, _ := json.Marshal(hdr)
	c, _ := json.Marshal(claims)
	signing := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func unsignedJWT(hdr, claims map[string]any) string {
	h, _ := json.Marshal(hdr)
	c, _ := json.Marshal(claims)
	return base64.RawURLEncoding.EncodeToString(h) + "." +
		base64.RawURLEncoding.EncodeToString(c) + ".sig"
}

func leftPad(b []byte, n int) []byte {
	if len(b) >= n {
		return b
	}
	out := make([]byte, n)
	copy(out[n-len(b):], b)
	return out
}

func encodeE(e int) []byte {
	big := new(big.Int).SetInt64(int64(e))
	return big.Bytes()
}
