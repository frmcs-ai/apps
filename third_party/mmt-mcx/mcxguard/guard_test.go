// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxguard

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxauth"
)

const (
	testIssuer   = "https://idms.public-safety.example"
	testAudience = "mcptt.control-room.example"
	testKID      = "idms-key-1"
)

// idms is a minimal stand-in for the identity management server: it
// signs tokens with a key it publishes at a JWKS endpoint, which is
// all a resource server ever sees of an IdMS.
type idms struct {
	priv *ecdsa.PrivateKey
	srv  *httptest.Server
	// down, when set, makes the JWKS endpoint fail, which is how a
	// real outage reaches the guard.
	down bool
}

func newIDMS(t *testing.T) *idms {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	i := &idms{priv: priv}
	i.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if i.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		x := leftPad(priv.X.Bytes(), 32)
		y := leftPad(priv.Y.Bytes(), 32)
		_ = json.NewEncoder(w).Encode(mcxauth.JWKS{Keys: []mcxauth.JWK{{
			Kty: "EC", Kid: testKID, Alg: "ES256", Crv: "P-256",
			X: base64.RawURLEncoding.EncodeToString(x),
			Y: base64.RawURLEncoding.EncodeToString(y),
		}}})
	}))
	t.Cleanup(i.srv.Close)
	return i
}

