// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package copilot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeLLM is an OpenAI-compatible /chat/completions that answers with
// a canned JSON content.
func fakeLLM(t *testing.T, content string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["model"] != "test-model" || req["response_format"] == nil {
			t.Errorf("request %v", req)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "test-model", "choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 5}})
	}))
}

func corpusDir(t *testing.T) string {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "corpus.json"), []byte(`{"domain":"railway-occ","persona":"You are the OCC copilot.","actions":[{"name":"advisory","service":"advisory-messaging","endpoint":"/advisory","fields":["kind","text","targets"],"description":"driver advisory"}]}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "sections.md"), []byte("# Sections\nS12: km 20-25, controller north"), 0o644)
	return dir
}

func TestNotDeployedAndConfig(t *testing.T) {
	if _, err := NewClient(ClientConfig{}); err != ErrNotDeployed {
		t.Fatal(err)
	}
	if _, err := NewClient(ClientConfig{Provider: "nim"}); err == nil || !strings.Contains(err.Error(), "base URL") {
		t.Fatalf("nim without base URL must fail: %v", err)
	}
	if _, err := NewClient(ClientConfig{Provider: "openai"}); err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("cloud without key must fail: %v", err)
	}
	c, err := LoadCorpus(corpusDir(t))
	if err != nil || len(c.Documents) != 1 {
		t.Fatal(err)
	}
	rt, _ := New(Config{Corpus: c})
	if rt.Deployed() {
		t.Fatal("no client = not deployed")
	}
	if _, err := rt.Summarise(context.Background(), nil, nil); err != ErrNotDeployed {
		t.Fatal(err)
	}
	if rt.Snapshot()["llm"] != "not deployed" {
		t.Fatal(rt.Snapshot())
	}
}

func TestProposeAndGate(t *testing.T) {
	srv := fakeLLM(t, "```json\n{\"proposals\":[{\"action\":\"advisory\",\"body\":{\"kind\":\"critical\",\"text\":\"Stop at S12\",\"targets\":[\"fa:S12\"]},\"rationale\":[\"derailment reported\"]},{\"action\":\"launch-drone\",\"body\":{}},{\"action\":\"advisory\",\"body\":{\"kind\":\"critical\"}}]}\n```")
	defer srv.Close()
	client, err := NewClient(ClientConfig{Provider: "custom", BaseURL: srv.URL + "/v1", Model: "test-model"})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := LoadCorpus(corpusDir(t))
	now := time.Unix(1_700_000_000, 0)
	rt, _ := New(Config{Client: client, Corpus: c, ProposalTTL: time.Minute, Now: func() time.Time { return now }})
	accepted, refused, err := rt.Propose(context.Background(), "tms-T1", map[string]any{"kind": "derailment"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(accepted) != 1 || len(refused) != 2 || accepted[0].Service != "advisory-messaging" || accepted[0].Source != "test-model" {
		t.Fatalf("accepted %v refused %v", accepted, refused)
	}
	if _, err := rt.Gate.Approve(accepted[0].ID, ""); err == nil {
		t.Fatal("approval without an operator must be refused")
	}
	p, err := rt.Gate.Approve(accepted[0].ID, "occ-1")
	if err != nil || p.State != StateApproved || p.DecidedBy != "occ-1" {
		t.Fatal(err, p)
	}
	if _, err := rt.Gate.Approve(accepted[0].ID, "occ-2"); err == nil {
		t.Fatal("double approval must be refused")
	}
	rt.Gate.MarkDispatched(p.ID, map[string]any{"ok": true})
	if got, _ := rt.Gate.Get(p.ID); got.State != StateDispatched {
		t.Fatal(got)
	}
	// expiry
	q := rt.Gate.Add(Proposal{Action: "advisory"})
	now = now.Add(2 * time.Minute)
	if len(rt.Gate.Pending()) != 0 {
		t.Fatal("stale proposal must expire")
	}
	if _, err := rt.Gate.Reject(q.ID, "occ-1"); err == nil {
		t.Fatal("expired proposal cannot be decided")
	}
	srv2 := fakeLLM(t, `{"summary":"A wagon derailed at S12.","correlation":["advisory adv-7"]}`)
	defer srv2.Close()
	client2, _ := NewClient(ClientConfig{Provider: "custom", BaseURL: srv2.URL + "/v1", Model: "test-model"})
	rt2, _ := New(Config{Client: client2, Corpus: c})
	s, err := rt2.Summarise(context.Background(), map[string]any{"kind": "derailment"}, []string{"adv-7"})
	if err != nil || s.Summary == "" || len(s.Correlation) != 1 || s.Model != "test-model" {
		t.Fatal(err, s)
	}
}
