// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClient_ExchangeAuthCode(t *testing.T) {
	var gotForm map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Fatalf("method: %s", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
			t.Fatalf("Content-Type: %q", got)
		}
		// Basic auth should NOT be present for PKCE-only client.
		if _, _, ok := r.BasicAuth(); ok {
			t.Fatal("unexpected Basic auth on public client")
		}
		_ = r.ParseForm()
		gotForm = map[string]string{
			"grant_type":    r.Form.Get("grant_type"),
			"code":          r.Form.Get("code"),
			"client_id":     r.Form.Get("client_id"),
			"redirect_uri":  r.Form.Get("redirect_uri"),
			"code_verifier": r.Form.Get("code_verifier"),
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(TokenResponse{
			AccessToken:  "access-xyz",
			TokenType:    "Bearer",
			ExpiresIn:    3600,
			IDToken:      "id-abc",
			RefreshToken: "refresh-123",
		})
	}))
	defer srv.Close()

	c := &Client{TokenEndpoint: srv.URL, ClientID: "native-mcptt", HTTP: srv.Client()}
	out, err := c.ExchangeAuthCode(context.Background(), "authcode-xyz", "https://mcptt.example.com/cb", "verifier-1")
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"grant_type":    "authorization_code",
		"code":          "authcode-xyz",
		"client_id":     "native-mcptt",
		"redirect_uri":  "https://mcptt.example.com/cb",
		"code_verifier": "verifier-1",
	}
	for k, v := range want {
		if gotForm[k] != v {
			t.Errorf("form[%q] = %q, want %q", k, gotForm[k], v)
		}
	}
	if out.AccessToken != "access-xyz" || out.RefreshToken != "refresh-123" {
		t.Fatalf("token response: %+v", out)
	}
}

func TestClient_RefreshToken_WithSecret(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "svc" || p != "s3cret" {
			t.Fatalf("basic auth: ok=%v user=%q", ok, u)
		}
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" {
			t.Fatalf("grant_type: %q", r.Form.Get("grant_type"))
		}
		if r.Form.Get("scope") != "openid 3gpp:mc:ptt_service" {
			t.Fatalf("scope: %q", r.Form.Get("scope"))
		}
		_ = json.NewEncoder(w).Encode(TokenResponse{AccessToken: "fresh", TokenType: "Bearer"})
	}))
	defer srv.Close()

	c := &Client{TokenEndpoint: srv.URL, ClientID: "svc", ClientSecret: "s3cret", HTTP: srv.Client()}
	out, err := c.RefreshToken(context.Background(), "old-refresh", []Scope{ScopeOpenID, ScopePTTService})
	if err != nil {
		t.Fatal(err)
	}
	if out.AccessToken != "fresh" {
		t.Fatalf("AccessToken: %q", out.AccessToken)
	}
}

func TestClient_ExchangeToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != GrantTypeTokenExchange {
			t.Fatalf("grant_type: %q", r.Form.Get("grant_type"))
		}
		if r.Form.Get("subject_token_type") != TokenTypeJWT {
			t.Fatalf("subject_token_type: %q", r.Form.Get("subject_token_type"))
		}
		if r.Form.Get("resource") != "https://partner.idms/token" {
			t.Fatalf("resource: %q", r.Form.Get("resource"))
		}
		_ = json.NewEncoder(w).Encode(TokenExchangeResponse{
			AccessToken:     "sec-token-jwt",
			IssuedTokenType: TokenTypeJWT,
			TokenType:       "bearer",
			ExpiresIn:       600,
		})
	}))
	defer srv.Close()

	c := &Client{TokenEndpoint: srv.URL, ClientID: "svc", HTTP: srv.Client()}
	out, err := c.ExchangeToken(context.Background(), "subject-jwt", "https://partner.idms/token")
	if err != nil {
		t.Fatal(err)
	}
	if out.AccessToken != "sec-token-jwt" || out.IssuedTokenType != TokenTypeJWT {
		t.Fatalf("%+v", out)
	}
}

func TestClient_OAuthErrorResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":             "invalid_grant",
			"error_description": "PKCE verifier did not match",
		})
	}))
	defer srv.Close()

	c := &Client{TokenEndpoint: srv.URL, ClientID: "svc", HTTP: srv.Client()}
	_, err := c.RefreshToken(context.Background(), "bad", nil)
	if err == nil {
		t.Fatal("expected error")
	}
	oe, ok := err.(*Error)
	if !ok {
		t.Fatalf("wrong error type: %T", err)
	}
	if oe.HTTPStatus != 400 || oe.Code != "invalid_grant" {
		t.Fatalf("err: %+v", oe)
	}
	if !strings.Contains(oe.Error(), "PKCE verifier") {
		t.Fatalf("Error(): %s", oe.Error())
	}
}
