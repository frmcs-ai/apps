// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func newTestServer(t *testing.T) (*Server, *Store, *httptest.Server) {
	t.Helper()
	store := NewStore()
	srv := NewServer(store, AllKinds())
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return srv, store, ts
}

func httpDo(t *testing.T, method, url string, body []byte, headers map[string]string) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}

func TestServerGroupDocumentCRUD(t *testing.T) {
	_, _, ts := newTestServer(t)

	g := validGroupConfig("sip:alpha@mcx.example.org")
	body, err := g.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	sel := GroupSelector(g.GroupID)
	url := ts.URL + "/" + sel

	// GET before creation: not-found.
	resp := httpDo(t, http.MethodGet, url, nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET before PUT: expected 404, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// PUT creates it: 201, with an ETag.
	resp = httpDo(t, http.MethodPut, url, body, nil)
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("PUT create: expected 201, got %d: %s", resp.StatusCode, b)
	}
	etag1 := resp.Header.Get("ETag")
	resp.Body.Close()
	if etag1 == "" {
		t.Fatal("PUT response carries no ETag")
	}

	// GET retrieves the whole document.
	resp = httpDo(t, http.MethodGet, url, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET: expected 200, got %d", resp.StatusCode)
	}
	gotBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	got, err := ParseGroupConfigDocument(gotBody)
	if err != nil {
		t.Fatalf("parse GET body: %v", err)
	}
	if got.GroupID != g.GroupID {
		t.Fatalf("GET returned the wrong document: %+v", got)
	}

	// GET a named subset.
	resp = httpDo(t, http.MethodGet, url+partMarker+"members", nil, nil)
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET members subset: expected 200, got %d: %s", resp.StatusCode, b)
	}
	sub, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if len(sub) == 0 {
		t.Fatal("members subset is empty")
	}

	// GET an unknown named subset is a 404 with an xcap-error body.
	resp = httpDo(t, http.MethodGet, url+partMarker+"no-such-part", nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET unknown subset: expected 404, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// PUT with a stale If-Match is refused 412 and does not overwrite.
	resp = httpDo(t, http.MethodPut, url, body, map[string]string{"If-Match": `"999"`})
	if resp.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("stale conditional PUT: expected 412, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// PUT with the correct If-Match replaces it: 200, new ETag.
	g.DisplayName = "Alpha Renamed"
	body2, _ := g.Marshal()
	resp = httpDo(t, http.MethodPut, url, body2, map[string]string{"If-Match": etag1})
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("conditional PUT with the correct ETag: expected 200, got %d: %s", resp.StatusCode, b)
	}
	etag2 := resp.Header.Get("ETag")
	resp.Body.Close()
	if etag2 == etag1 {
		t.Fatal("ETag did not change across the replace")
	}

	// DELETE removes it.
	resp = httpDo(t, http.MethodDelete, url, nil, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE: expected 204, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = httpDo(t, http.MethodGet, url, nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET after DELETE: expected 404, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// DELETE again: not-found, not a silent no-op success.
	resp = httpDo(t, http.MethodDelete, url, nil, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("second DELETE: expected 404, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestServerCrossDocumentValidationOverHTTP(t *testing.T) {
	_, _, ts := newTestServer(t)

	temp := validGroupConfig("sip:temp@mcx.example.org")
	temp.ConstituentGroupIDs = []string{"sip:alpha@mcx.example.org"}
	body, _ := temp.Marshal()

	// PUT a regroup document naming an unregistered constituent group: 409.
	resp := httpDo(t, http.MethodPut, ts.URL+"/"+GroupSelector(temp.GroupID), body, nil)
	if resp.StatusCode != http.StatusConflict {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 409 for an unregistered constituent group, got %d: %s", resp.StatusCode, b)
	}
	resp.Body.Close()

	// Register the constituent group; the same PUT now succeeds.
	alpha := validGroupConfig("sip:alpha@mcx.example.org")
	alphaBody, _ := alpha.Marshal()
	resp = httpDo(t, http.MethodPut, ts.URL+"/"+GroupSelector(alpha.GroupID), alphaBody, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT constituent group: expected 201, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = httpDo(t, http.MethodPut, ts.URL+"/"+GroupSelector(temp.GroupID), body, nil)
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 201 once the constituent group exists, got %d: %s", resp.StatusCode, b)
	}
	resp.Body.Close()
}

func TestServerChangeNotification(t *testing.T) {
	srv, _, ts := newTestServer(t)

	var mu sync.Mutex
	var received []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		received = append(received, string(b))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer hook.Close()

	g := validGroupConfig("sip:alpha@mcx.example.org")
	sel := GroupSelector(g.GroupID)
	srv.Subscribe(sel, hook.URL)

	body, _ := g.Marshal()
	resp := httpDo(t, http.MethodPut, ts.URL+"/"+sel, body, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("PUT: expected 201, got %d", resp.StatusCode)
	}
	resp.Body.Close()
	srv.drainNotifications()

	mu.Lock()
	n := len(received)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("expected exactly one notification after PUT, got %d", n)
	}

	resp = httpDo(t, http.MethodDelete, ts.URL+"/"+sel, nil, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE: expected 204, got %d", resp.StatusCode)
	}
	resp.Body.Close()
	srv.drainNotifications()

	mu.Lock()
	n = len(received)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("expected a second notification after DELETE, got %d", n)
	}
}

func TestServerUnknownAUID(t *testing.T) {
	_, _, ts := newTestServer(t)
	resp := httpDo(t, http.MethodGet, ts.URL+"/org.example.not-registered/global/x", nil, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for an unknown AUID, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}
