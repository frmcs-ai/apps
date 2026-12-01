// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package incident is the normalised incident model and the bridge
// that connects incident sources — a traffic-management system, a
// passenger helpline (Rail Madad / 139), 112, a computer-aided dispatch
// (CAD) or an NG112 PSAP — to the application plane (railway GAP-INT-004;
// public-safety D6). An adapter turns a source's own record into an
// Incident; the Bridge stores it, applies the operator's rule set
// (package rules) and fans the resulting calls out to the plane's
// conformant services through the Fanout the consumer supplies. Every
// incident keeps the trail of what was dispatched for it, so an
// incident can be correlated with the trains / units, controllers and
// advisories involved. The bridge is one-way: nothing flows from the
// application plane back into the source system.
package incident

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-app-commons/rules"
)

// Incident is the normalised record every adapter produces.
type Incident struct {
	ID         string            `json:"id"`                   // bridge-assigned: <source>-<source_ref>
	Source     string            `json:"source"`               // adapter name: tms, railmadad, cad, ng112, cap, manual
	SourceRef  string            `json:"source_ref"`           // the source's own identifier
	Kind       string            `json:"kind"`                 // source vocabulary, e.g. derailment, fire, medical, trespass
	Severity   string            `json:"severity"`             // low | medium | high | critical (adapter-mapped from the source scale)
	Text       string            `json:"text"`                 // human summary from the source
	Location   Location          `json:"location"`             // where
	Refs       map[string]string `json:"refs,omitempty"`       // train / unit / controller / caller references
	Attributes map[string]any    `json:"attributes,omitempty"` // the adapter's structured fields, available to rules as .attributes.*
	ReportedAt time.Time         `json:"reported_at"`          // source time
	ReceivedAt time.Time         `json:"received_at"`          // bridge time
	State      string            `json:"state"`                // open | updated | closed
	UpdatedAt  time.Time         `json:"updated_at"`
	Dispatches []Dispatch        `json:"dispatches"` // what the rules sent where, and the outcome
}

// Location is a position; any subset may be known.
type Location struct {
	Lat         float64 `json:"lat,omitempty"`
	Lon         float64 `json:"lon,omitempty"`
	ChainageM   float64 `json:"chainage_m,omitempty"` // route chainage (railway)
	Section     string  `json:"section,omitempty"`    // corridor section / beat / zone id
	Station     string  `json:"station,omitempty"`
	Address     string  `json:"address,omitempty"`
	Description string  `json:"description,omitempty"`
}

// Dispatch is one rule-driven call made for an incident.
type Dispatch struct {
	Rule     string          `json:"rule"`
	Service  string          `json:"service"`
	Endpoint string          `json:"endpoint"`
	Body     map[string]any  `json:"body"`
	At       time.Time       `json:"at"`
	Error    string          `json:"error,omitempty"`
	Result   json.RawMessage `json:"result,omitempty"`
	By       string          `json:"by,omitempty"` // "rule" or the approving operator (copilot proposals)
}

// Severities is the normalised scale adapters map onto.
var Severities = []string{"low", "medium", "high", "critical"}

// Validate checks what every incident must carry.
func (in *Incident) Validate() error {
	var errs []string
	if in.Source == "" {
		errs = append(errs, "source is required")
	}
	if in.SourceRef == "" {
		errs = append(errs, "source_ref is required")
	}
	if in.Kind == "" {
		errs = append(errs, "kind is required")
	}
	ok := false
	for _, s := range Severities {
		if s == in.Severity {
			ok = true
		}
	}
	if !ok {
		errs = append(errs, fmt.Sprintf("severity %q not in %v", in.Severity, Severities))
	}
	if strings.TrimSpace(in.Text) == "" {
		errs = append(errs, "text is required")
	}
	if len(errs) > 0 {
		return errors.New("incident: " + strings.Join(errs, "; "))
	}
	return nil
}

// Topic is the rule topic of an incident: <source>/<kind>/<section|->.
func (in *Incident) Topic() string {
	sec := in.Location.Section
	if sec == "" {
		sec = "-"
	}
	return in.Source + "/" + in.Kind + "/" + sec
}

