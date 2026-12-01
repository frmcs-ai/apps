// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package statusserver

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// stubGuard admits or refuses on command. The real one is
// mmt-mcx/mcxguard; what this package must get right is that a
// mutating route is wrapped at all, and that a service with no guard
// does not start.
type stubGuard struct {
	admit   bool
	state   map[string]any
	wrapped map[string][]string // path-independent record of what it was asked to protect
}

func (g *stubGuard) ProtectScopes(next http.Handler, scopes []string) http.Handler {
	if g.wrapped == nil {
		g.wrapped = map[string][]string{}
	}
	g.wrapped[strings.Join(scopes, " ")] = scopes
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.admit {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (g *stubGuard) Status() map[string]any { return g.state }

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// The rule this package exists to enforce: a service exposing an
// operation that changes something, with nothing in front of it, does
// not start. Every operator surface in this estate once answered any
// caller that could reach the port, and it happened by omission.
func TestAServiceWithMutatingRoutesAndNoGuardDoesNotStart(t *testing.T) {
	err := Server{
		Addr:    freeAddr(t),
		Service: "alerting",
		Mutating: map[string]Protected{
			"/warn": ProtectedFunc(func(http.ResponseWriter, *http.Request) {}, "3gpp:mc:ptt_service"),
		},
	}.Start(context.Background())
	if err == nil {
		t.Fatal("a service with an unguarded mutating route started")
	}
	for _, want := range []string{"alerting", "change the system", "Guard"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal must say what is wrong and where; want %q in: %v", want, err)
		}
	}
}

func TestAMutatingRouteMustNameItsAuthorisation(t *testing.T) {
	err := Server{
		Addr:    freeAddr(t),
		Service: "alerting",
		Guard:   &stubGuard{admit: true},
		Mutating: map[string]Protected{
			"/warn": {Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})},
		},
	}.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "names no authorisation") {
		t.Fatalf("err=%v", err)
	}
}

func TestMutatingRoutesAreWrappedAndReadOnlyOnesAreNot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	g := &stubGuard{admit: false, state: map[string]any{"authentication": "stub", "unauthenticated": false}}
	addr := freeAddr(t)
	err := Server{
		Addr:    addr,
		Service: "alerting",
		Guard:   g,
		Routes: map[string]http.Handler{
			"/sent": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) }),
		},
		Mutating: map[string]Protected{
			"/warn": ProtectedFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("the mutating handler ran for a refused caller")
			}, "3gpp:mc:ptt_service"),
		},
	}.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "http://"+addr+"/healthz")

	if code := get(t, "http://"+addr+"/warn"); code != http.StatusUnauthorized {
		t.Fatalf("mutating route was not guarded: %d", code)
	}
	if code := get(t, "http://"+addr+"/sent"); code != http.StatusOK {
		t.Fatalf("a read-only route must stay reachable: %d", code)
	}
	if _, ok := g.wrapped["3gpp:mc:ptt_service"]; !ok {
		t.Fatalf("the guard was not told which scope the route needs: %#v", g.wrapped)
	}

	// /status must carry the guard's own statement, and a service must
	// not be able to overwrite it with its own Extra field.
	body := getBody(t, "http://"+addr+"/status")
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	auth, _ := out["authentication"].(map[string]any)
	if auth == nil || auth["authentication"] != "stub" {
		t.Fatalf("status did not disclose the guard: %s", body)
	}
}

func TestExtraCannotOverwriteTheAuthenticationStatement(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr := freeAddr(t)
	err := Server{
		Addr:    addr,
		Service: "alerting",
		Guard:   &stubGuard{admit: true, state: map[string]any{"unauthenticated": true, "reason": "bench rig"}},
		Extra:   func() map[string]any { return map[string]any{"authentication": "all good, nothing to see"} },
	}.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "http://"+addr+"/healthz")

	var out map[string]any
	if err := json.Unmarshal(getBody(t, "http://"+addr+"/status"), &out); err != nil {
		t.Fatal(err)
	}
	// The guard's statement is written after Extra precisely so that
	// this cannot happen: a service must not be able to report itself
	// as guarded when it is not.
	if out["authentication"] == "all good, nothing to see" {
		t.Fatal("a service overwrote the guard's disclosure of its own state; the guard's statement must win")
	}
}

func get(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func getBody(t *testing.T, url string) []byte {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitFor(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get(url); err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never came up", url)
}

// A service whose only job is to answer on a port must fail loudly when
// it cannot have that port. This used to be a log line from a
// background goroutine after Start had already returned nil.
func TestABindFailureIsReturnedNotLogged(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	taken := l.Addr().String()

	err = Server{Addr: taken, Service: "alerting"}.Start(ctx)
	if err == nil {
		t.Fatal("Start reported success on a port it could not have")
	}
	for _, want := range []string{"alerting", taken, "cannot listen"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q in: %v", want, err)
		}
	}
}
