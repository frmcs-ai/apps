// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package aibridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestForwarderDisabled(t *testing.T) {
	f := &Forwarder{Name: "warn"}
	res, err := f.Post(context.Background(), map[string]any{"x": 1})
	if err != ErrDisabled {
		t.Fatalf("want ErrDisabled, got %v", err)
	}
	if res != nil {
		t.Fatalf("disabled forwarder returned a response: %s", res)
	}
	if f.Skipped.Value() != 1 || f.Sent.Value() != 0 {
		t.Fatalf("counters wrong: skipped=%d sent=%d",
			f.Skipped.Value(), f.Sent.Value())
	}
}

func TestForwarderPostSuccessAndStats(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if err := DecodeJSON(r, &got); err != nil {
				t.Errorf("decode: %v", err)
			}
			WriteJSON(w, http.StatusOK,
				[]map[string]any{{"target": "sip:x", "sessionId": "s-1"}})
		}))
	defer srv.Close()

	f := &Forwarder{Name: "warn", URL: srv.URL + "/warn"}
	res, err := f.Post(context.Background(),
		map[string]any{"severity": "critical", "text": "t"})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	if got["severity"] != "critical" {
		t.Fatalf("payload not delivered: %v", got)
	}
	if !strings.Contains(string(res), "s-1") {
		t.Fatalf("downstream response not returned: %s", res)
	}
	if f.Sent.Value() != 1 || f.Failed.Value() != 0 {
		t.Fatalf("counters wrong: sent=%d failed=%d",
			f.Sent.Value(), f.Failed.Value())
	}
	stats := f.Stats()
	if stats["sent"].(int64) != 1 {
		t.Fatalf("stats sent wrong: %v", stats)
	}
	if _, ok := stats["lastResponse"]; !ok {
		t.Fatalf("stats missing lastResponse: %v", stats)
	}
}

func TestForwarderDownstreamErrorCounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
	defer srv.Close()

	f := &Forwarder{Name: "advisory", URL: srv.URL}
	if _, err := f.Post(context.Background(), map[string]any{}); err == nil {
		t.Fatal("500 downstream must surface as error")
	}
	if f.Failed.Value() != 1 || f.Sent.Value() != 0 {
		t.Fatalf("counters wrong: failed=%d sent=%d",
			f.Failed.Value(), f.Sent.Value())
	}
}

func TestAppServeRoutesAndStatus(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hits := 0
	app := App{
		Name:  "test-svc",
		Extra: func() map[string]any { return map[string]any{"k": "v"} },
		Routes: map[string]http.Handler{
			"/event": http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					hits++
					WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
				}),
		},
	}
	// Bind a free port by asking the OS, then serve on it.
	probe := httptest.NewServer(http.NewServeMux())
	addr := probe.Listener.Addr().String()
	probe.Close()

	done := make(chan error, 1)
	go func() { done <- app.Serve(ctx, addr, Logger("test-svc")) }()

	var resp *http.Response
	var err error
	for i := 0; i < 50; i++ {
		resp, err = http.Get("http://" + addr + "/status")
		if err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("status never came up: %v", err)
	}
	var status map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	resp.Body.Close()
	if status["service"] != "test-svc" || status["k"] != "v" ||
		status["plane"] != "ai-operator" {
		t.Fatalf("status wrong: %v", status)
	}

	if resp, err = http.Get("http://" + addr + "/event"); err != nil {
		t.Fatalf("event route: %v", err)
	}
	resp.Body.Close()
	if hits != 1 {
		t.Fatalf("event handler not routed")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve returned error: %v", err)
	}
}
