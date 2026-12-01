// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
)

func do(t *testing.T, h http.Handler, method, path, body, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// TestGMSAndCMS — affiliate, list, resolve an alias, all through the
// HTTP surface backed by the shared registry.
func TestGMSAndCMS(t *testing.T) {
	reg := mcgroup.New()
	h := New(reg, nil).Handler()

	// CMS: bind a functional alias.
	if w := do(t, h, http.MethodPost, "/cms/aliases",
		`{"alias":"sip:driver.4711@rail","mcServiceId":"sip:cab.101@rail"}`, ""); w.Code != http.StatusNoContent {
		t.Fatalf("bind alias = %d, want 204", w.Code)
	}
	// CMS: resolve it.
	w := do(t, h, http.MethodGet, "/cms/resolve?uri=sip:driver.4711@rail", "", "")
	var res struct {
		MCServiceID string `json:"mcServiceId"`
		Resolved    bool   `json:"resolved"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if !res.Resolved || res.MCServiceID != "sip:cab.101@rail" {
		t.Fatalf("resolve = %+v, want cab.101 resolved", res)
	}

	// GMS: affiliate the cab unit to the fire group.
	if w := do(t, h, http.MethodPost, "/gms/affiliations",
		`{"mcServiceId":"sip:cab.101@rail","group":"sip:group.fire@rail"}`, ""); w.Code != http.StatusNoContent {
		t.Fatalf("affiliate = %d, want 204", w.Code)
	}
	// Backing registry reflects it (the state the VAS enforces).
	if !reg.IsAffiliated("sip:cab.101@rail", "sip:group.fire@rail") {
		t.Fatalf("registry not updated by GMS affiliate")
	}
	// GMS: list groups.
	w = do(t, h, http.MethodGet, "/gms/affiliations?svc=sip:cab.101@rail", "", "")
	var lst struct {
		Groups []string `json:"groups"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &lst)
	if len(lst.Groups) != 1 || lst.Groups[0] != "sip:group.fire@rail" {
		t.Fatalf("groups = %v, want [fire]", lst.Groups)
	}

	// GMS: de-affiliate.
	do(t, h, http.MethodPost, "/gms/deaffiliations",
		`{"mcServiceId":"sip:cab.101@rail","group":"sip:group.fire@rail"}`, "")
	if reg.IsAffiliated("sip:cab.101@rail", "sip:group.fire@rail") && len(reg.Groups("sip:cab.101@rail")) > 0 {
		t.Fatalf("de-affiliate did not take effect")
	}
}

type fakeAuth struct{ token string }

func (a fakeAuth) Authorize(_ context.Context, bearer string) error {
	if bearer != a.token {
		return errors.New("bad token")
	}
	return nil
}

// TestTokenGate — with an IdMS token gate, requests need a valid
// bearer (TS 33.180 §5.1.3).
func TestTokenGate(t *testing.T) {
	h := New(mcgroup.New(), fakeAuth{token: "good"}).Handler()

	if w := do(t, h, http.MethodGet, "/cms/resolve?uri=x", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token = %d, want 401", w.Code)
	}
	if w := do(t, h, http.MethodGet, "/cms/resolve?uri=x", "", "bad"); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad token = %d, want 401", w.Code)
	}
	if w := do(t, h, http.MethodGet, "/cms/resolve?uri=x", "", "good"); w.Code != http.StatusOK {
		t.Fatalf("good token = %d, want 200", w.Code)
	}
}
