// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package incidentbridge

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/makemytechnology/mmt-app-commons/incident"
)

// openGuard is the test stand-in for a guard that was configured not to
// verify. It exists so that these tests can exercise the classification
// without an identity management server; it is not a shipped guard.
type openGuard struct{}

func (openGuard) ProtectScopes(next http.Handler, scopes []string) http.Handler {
	if len(scopes) == 0 {
		panic("ProtectScopes reached with no scopes")
	}
	return next
}
func (openGuard) Status() map[string]any { return map[string]any{"authentication": "test stand-in"} }

type testAdapter struct{}

func (testAdapter) Name() string { return "test" }
func (testAdapter) Parse(body []byte) (incident.Incident, bool, error) {
	return incident.Incident{ID: "i1", Kind: "test", Text: string(body)}, false, nil
}

// The case this exists for is the default one: a bridge whose operator
// surface dispatches real calls must not start because nobody said
// anything about who may reach it.
func TestRunRefusesWithoutAGuard(t *testing.T) {
	cfg := &Config{RulesFile: "rules.json", ServicesMap: "a=http://127.0.0.1:1", Intake: "127.0.0.1:0"}
	_, err := Run(context.Background(), cfg, Options{
		Adapters: []incident.Adapter{testAdapter{}},
		Intake:   map[string]string{"/test/incident": "test"},
	}, log.New(io.Discard, "", 0))
	if err == nil {
		t.Fatal("expected a refusal, got none")
	}
	for _, want := range []string{"no Guard was supplied", "/proposals/approve", "intake path"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal must name %q; got: %v", want, err)
		}
	}
}

// Every Options.Intake path creates an incident, so Run must guard all
// of them itself. This asserts it from the outside — through the
// classification /status publishes — because the first version of this
// change registered them with no scope at all, and what caught it was
// the module refusing to start rather than anything in this file.
func TestRunGuardsEveryIntakePath(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(rules, []byte(`{"$schema":"rules-v1","rules":[{"name":"t","source":{"topic":"test/+kind"},"action":{"service":"alerting","endpoint":"/sds","body":{"text":"{{.text}}"}}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b, err := Run(ctx, &Config{RulesFile: rules, ServicesMap: "alerting=http://127.0.0.1:1", Intake: "127.0.0.1:0"}, Options{
		Adapters: []incident.Adapter{testAdapter{}},
		Intake:   map[string]string{"/test/incident": "test"},
		Guard:    openGuard{},
	}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	got, _ := b.Snapshot()["intake"].(map[string]any)
	protected, _ := got["protected"].(map[string][]string)
	if scopes := protected["/test/incident"]; len(scopes) != 1 || scopes[0] != ScopeDataService {
		t.Fatalf("/test/incident must be guarded with %s; /status reports %v", ScopeDataService, got)
	}
	open, _ := got["open"].(map[string]string)
	if _, ok := open["/healthz"]; !ok {
		t.Fatalf("/healthz must be recorded as open with a reason; /status reports %v", got)
	}
}

func TestIntakeRoutesRefusesAnUnclassifiedRoute(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})
	cases := []struct {
		name     string
		register func(r *IntakeRoutes)
		want     string
	}{
		{"protected with no scope", func(r *IntakeRoutes) { r.Protected("/x", h) }, "names no authorisation"},
		{"open with no stated reason", func(r *IntakeRoutes) { r.Open("/x", h, "   ") }, "no stated reason"},
		{"no handler", func(r *IntakeRoutes) { r.Protected("/x", nil, ScopeDataService) }, "no handler"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newIntakeRoutes(http.NewServeMux(), openGuard{}, "test")
			tc.register(r)
			err := r.err()
			if err == nil {
				t.Fatal("expected a refusal, got none")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the refusal must say %q; got: %v", tc.want, err)
			}
		})
	}
}

// A classified route reaches its handler, and the classification is
// what /status reports, so an open intake route is visible from outside
// the process rather than only in the source of the plane that added it.
func TestIntakeRoutesRecordsTheClassification(t *testing.T) {
	mux := http.NewServeMux()
	r := newIntakeRoutes(mux, openGuard{}, "test")
	r.ProtectedFunc("/aml/sms", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("posted")) }, ScopeDataService)
	r.OpenFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }, "liveness only")
	if err := r.err(); err != nil {
		t.Fatalf("classification refused: %v", err)
	}
	if got := r.guarded["/aml/sms"]; len(got) != 1 || got[0] != ScopeDataService {
		t.Fatalf("/aml/sms scopes = %v", got)
	}
	if r.open["/healthz"] != "liveness only" {
		t.Fatalf("/healthz reason = %q", r.open["/healthz"])
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/aml/sms", nil))
	if w.Body.String() != "posted" {
		t.Fatalf("guarded route did not reach its handler: %q", w.Body.String())
	}
}
