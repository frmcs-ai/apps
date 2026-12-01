// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package copilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Corpus is the product's operating knowledge the copilot is grounded
// in: a directory of Markdown / text files (procedures, section
// gazetteer, service catalogue) plus the action vocabulary the plane
// allows. It is loaded once; the copilot cannot invent an action
// outside the vocabulary.
type Corpus struct {
	Domain    string       `json:"domain"`    // "railway-occ" | "public-safety-psap"
	Documents []Document   `json:"documents"` // name + content
	Actions   []ActionSpec `json:"actions"`   // what a proposal may do
	Persona   string       `json:"persona"`   // the system prompt preamble
	MaxChars  int          `json:"max_chars"` // context budget for the documents
}

// Document is one corpus file.
type Document struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// ActionSpec is one permitted action: it binds a name to the service
// endpoint and the body fields the model must fill.
type ActionSpec struct {
	Name        string   `json:"name"`
	Service     string   `json:"service"`
	Endpoint    string   `json:"endpoint"`
	Fields      []string `json:"fields"`      // required body fields
	Description string   `json:"description"` // shown to the model
}

// LoadCorpus reads corpus.json in dir (domain, persona, actions,
// max_chars) and every *.md / *.txt file beside it.
func LoadCorpus(dir string) (*Corpus, error) {
	b, err := os.ReadFile(filepath.Join(dir, "corpus.json"))
	if err != nil {
		return nil, fmt.Errorf("copilot: corpus: %w", err)
	}
	var c Corpus
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("copilot: corpus.json: %w", err)
	}
	if c.Domain == "" || c.Persona == "" || len(c.Actions) == 0 {
		return nil, errors.New("copilot: corpus.json needs domain, persona and at least one action")
	}
	for _, a := range c.Actions {
		if a.Name == "" || a.Service == "" || !strings.HasPrefix(a.Endpoint, "/") {
			return nil, fmt.Errorf("copilot: corpus action %q needs name, service and an endpoint starting with /", a.Name)
		}
	}
	if c.MaxChars <= 0 {
		c.MaxChars = 24000
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !(strings.HasSuffix(n, ".md") || strings.HasSuffix(n, ".txt")) {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		c.Documents = append(c.Documents, Document{Name: n, Content: string(body)})
	}
	sort.Slice(c.Documents, func(i, j int) bool { return c.Documents[i].Name < c.Documents[j].Name })
	return &c, nil
}

func (c *Corpus) action(name string) (ActionSpec, bool) {
	for _, a := range c.Actions {
		if a.Name == name {
			return a, true
		}
	}
	return ActionSpec{}, false
}

// Runtime is the copilot: client + corpus + gate.
type Runtime struct {
	client *Client
	corpus *Corpus
	Gate   *Gate
	now    func() time.Time

	mu    sync.Mutex
	stats map[string]int
	last  map[string]any
}

// Config configures a runtime.
type Config struct {
	Client      *Client // nil = not deployed (Summarise / Propose return ErrNotDeployed)
	Corpus      *Corpus
	ProposalTTL time.Duration
	Now         func() time.Time
}