func (i *idms) mint(t *testing.T, claims map[string]any) string {
	t.Helper()
	hdr, _ := json.Marshal(map[string]any{"alg": "ES256", "typ": "JWT", "kid": testKID})
	body, _ := json.Marshal(claims)
	signing := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(body)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, i.priv, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := append(leftPad(r.Bytes(), 32), leftPad(s.Bytes(), 32)...)
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// good is a token this service should accept.
func (i *idms) good(t *testing.T) string {
	return i.mint(t, map[string]any{
		"iss":       testIssuer,
		"aud":       testAudience,
		"sub":       "dispatcher-7",
		"exp":       time.Now().Add(time.Hour).Unix(),
		"iat":       time.Now().Unix(),
		"scope":     string(mcxauth.ScopePTTService) + " " + string(mcxauth.ScopeOpenID),
		"client_id": "console",
		"mcptt_id":  "sip:dispatcher7@mcptt.example",
	})
}

func leftPad(b []byte, n int) []byte {
	if len(b) >= n {
		return b
	}
	out := make([]byte, n)
	copy(out[n-len(b):], b)
	return out
}

func guardFor(t *testing.T, i *idms) *Guard {
	t.Helper()
	g, err := New(Config{
		Issuer:   testIssuer,
		Audience: testAudience,
		JWKSURL:  i.srv.URL,
		HTTP:     i.srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// reached records whether the protected operation actually ran. Every
// refusal case must leave it false: an operation that runs and then
// reports 401 has already changed the system.
func protectedHandler(reached *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*reached = true
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestNewRefusesEveryIncompleteConfiguration(t *testing.T) {
	full := Config{Issuer: testIssuer, Audience: testAudience, JWKSURL: "https://idms.example/jwks"}
	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"no issuer", func(c *Config) { c.Issuer = "" }, "Issuer"},
		{"no audience", func(c *Config) { c.Audience = "" }, "Audience"},
		{"no jwks url", func(c *Config) { c.JWKSURL = "" }, "JWKSURL"},
		{"whitespace is not a value", func(c *Config) { c.Audience = "   " }, "Audience"},
		{"nothing at all", func(c *Config) { *c = Config{} }, "Issuer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := full
			tc.mutate(&cfg)
			g, err := New(cfg)
			if err == nil {
				t.Fatalf("New accepted an incomplete configuration; guard=%+v", g)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error must name the missing field %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestAcceptsAProperToken(t *testing.T) {
	i := newIDMS(t)
	var reached bool
	h := guardFor(t, i).Protect(protectedHandler(&reached), mcxauth.ScopePTTService)

	r := httptest.NewRequest(http.MethodPost, "/call", nil)
	r.Header.Set("Authorization", "Bearer "+i.good(t))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusNoContent || !reached {
		t.Fatalf("code=%d reached=%v body=%s", w.Code, reached, w.Body)
	}
	if got := w.Header().Get("X-MCX-Authentication"); got != "verified" {
		t.Fatalf("X-MCX-Authentication=%q", got)
	}
}

func TestTheHandlerLearnsWhoActed(t *testing.T) {
	i := newIDMS(t)
	var sub, mcpttID string
	var had bool
	h := guardFor(t, i).Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c mcxauth.AccessTokenClaims
		c, had = ClaimsFrom(r.Context())
		sub, mcpttID = c.Subject, c.MCPTTID
	}), mcxauth.ScopePTTService)

	r := httptest.NewRequest(http.MethodPost, "/call", nil)
	r.Header.Set("Authorization", "Bearer "+i.good(t))
	h.ServeHTTP(httptest.NewRecorder(), r)

	if !had || sub != "dispatcher-7" || mcpttID != "sip:dispatcher7@mcptt.example" {
		t.Fatalf("claims not delivered: had=%v sub=%q mcptt_id=%q", had, sub, mcpttID)
	}
}

func TestRefusalsNeverRunTheOperation(t *testing.T) {
	i := newIDMS(t)
	now := time.Now()

	other := newIDMS(t) // a second IdMS, whose keys this service does not trust

	cases := []struct {
		name       string
		authHeader func(t *testing.T) string
		wantIn     string
	}{
		{"no credential at all", func(*testing.T) string { return "" },
			"requires a bearer access token"},
		{"not a bearer scheme", func(*testing.T) string { return "Basic Zm9vOmJhcg==" },
			"not a Bearer credential"},
		{"empty bearer", func(*testing.T) string { return "Bearer " },
			"is not a Bearer credential"},
		{"not a JWT", func(*testing.T) string { return "Bearer not.a.token" },
			"mcxauth"},
		{"minted by an issuer we do not trust", func(t *testing.T) string {
			return "Bearer " + other.mint(t, map[string]any{
				"iss": testIssuer, "aud": testAudience,
				"exp": now.Add(time.Hour).Unix(), "scope": string(mcxauth.ScopePTTService)})
		}, "signature verification failed"},
		{"iss is a different issuer", func(t *testing.T) string {
			return "Bearer " + i.mint(t, map[string]any{
				"iss": "https://idms.someone-else.example", "aud": testAudience,
				"exp": now.Add(time.Hour).Unix(), "scope": string(mcxauth.ScopePTTService)})
		}, "is not the trusted issuer"},
		{"addressed to another service", func(t *testing.T) string {
			return "Bearer " + i.mint(t, map[string]any{
				"iss": testIssuer, "aud": "kms.control-room.example",
				"exp": now.Add(time.Hour).Unix(), "scope": string(mcxauth.ScopePTTService)})
		}, "does not include this service"},
		{"expired", func(t *testing.T) string {
			return "Bearer " + i.mint(t, map[string]any{
				"iss": testIssuer, "aud": testAudience,
				"exp": now.Add(-time.Minute).Unix(), "scope": string(mcxauth.ScopePTTService)})
		}, "expired at"},
		{"never expires", func(t *testing.T) string {
			return "Bearer " + i.mint(t, map[string]any{
				"iss": testIssuer, "aud": testAudience,
				"scope": string(mcxauth.ScopePTTService)})
		}, "never expires"},
		{"not valid yet", func(t *testing.T) string {
			return "Bearer " + i.mint(t, map[string]any{
				"iss": testIssuer, "aud": testAudience,
				"exp": now.Add(time.Hour).Unix(), "nbf": now.Add(time.Hour).Unix(),
				"scope": string(mcxauth.ScopePTTService)})
		}, "not valid before"},
		{"lacks the scope this operation needs", func(t *testing.T) string {
			return "Bearer " + i.mint(t, map[string]any{
				"iss": testIssuer, "aud": testAudience,
				"exp": now.Add(time.Hour).Unix(), "scope": string(mcxauth.ScopeLocationMgmt)})
		}, "is required for this operation"},
		{"unsigned, alg none", func(t *testing.T) string {
			hdr, _ := json.Marshal(map[string]any{"alg": "none", "kid": testKID})
			body, _ := json.Marshal(map[string]any{
				"iss": testIssuer, "aud": testAudience,
				"exp": now.Add(time.Hour).Unix(), "scope": string(mcxauth.ScopePTTService)})
			return "Bearer " + base64.RawURLEncoding.EncodeToString(hdr) + "." +
				base64.RawURLEncoding.EncodeToString(body) + "."
		}, "not allowed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var reached bool
			h := guardFor(t, i).Protect(protectedHandler(&reached), mcxauth.ScopePTTService)
			r := httptest.NewRequest(http.MethodPost, "/call", nil)
			if v := tc.authHeader(t); v != "" {
				r.Header.Set("Authorization", v)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)

			if reached {
				t.Fatal("the protected operation ran despite the refusal")
			}
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("code=%d, want 401; body=%s", w.Code, w.Body)
			}
			if !strings.Contains(w.Body.String(), tc.wantIn) {
				t.Fatalf("refusal must say why; want %q in %s", tc.wantIn, w.Body)
			}
			ch := w.Header().Get("WWW-Authenticate")
			if !strings.Contains(ch, "Bearer ") || !strings.Contains(ch, string(mcxauth.ScopePTTService)) {
				t.Fatalf("challenge must name the scope needed, got %q", ch)
			}
		})
	}
}

// An outage of the identity service must not be reported as a bad
// credential. This is the case an operator meets at the worst moment,
// and a 401 sends them to re-issue credentials that were never wrong.
func TestIdentityServiceOutageIsNotBlamedOnTheCaller(t *testing.T) {
	i := newIDMS(t)
	token := i.good(t)
	i.down = true

	var reached bool
	h := guardFor(t, i).Protect(protectedHandler(&reached), mcxauth.ScopePTTService)
	r := httptest.NewRequest(http.MethodPost, "/call", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if reached {
		t.Fatal("the operation ran while the guard could not check any credential")
	}
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("code=%d, want 503; body=%s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), i.srv.URL) {
		t.Fatalf("the 503 must name the endpoint that failed; body=%s", w.Body)
	}
	if got := w.Header().Get("X-MCX-Authentication"); got != "unavailable" {
		t.Fatalf("X-MCX-Authentication=%q", got)
	}
}

func TestNotDeployedIsAllowedButNeverSilent(t *testing.T) {
	if _, err := NotDeployed("   "); err == nil {
		t.Fatal("running unauthenticated was accepted without a reason")
	}
	g, err := NotDeployed("bench rig on an isolated segment, no IdMS in reach")
	if err != nil {
		t.Fatal(err)
	}
	if g.Verifies() {
		t.Fatal("a not-deployed guard reported that it verifies")
	}

	var reached bool
	h := g.Protect(protectedHandler(&reached), mcxauth.ScopePTTService)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/call", nil))

	if !reached || w.Code != http.StatusNoContent {
		t.Fatalf("code=%d reached=%v", w.Code, reached)
	}
	if got := w.Header().Get("X-MCX-Authentication"); got != "not-deployed" {
		t.Fatalf("every response must disclose it; header=%q", got)
	}
	st := g.Status()
	if st["unauthenticated"] != true || !strings.Contains(st["reason"].(string), "bench rig") {
		t.Fatalf("status must disclose the state and the reason: %#v", st)
	}

	// The handler must be able to tell that it was given no identity,
	// rather than receive a blank one it might record as a caller.
	g.Protect(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, ok := ClaimsFrom(r.Context()); ok {
			t.Error("an unauthenticated request carried claims")
		}
	}), mcxauth.ScopePTTService).ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequest(http.MethodPost, "/call", nil))
}

func TestStatusOfAVerifyingGuardDisclosesWhatItDoesNotDo(t *testing.T) {
	i := newIDMS(t)
	st := guardFor(t, i).Status()
	if st["unauthenticated"] != false || st["issuer"] != testIssuer || st["audience"] != testAudience {
		t.Fatalf("status=%#v", st)
	}
	gaps, _ := st["not_implemented"].([]string)
	if len(gaps) == 0 {
		t.Fatal("a guarded service must still say what its guard does not cover")
	}
	joined := strings.Join(gaps, " | ")
	for _, want := range []string{"revocation", "per-object", "transport"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("status must disclose %q; got %s", want, joined)
		}
	}
	// A guard that was never built is a defect, not a deployment mode.
	var none *Guard
	if s := none.Status(); !strings.Contains(s["authentication"].(string), "BROKEN") {
		t.Fatalf("nil guard status=%#v", s)
	}
}

func TestAnOperationMustNameItsScope(t *testing.T) {
	i := newIDMS(t)
	defer func() {
		if recover() == nil {
			t.Fatal("Protect accepted an operation with no scope")
		}
	}()
	guardFor(t, i).Protect(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
}
