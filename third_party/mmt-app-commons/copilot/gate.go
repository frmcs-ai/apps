// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package copilot

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// Proposal states.
const (
	StatePending    = "pending"
	StateApproved   = "approved"
	StateRejected   = "rejected"
	StateDispatched = "dispatched"
	StateExpired    = "expired"
)

// Proposal is a recommended action awaiting a human decision — the
// only way anything the copilot derives reaches a conformant service,
// and it never approves itself (the crowd-analytics gate, shared).
type Proposal struct {
	ID         string         `json:"id"`
	Incident   string         `json:"incident,omitempty"` // the incident it belongs to
	Action     string         `json:"action"`             // consumer vocabulary: advisory, warn, announce, dispatch-unit, …
	Service    string         `json:"service"`            // mapped service the action goes to
	Endpoint   string         `json:"endpoint"`
	Body       map[string]any `json:"body"`      // the exact payload that will be posted
	Rationale  []string       `json:"rationale"` // the model's stated grounds, verbatim
	Source     string         `json:"source"`    // model name that produced it
	CreatedMs  int64          `json:"createdMs"`
	State      string         `json:"state"`
	DecidedBy  string         `json:"decidedBy,omitempty"`
	DecidedMs  int64          `json:"decidedMs,omitempty"`
	Dispatched map[string]any `json:"dispatched,omitempty"`
}

// Gate holds proposals and enforces the decision protocol.
type Gate struct {
	mu        sync.Mutex
	proposals map[string]*Proposal
	order     []string
	ttl       time.Duration
	now       func() time.Time
	seq       int
	stats     map[string]int
}

// NewGate builds a gate; pending proposals older than ttl expire
// (an unattended recommendation must not be actionable forever).
func NewGate(ttl time.Duration, now func() time.Time) *Gate {
	if now == nil {
		now = time.Now
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	return &Gate{proposals: map[string]*Proposal{}, ttl: ttl, now: now, stats: map[string]int{}}
}

// Add registers a pending proposal and returns its ID.
func (g *Gate) Add(p Proposal) Proposal {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seq++
	p.ID = fmt.Sprintf("cp-%d-%d", g.now().Unix(), g.seq)
	p.State = StatePending
	p.CreatedMs = g.now().UnixMilli()
	if p.Rationale == nil {
		p.Rationale = []string{}
	}
	cp := p
	g.proposals[p.ID] = &cp
	g.order = append(g.order, p.ID)
	g.stats["proposed"]++
	if len(g.order) > 500 {
		old := g.order[0]
		g.order = g.order[1:]
		delete(g.proposals, old)
	}
	return cp
}

func (g *Gate) expireLocked() {
	cut := g.now().Add(-g.ttl).UnixMilli()
	for _, p := range g.proposals {
		if p.State == StatePending && p.CreatedMs < cut {
			p.State = StateExpired
			g.stats["expired"]++
		}
	}
}

// Pending lists what waits for a human, newest first.
func (g *Gate) Pending() []Proposal {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.expireLocked()
	out := []Proposal{}
	for _, p := range g.proposals {
		if p.State == StatePending {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs > out[j].CreatedMs })
	return out
}

// Get returns one proposal.
func (g *Gate) Get(id string) (Proposal, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.proposals[id]
	if !ok {
		return Proposal{}, false
	}
	return *p, true
}

// Approve is the human gate: an approval without an operator identity
// is not an approval.
func (g *Gate) Approve(id, who string) (Proposal, error) {
	return g.decide(id, who, StateApproved)
}

// Reject closes a proposal without action; a decision too.
func (g *Gate) Reject(id, who string) (Proposal, error) {
	return g.decide(id, who, StateRejected)
}

func (g *Gate) decide(id, who, state string) (Proposal, error) {
	if who == "" {
		return Proposal{}, fmt.Errorf("copilot: a decision requires an operator identity")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.expireLocked()
	p, ok := g.proposals[id]
	if !ok {
		return Proposal{}, fmt.Errorf("copilot: no such proposal %q", id)
	}
	if p.State != StatePending {
		return Proposal{}, fmt.Errorf("copilot: proposal %s is %s, not pending", id, p.State)
	}
	p.State, p.DecidedBy, p.DecidedMs = state, who, g.now().UnixMilli()
	g.stats[state]++
	return *p, nil
}

// MarkDispatched records that an approved proposal reached its service.
func (g *Gate) MarkDispatched(id string, result map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p, ok := g.proposals[id]; ok && p.State == StateApproved {
		p.State, p.Dispatched = StateDispatched, result
		g.stats["dispatched"]++
	}
}

// Stats is the /status view.
func (g *Gate) Stats() map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.expireLocked()
	out := map[string]any{"ttl": g.ttl.String()}
	pending := 0
	for _, p := range g.proposals {
		if p.State == StatePending {
			pending++
		}
	}
	out["pending"] = pending
	for k, v := range g.stats {
		out[k] = v
	}
	return out
}