// data is the rule view of an incident.
func (in *Incident) data() map[string]any {
	b, _ := json.Marshal(in)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// Adapter turns one source's record into incidents. Implementations
// live with the consuming product (they know the source's contract);
// the bridge only needs the name and the parse.
type Adapter interface {
	// Name is the incident Source and the first topic segment.
	Name() string
	// Parse decodes one inbound record. update reports whether the
	// record updates an incident the source already reported.
	Parse(body []byte) (in Incident, update bool, err error)
}

// Fanout delivers a rendered rule body to a mapped service. The
// consumer supplies it (the frmcs-bridge Fanout, an aibridge
// Forwarder, or a test double).
type Fanout interface {
	Post(ctx context.Context, service, endpoint string, body map[string]any) (json.RawMessage, error)
}

// Bridge stores incidents and applies the rules.
type Bridge struct {
	rules    *rules.Set
	fanout   Fanout
	adapters map[string]Adapter
	log      *log.Logger
	now      func() time.Time

	mu        sync.Mutex
	incidents map[string]*Incident
	stats     map[string]int
	max       int
}

// Config configures a bridge. Rules and Fanout are required; a bridge
// without rules is refused rather than silently dropping every
// incident.
type Config struct {
	Rules    *rules.Set
	Fanout   Fanout
	Adapters []Adapter
	Log      *log.Logger
	Now      func() time.Time
	MaxKept  int // incidents retained in memory (oldest closed evicted first); 0 = 1000
}

// New builds a bridge.
func New(c Config) (*Bridge, error) {
	if c.Rules == nil || len(c.Rules.Rules) == 0 {
		return nil, errors.New("incident: a rule set is required (no rules = nothing is ever dispatched; say so instead)")
	}
	if c.Fanout == nil {
		return nil, errors.New("incident: a fanout is required")
	}
	if c.Log == nil {
		c.Log = log.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.MaxKept <= 0 {
		c.MaxKept = 1000
	}
	b := &Bridge{rules: c.Rules, fanout: c.Fanout, adapters: map[string]Adapter{}, log: c.Log, now: c.Now,
		incidents: map[string]*Incident{}, stats: map[string]int{}, max: c.MaxKept}
	for _, a := range c.Adapters {
		if _, dup := b.adapters[a.Name()]; dup {
			return nil, fmt.Errorf("incident: duplicate adapter %q", a.Name())
		}
		b.adapters[a.Name()] = a
	}
	return b, nil
}

// Adapter returns a registered adapter by name.
func (b *Bridge) Adapter(name string) (Adapter, bool) {
	a, ok := b.adapters[name]
	return a, ok
}

// Ingest parses one record with the named adapter, records the
// incident and dispatches the matching rules. It returns the incident
// as stored (with its dispatch trail).
func (b *Bridge) Ingest(ctx context.Context, adapter string, body []byte) (*Incident, error) {
	a, ok := b.adapters[adapter]
	if !ok {
		return nil, fmt.Errorf("incident: no adapter %q", adapter)
	}
	in, update, err := a.Parse(body)
	if err != nil {
		b.count("parse_errors")
		return nil, fmt.Errorf("incident: %s: %w", adapter, err)
	}
	in.Source = a.Name()
	if err := in.Validate(); err != nil {
		b.count("parse_errors")
		return nil, err
	}
	return b.Record(ctx, in, update)
}

// Record stores a normalised incident (from an adapter or built by the
// consumer directly) and dispatches the matching rules.
func (b *Bridge) Record(ctx context.Context, in Incident, update bool) (*Incident, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	now := b.now().UTC()
	in.ID = in.Source + "-" + in.SourceRef
	in.ReceivedAt, in.UpdatedAt = now, now
	if in.ReportedAt.IsZero() {
		in.ReportedAt = now
	}
	b.mu.Lock()
	prev := b.incidents[in.ID]
	if prev != nil {
		in.Dispatches = prev.Dispatches
		in.ReceivedAt = prev.ReceivedAt
		if in.State == "" {
			in.State = "updated"
		}
		b.stats["updates"]++
	} else {
		if in.State == "" {
			in.State = "open"
		}
		if update {
			b.stats["updates_without_original"]++
		}
		b.stats["incidents"]++
	}
	stored := in
	b.incidents[in.ID] = &stored
	b.evictLocked()
	b.mu.Unlock()

	matches, err := b.rules.Apply(in.Topic(), in.data())
	if err != nil {
		b.count("rule_errors")
		return &stored, err
	}
	if len(matches) == 0 {
		b.count("unmatched")
		b.log.Printf("incident %s (%s, %s): no rule matched topic %s", in.ID, in.Kind, in.Severity, in.Topic())
	}
	for _, m := range matches {
		d := Dispatch{Rule: m.Rule.Name, Service: m.Rule.Action.Service, Endpoint: m.Rule.Action.Endpoint, Body: m.Body, At: b.now().UTC(), By: "rule"}
		res, err := b.fanout.Post(ctx, d.Service, d.Endpoint, d.Body)
		if err != nil {
			d.Error = err.Error()
			b.count("dispatch_errors")
			b.log.Printf("incident %s: rule %q -> %s%s failed: %v", in.ID, d.Rule, d.Service, d.Endpoint, err)
		} else {
			d.Result = res
			b.count("dispatched")
			b.log.Printf("incident %s: rule %q -> %s%s ok", in.ID, d.Rule, d.Service, d.Endpoint)
		}
		b.mu.Lock()
		if cur := b.incidents[in.ID]; cur != nil {
			cur.Dispatches = append(cur.Dispatches, d)
			stored = *cur
		}
		b.mu.Unlock()
	}
	return &stored, nil
}

// AddDispatch appends an externally made dispatch (an approved copilot
// proposal) to an incident's trail.
func (b *Bridge) AddDispatch(id string, d Dispatch) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur := b.incidents[id]
	if cur == nil {
		return fmt.Errorf("incident: no incident %q", id)
	}
	cur.Dispatches = append(cur.Dispatches, d)
	cur.UpdatedAt = b.now().UTC()
	return nil
}

// Close marks an incident closed.
func (b *Bridge) Close(id, by string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur := b.incidents[id]
	if cur == nil {
		return fmt.Errorf("incident: no incident %q", id)
	}
	if cur.State == "closed" {
		return fmt.Errorf("incident: %s is already closed", id)
	}
	cur.State, cur.UpdatedAt = "closed", b.now().UTC()
	if cur.Refs == nil {
		cur.Refs = map[string]string{}
	}
	cur.Refs["closed_by"] = by
	b.stats["closed"]++
	return nil
}

// Get returns a copy of one incident.
func (b *Bridge) Get(id string) (Incident, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur := b.incidents[id]
	if cur == nil {
		return Incident{}, false
	}
	return *cur, true
}

// List returns every retained incident, newest first.
func (b *Bridge) List() []Incident {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Incident, 0, len(b.incidents))
	for _, in := range b.incidents {
		out = append(out, *in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

// Snapshot is the /status view.
func (b *Bridge) Snapshot() map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	names := make([]string, 0, len(b.adapters))
	for n := range b.adapters {
		names = append(names, n)
	}
	sort.Strings(names)
	out := map[string]any{"adapters": names, "rules": len(b.rules.Rules), "retained": len(b.incidents)}
	for k, v := range b.stats {
		out[k] = v
	}
	return out
}

func (b *Bridge) count(k string) {
	b.mu.Lock()
	b.stats[k]++
	b.mu.Unlock()
}

func (b *Bridge) evictLocked() {
	if len(b.incidents) <= b.max {
		return
	}
	var closed []*Incident
	for _, in := range b.incidents {
		if in.State == "closed" {
			closed = append(closed, in)
		}
	}
	sort.Slice(closed, func(i, j int) bool { return closed[i].UpdatedAt.Before(closed[j].UpdatedAt) })
	for _, in := range closed {
		if len(b.incidents) <= b.max {
			break
		}
		delete(b.incidents, in.ID)
		b.stats["evicted"]++
	}
}