// New builds a runtime. A corpus is required even without a client so
// the action vocabulary is declared.
func New(c Config) (*Runtime, error) {
	if c.Corpus == nil {
		return nil, errors.New("copilot: a corpus is required")
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return &Runtime{client: c.Client, corpus: c.Corpus, Gate: NewGate(c.ProposalTTL, c.Now), now: c.Now, stats: map[string]int{}}, nil
}

// Deployed reports whether an LLM is configured.
func (r *Runtime) Deployed() bool { return r.client != nil }

// Summary is what Summarise returns.
type Summary struct {
	Summary     string   `json:"summary"`
	Correlation []string `json:"correlation"` // related items the model identified in the context
	Model       string   `json:"model"`
	LatencyMs   int64    `json:"latency_ms"`
}

func (r *Runtime) system() string {
	var b strings.Builder
	b.WriteString(r.corpus.Persona)
	b.WriteString("\n\nYou may only recommend these actions, each with exactly its required fields:\n")
	for _, a := range r.corpus.Actions {
		fmt.Fprintf(&b, "- %s → %s%s, fields %v: %s\n", a.Name, a.Service, a.Endpoint, a.Fields, a.Description)
	}
	b.WriteString("\nOperating knowledge:\n")
	used := 0
	for _, d := range r.corpus.Documents {
		if used+len(d.Content) > r.corpus.MaxChars {
			break
		}
		fmt.Fprintf(&b, "\n## %s\n%s\n", d.Name, d.Content)
		used += len(d.Content)
	}
	return b.String()
}

// Summarise asks for an incident summary and the cross-service
// correlation, given the incident and the context the product
// gathered (recent advisories, calls, locations — as JSON).
func (r *Runtime) Summarise(ctx context.Context, incident any, context_ any) (*Summary, error) {
	if r.client == nil {
		return nil, ErrNotDeployed
	}
	inc, _ := json.Marshal(incident)
	cx, _ := json.Marshal(context_)
	msgs := []Message{
		{Role: "system", Content: r.system()},
		{Role: "user", Content: "Summarise this incident for the operator in at most five sentences, then list the related items from the context (correlation). Answer as JSON {\"summary\": string, \"correlation\": [string]}.\n\nIncident:\n" + string(inc) + "\n\nContext:\n" + string(cx)},
	}
	out, err := r.client.Chat(ctx, msgs, Options{JSON: true, MaxTokens: 600})
	if err != nil {
		r.count("errors")
		return nil, err
	}
	var s Summary
	if err := json.Unmarshal([]byte(extractJSON(out.Content)), &s); err != nil || s.Summary == "" {
		r.count("malformed")
		return nil, fmt.Errorf("copilot: model did not return the summary JSON: %s", truncate(out.Content, 200))
	}
	s.Model, s.LatencyMs = out.Model, out.LatencyMs
	r.count("summaries")
	r.remember("summary", s)
	return &s, nil
}

// draft is the JSON the model must answer Propose with.
type draft struct {
	Proposals []struct {
		Action    string         `json:"action"`
		Body      map[string]any `json:"body"`
		Rationale []string       `json:"rationale"`
	} `json:"proposals"`
}

// Propose asks for recommended actions for an incident. Every returned
// proposal is validated against the corpus vocabulary (unknown action
// or missing field = refused, counted, not registered) and registered
// pending in the gate. incidentID ties the proposals to the incident.
func (r *Runtime) Propose(ctx context.Context, incidentID string, incident any, context_ any) ([]Proposal, []string, error) {
	if r.client == nil {
		return nil, nil, ErrNotDeployed
	}
	inc, _ := json.Marshal(incident)
	cx, _ := json.Marshal(context_)
	msgs := []Message{
		{Role: "system", Content: r.system()},
		{Role: "user", Content: "Recommend the actions the operator should take now for this incident, using only the permitted actions. Answer as JSON {\"proposals\": [{\"action\": string, \"body\": object with the action's required fields, \"rationale\": [string]}]}. Propose nothing if nothing is warranted.\n\nIncident:\n" + string(inc) + "\n\nContext:\n" + string(cx)},
	}
	out, err := r.client.Chat(ctx, msgs, Options{JSON: true, MaxTokens: 900})
	if err != nil {
		r.count("errors")
		return nil, nil, err
	}
	var d draft
	if err := json.Unmarshal([]byte(extractJSON(out.Content)), &d); err != nil {
		r.count("malformed")
		return nil, nil, fmt.Errorf("copilot: model did not return the proposals JSON: %s", truncate(out.Content, 200))
	}
	var accepted []Proposal
	var refused []string
	for i, p := range d.Proposals {
		spec, ok := r.corpus.action(p.Action)
		if !ok {
			refused = append(refused, fmt.Sprintf("proposal %d: action %q is not in the vocabulary", i, p.Action))
			continue
		}
		missing := []string{}
		for _, f := range spec.Fields {
			if v, ok := p.Body[f]; !ok || v == nil || v == "" {
				missing = append(missing, f)
			}
		}
		if len(missing) > 0 {
			refused = append(refused, fmt.Sprintf("proposal %d (%s): missing fields %v", i, p.Action, missing))
			continue
		}
		accepted = append(accepted, r.Gate.Add(Proposal{Incident: incidentID, Action: p.Action, Service: spec.Service, Endpoint: spec.Endpoint, Body: p.Body, Rationale: p.Rationale, Source: out.Model}))
	}
	r.mu.Lock()
	r.stats["proposals"] += len(accepted)
	r.stats["refused_proposals"] += len(refused)
	r.mu.Unlock()
	return accepted, refused, nil
}

// Snapshot is the /status view.
func (r *Runtime) Snapshot() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]any{"deployed": r.client != nil, "domain": r.corpus.Domain, "documents": len(r.corpus.Documents), "actions": len(r.corpus.Actions), "gate": r.Gate.Stats()}
	if r.client != nil {
		out["llm"] = r.client.Describe()
	} else {
		out["llm"] = "not deployed"
	}
	for k, v := range r.stats {
		out[k] = v
	}
	if r.last != nil {
		out["last"] = r.last
	}
	return out
}

func (r *Runtime) count(k string) {
	r.mu.Lock()
	r.stats[k]++
	r.mu.Unlock()
}

func (r *Runtime) remember(k string, v any) {
	r.mu.Lock()
	if r.last == nil {
		r.last = map[string]any{}
	}
	r.last[k] = v
	r.mu.Unlock()
}

// extractJSON tolerates a model that wraps its JSON in a code fence.
func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimPrefix(s, "```")
		s = strings.TrimSuffix(s, "```")
	}
	if i := strings.Index(s, "{"); i > 0 {
		s = s[i:]
	}
	if j := strings.LastIndex(s, "}"); j >= 0 && j < len(s)-1 {
		s = s[:j+1]
	}
	return strings.TrimSpace(s)
}
