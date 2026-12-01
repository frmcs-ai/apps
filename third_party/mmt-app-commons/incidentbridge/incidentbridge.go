// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package incidentbridge is the incident bridge service both planes run
// on the shared incident, rules, fanout and copilot packages: the
// railway TMS / Rail Madad → FRMCS bridge with the OCC copilot, the
// public-safety CAD → dispatch bridge with the PSAP copilot.
//
// Intake (source systems POST here): each Options.Intake path hands the
// body to the named incident.Adapter; the record becomes a normalised
// incident; the operator's rule set (-rules-file, the frmcs-bridge
// grammar with incident topics <source>/<kind>/<section>) decides which
// conformant services are called through -services-map. Every call is
// recorded on the incident so it can be correlated with the units,
// controllers and advisories involved.
//
// Authentication. Options.Guard is required and Run refuses to start
// without one, naming the routes that would otherwise answer any caller
// that could reach the port. Both surfaces this package serves are
// classified route by route, and neither offers a way to add a route
// without classifying it: Options.Intake paths are guarded by this
// package, and Options.ExtraIntake registers through IntakeRoutes,
// which has no bare Handle.
//
// Operator surface (status server), with the authorisation each
// operation requires:
//
//	GET  /healthz                   open
//	GET  /status                    open      service state, and the guard's
//	                                          own disclosure of which of its
//	                                          two states this deployment is in
//	GET  /incidents                 open      all retained incidents, newest first
//	GET  /incidents/get?id=         open      one incident with its dispatch trail
//	GET  /proposals                 open      pending proposals
//	POST /incidents/close           data_service   {id, who}
//	POST /copilot/summarise         data_service   {id} → summary + correlation (LLM)
//	POST /copilot/propose           data_service   {id} → pending proposals (LLM)
//	POST /proposals/approve         data_service   {id, who} → dispatched through -services-map
//	POST /proposals/reject          data_service   {id, who}
//
// The reads are open, and what they expose is incident content: every
// retained incident's text, location, unit and train references, the
// copilot's summaries and every dispatch made about it are readable by
// anything that can reach this port. That is a decision, not an
// oversight — an operator wall board and the console's read aggregators
// hold no credential — and it is the reason the reads are listed here
// rather than left implicit.
//
// The scope on the five operations is 3gpp:mc:data_service. TS 33.180
// B.4.2.2 mints no scope for closing an incident or for approving a
// copilot proposal: its scope values name the MC services, and an
// incident record is this control room recording a decision about data.
// Rather than invent a scope string no identity management server
// mints, this reuses the closest real one, which is also the one the
// neighbouring services (alerting, pws, and the console's own proxy of
// /incidents/close) settled on for the same reason.
//
// The copilot is deployed only with -copilot-provider; without it every
// /copilot call answers 503 "not deployed". Nothing the copilot
// proposes is dispatched without an approval carrying an operator
// identity. The bridge is one-way: nothing flows back to the source
// systems. The plane adds its own intake routes and status fields
// through Options.ExtraIntake / ExtraStatus.
package incidentbridge

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-app-commons/copilot"
	"github.com/makemytechnology/mmt-app-commons/fanout"
	"github.com/makemytechnology/mmt-app-commons/incident"
	"github.com/makemytechnology/mmt-app-commons/rules"
	"github.com/makemytechnology/mmt-app-commons/statusserver"
)

// ScopeDataService is the 3GPP TS 33.180 B.4.2.2 authorization scope
// every operation on this service requires. B.4.2.2 has no scope for an
// incident record, so this is the closest real one rather than an
// invented string; see the package comment for why that choice is made
// here and not left to each plane.
const ScopeDataService = "3gpp:mc:data_service"

// Config is what the common flags fill.
type Config struct {
	RulesFile   string
	ServicesMap string
	Intake      string
	StatusAddr  string
	MaxKept     int
	Copilot     struct {
		Provider, BaseURL, Model, APIKey, Corpus string
		ProposalTTL, Timeout                     time.Duration
	}
}

// Flags registers the common flags on the default FlagSet; persona
// names the copilot in help and log text ("OCC", "PSAP").
func Flags(persona string) *Config {
	c := &Config{}
	flag.StringVar(&c.RulesFile, "rules-file", "", "JSON rule set (incident topics <source>/<kind>/<section>); required")
	flag.StringVar(&c.ServicesMap, "services-map", "", "Comma list name=url of the conformant services rules and approved proposals post to, e.g. advisory-messaging=http://127.0.0.1:8082,trackside-warning=http://127.0.0.1:8084")
	flag.StringVar(&c.Intake, "intake-listen", "", "Bind address for the source-system intake; required")
	flag.StringVar(&c.StatusAddr, "status-addr", "", "HTTP /healthz, /status and the operator surface. Empty = disabled.")
	flag.IntVar(&c.MaxKept, "max-incidents", 1000, "Incidents retained in memory (closed ones evicted first)")
	flag.StringVar(&c.Copilot.Provider, "copilot-provider", "", "LLM backend: ollama | nim | openai | anthropic | custom. Empty = "+persona+" copilot NOT deployed (every /copilot call answers 503).")
	flag.StringVar(&c.Copilot.BaseURL, "copilot-base-url", "", "OpenAI-compatible base URL (…/v1); required for nim / custom, overrides the preset otherwise")
	flag.StringVar(&c.Copilot.Model, "copilot-model", "", "Model name; overrides the preset")
	flag.StringVar(&c.Copilot.APIKey, "copilot-api-key", "", "API key for cloud providers (or COPILOT_API_KEY in the environment)")
	flag.StringVar(&c.Copilot.Corpus, "copilot-corpus", "", "Directory with corpus.json (domain, persona, actions) and the "+persona+" operating documents (*.md); required with -copilot-provider")
	flag.DurationVar(&c.Copilot.ProposalTTL, "copilot-proposal-ttl", 15*time.Minute, "Pending proposals older than this expire")
	flag.DurationVar(&c.Copilot.Timeout, "copilot-timeout", 90*time.Second, "Per-request LLM timeout")
	return c
}

// Options is what the plane supplies beside the Config.
type Options struct {
	// Name is the service name on /status ("incident-bridge").
	Name string
	// Persona names the copilot in log and error text ("OCC", "PSAP").
	Persona string
	// Adapters are the plane's source-system adapters.
	Adapters []incident.Adapter
	// Intake maps intake paths to adapter names, e.g. "/tms/incident" → "tms".
	// Every one of them creates an incident from a source system's
	// record, so every one of them is guarded with ScopeDataService.
	Intake map[string]string
	// ExtraIntake, when set, registers further intake handlers (the
	// public-safety NG112 / AML intakes) once the bridge exists. It
	// receives an IntakeRoutes rather than the mux, so that a route
	// cannot be added without being classified as open or protected.
	ExtraIntake func(routes *IntakeRoutes, b *incident.Bridge)
	// ExtraStatus, when set, adds fields to /status.
	ExtraStatus func() map[string]any
	// Guard decides who may perform the operations that change what
	// this system does. It is required: Run returns an error without
	// one rather than serving them to any caller that can reach the
	// port. Running without authentication stays available through a
	// guard that says so, and /status then says so too.
	Guard statusserver.Guard
}

// IntakeRoutes is what Options.ExtraIntake registers a plane's own
// intake handlers on.
//
// It takes the place of the *http.ServeMux that option used to receive.
// A mux has one Handle, so at the call site a route that creates an
// incident and a route that only reports looked identical, and a plane
// could add an unguarded route without anyone having decided it should
// be one. There is no bare Handle here: Protected names the scopes a
// caller must hold, Open states in writing why a route needs none, and
// both statements are published on /status so the classification is
// readable from outside the process rather than only in the source.
type IntakeRoutes struct {
	mux     *http.ServeMux
	guard   statusserver.Guard
	service string
	open    map[string]string   // pattern → the stated reason it needs no credential
	guarded map[string][]string // pattern → the scopes it requires
	errs    []string
}

func newIntakeRoutes(mux *http.ServeMux, guard statusserver.Guard, service string) *IntakeRoutes {
	return &IntakeRoutes{mux: mux, guard: guard, service: service, open: map[string]string{}, guarded: map[string][]string{}}
}

// Protected registers a route that changes something. scopes must be
// non-empty: a route that names no authorisation is one nobody decided
// the answer for, and admitting any authenticated caller to it would
// make the guard weaker the more routes adopted it.
func (r *IntakeRoutes) Protected(pattern string, h http.Handler, scopes ...string) {
	if h == nil {
		r.errs = append(r.errs, fmt.Sprintf("%s: intake route %s has no handler", r.service, pattern))
		return
	}
	if len(scopes) == 0 {
		r.errs = append(r.errs, fmt.Sprintf("%s: intake route %s changes the system but names no authorisation; state which scope it requires", r.service, pattern))
		return
	}
	r.guarded[pattern] = scopes
	r.mux.Handle(pattern, r.guard.ProtectScopes(h, scopes))
}

// ProtectedFunc is Protected for a bare handler function.
func (r *IntakeRoutes) ProtectedFunc(pattern string, h http.HandlerFunc, scopes ...string) {
	r.Protected(pattern, h, scopes...)
}

// Open registers a route that any caller may reach, with the reason it
// needs no credential. why is required and is published on /status:
// an open route on an operator surface is a decision somebody made, and
// this is where that decision is recorded.
func (r *IntakeRoutes) Open(pattern string, h http.Handler, why string) {
	if h == nil {
		r.errs = append(r.errs, fmt.Sprintf("%s: intake route %s has no handler", r.service, pattern))
		return
	}
	if strings.TrimSpace(why) == "" {
		r.errs = append(r.errs, fmt.Sprintf("%s: intake route %s is registered open with no stated reason; say why it needs no credential, or register it with Protected", r.service, pattern))
		return
	}
	r.open[pattern] = strings.TrimSpace(why)
	r.mux.Handle(pattern, h)
}

// OpenFunc is Open for a bare handler function.
func (r *IntakeRoutes) OpenFunc(pattern string, h http.HandlerFunc, why string) {
	r.Open(pattern, h, why)
}

// err reports what the plane got wrong while registering, so that Run
// refuses to start rather than serving a route nobody classified.
func (r *IntakeRoutes) err() error {
	if len(r.errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(r.errs, "; "))
}

// Bridge is the running service.
type Bridge struct {
	Bridge  *incident.Bridge
	Fanout  *fanout.Fanout
	Rules   *rules.Set
	Copilot *copilot.Runtime // nil when not deployed
	opts    Options
	cfg     *Config
	log     *log.Logger
	intake  *IntakeRoutes
}

// Run builds the bridge from cfg and opts and serves the intake and
// operator surfaces until ctx ends. It returns after start-up; a
// missing required flag is an error.
func Run(ctx context.Context, cfg *Config, opts Options, logger *log.Logger) (*Bridge, error) {
	if cfg == nil || logger == nil {
		return nil, fmt.Errorf("incidentbridge: a Config and a logger are required")
	}
	if opts.Name == "" {
		opts.Name = "incident-bridge"
	}
	if opts.Persona == "" {
		opts.Persona = "operations"
	}
	if cfg.RulesFile == "" || cfg.Intake == "" || cfg.ServicesMap == "" {
		return nil, fmt.Errorf("%s: -rules-file, -services-map and -intake-listen are required", opts.Name)
	}
	if len(opts.Adapters) == 0 || len(opts.Intake) == 0 {
		return nil, fmt.Errorf("%s: at least one adapter and one intake path are required", opts.Name)
	}
	// A service exposing operations that change what the system does,
	// with nothing in front of them, must not start. Approving a
	// copilot proposal here dispatches real calls through
	// -services-map — on the public-safety plane a warning to the
	// population and a short data message to units. Running
	// unauthenticated stays possible, by supplying a guard that says so
	// out loud; it is starting unguarded because nobody said anything
	// that this refuses.
	if opts.Guard == nil {
		return nil, fmt.Errorf("%s: no Guard was supplied, so POST /incidents/close, /copilot/summarise, /copilot/propose, /proposals/approve and /proposals/reject on the operator surface, and the %d intake path(s), would be performed by any caller that can reach these ports; configure authentication, or supply a guard that states why this deployment runs without it", opts.Name, len(opts.Intake))
	}
	services, err := fanout.ParseServicesMap(cfg.ServicesMap)
	if err != nil {
		return nil, fmt.Errorf("services-map: %w", err)
	}
	rs, err := rules.Load(cfg.RulesFile, services)
	if err != nil {
		return nil, err
	}
	logger.Printf("loaded %d rule(s) from %s over %d mapped service(s)", len(rs.Rules), cfg.RulesFile, len(services))
	fo := fanout.New(services, 10*time.Second)
	bridge, err := incident.New(incident.Config{Rules: rs, Fanout: fo, Adapters: opts.Adapters, Log: logger, MaxKept: cfg.MaxKept})
	if err != nil {
		return nil, err
	}

	// The copilot: explicit deployment.
	var cp *copilot.Runtime
	if cfg.Copilot.Provider != "" {
		if cfg.Copilot.Corpus == "" {
			return nil, fmt.Errorf("copilot: -copilot-corpus is required with -copilot-provider")
		}
		key := cfg.Copilot.APIKey
		if key == "" {
			key = os.Getenv("COPILOT_API_KEY")
		}
		client, err := copilot.NewClient(copilot.ClientConfig{Provider: cfg.Copilot.Provider, BaseURL: cfg.Copilot.BaseURL, Model: cfg.Copilot.Model, APIKey: key, Timeout: cfg.Copilot.Timeout})
		if err != nil {
			return nil, err
		}
		corpus, err := copilot.LoadCorpus(cfg.Copilot.Corpus)
		if err != nil {
			return nil, err
		}
		for _, a := range corpus.Actions {
			if _, ok := services[a.Service]; !ok {
				return nil, fmt.Errorf("copilot: corpus action %q names service %q which is not in -services-map", a.Name, a.Service)
			}
		}
		cp, err = copilot.New(copilot.Config{Client: client, Corpus: corpus, ProposalTTL: cfg.Copilot.ProposalTTL})
		if err != nil {
			return nil, err
		}
		logger.Printf("%s copilot deployed: %v, corpus %s (%d documents, %d actions)", opts.Persona, client.Describe(), corpus.Domain, len(corpus.Documents), len(corpus.Actions))
	} else {
		logger.Printf("%s copilot NOT deployed (-copilot-provider empty): /copilot/* answers 503", opts.Persona)
	}
	b := &Bridge{Bridge: bridge, Fanout: fo, Rules: rs, Copilot: cp, opts: opts, cfg: cfg, log: logger}

	// Intake. Every Options.Intake path creates an incident from a
	// source system's record, which is a change, so every one of them
	// is guarded. The peer that posts here is normally a machine and
	// not a person; obtaining the token it presents is the deployment's
	// business, and a peer that presents none is refused visibly with
	// 401 rather than admitted quietly.
	in := http.NewServeMux()
	routes := newIntakeRoutes(in, opts.Guard, opts.Name)
	b.intake = routes
	for path, adapter := range opts.Intake {
		adapter := adapter
		routes.ProtectedFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				http.Error(w, "POST required", http.StatusMethodNotAllowed)
				return
			}
			body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			inc, err := bridge.Ingest(r.Context(), adapter, body)
			if err != nil {
				if inc == nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				logger.Printf("%s: %v", adapter, err)
			}
			if inc.State == "closed" {
				_ = bridge.Close(inc.ID, adapter)
				inc2, _ := bridge.Get(inc.ID)
				inc = &inc2
			}
			WriteJSON(w, http.StatusOK, inc)
		}, ScopeDataService)
	}
	if opts.ExtraIntake != nil {
		opts.ExtraIntake(routes, bridge)
	}
	routes.OpenFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) },
		"liveness only: it answers \"ok\" and reads nothing, so requiring a credential would stop a load balancer without protecting anything")
	if err := routes.err(); err != nil {
		return nil, err
	}
	Serve(ctx, logger, "intake", cfg.Intake, in)

	// Operator surface. It is served by the shared statusserver, which
	// is where this estate states route authorisation and where the
	// guard's disclosure is written into /status last, so that a
	// service cannot overwrite the statement of whether it is guarded.
	if cfg.StatusAddr != "" {
		if err := (statusserver.Server{
			Addr: cfg.StatusAddr, Service: opts.Name, Extra: b.Snapshot,
			Routes: b.operatorReads(), Mutating: b.operatorOperations(),
			Guard: opts.Guard, Log: logger,
		}).Start(ctx); err != nil {
			return nil, err
		}
	}
	logger.Printf("ready: intake %s, %d adapters, copilot deployed=%v", cfg.Intake, len(opts.Adapters), cp != nil)
	return b, nil
}

// Snapshot is the /status view.
func (b *Bridge) Snapshot() map[string]any {
	out := map[string]any{"service": b.opts.Name, "bridge": b.Bridge.Snapshot(), "fanout": b.Fanout.Snapshot(), "rules": len(b.Rules.Rules)}
	// The intake surface is a second listener on a second port, so
	// nothing else reports on it. Publishing its classification here is
	// what makes an open intake route visible from outside the process
	// instead of only in the source of whichever plane registered it.
	if b.intake != nil {
		out["intake"] = map[string]any{"listen": b.cfg.Intake, "protected": b.intake.guarded, "open": b.intake.open}
	}
	if b.Copilot != nil {
		out["copilot"] = b.Copilot.Snapshot()
	} else {
		out["copilot"] = map[string]any{"deployed": false, "llm": "not deployed"}
	}
	if b.opts.ExtraStatus != nil {
		for k, v := range b.opts.ExtraStatus() {
			out[k] = v
		}
	}
	return out
}

// operatorReads are the routes that only report. They are open: an
// operator wall board and the console's read aggregators hold no
// credential, so requiring one here would stop them showing an incident
// while stopping nobody from acting. What that admits is stated rather
// than left to be discovered — /incidents and /incidents/get return
// incident content (text, location, unit and train references, the
// copilot's summaries and every dispatch made) to anything that can
// reach this port, and /proposals returns what the copilot has
// proposed but nobody has yet approved. /healthz and /status are added
// by statusserver and are open for the same reason.
func (b *Bridge) operatorReads() map[string]http.Handler {
	bridge, cp := b.Bridge, b.Copilot
	return map[string]http.Handler{
		"/incidents": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { WriteJSON(w, http.StatusOK, bridge.List()) }),
		"/incidents/get": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			inc, ok := bridge.Get(r.URL.Query().Get("id"))
			if !ok {
				http.Error(w, "no such incident", http.StatusNotFound)
				return
			}
			WriteJSON(w, http.StatusOK, inc)
		}),
		"/proposals": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if cp == nil {
				WriteJSON(w, http.StatusOK, map[string]any{"pending": []any{}, "copilot": "not deployed"})
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{"pending": cp.Gate.Pending()})
		}),
	}
}

// operatorOperations are the routes that change what the system does,
// each with the authorisation a caller needs. See the package comment
// for why all five ask for ScopeDataService.
func (b *Bridge) operatorOperations() map[string]statusserver.Protected {
	bridge, fo, cp, logger := b.Bridge, b.Fanout, b.Copilot, b.log
	notDeployed := b.opts.Persona + " copilot not deployed (-copilot-provider empty)"
	mux := map[string]statusserver.Protected{}
	handle := func(pattern string, h http.HandlerFunc) {
		mux[pattern] = statusserver.ProtectedFunc(h, ScopeDataService)
	}
	handle("/incidents/close", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Who string }
		if !Decide(w, r, &in) {
			return
		}
		if err := bridge.Close(in.ID, in.Who); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		inc, _ := bridge.Get(in.ID)
		WriteJSON(w, http.StatusOK, inc)
	})
	handle("/copilot/summarise", func(w http.ResponseWriter, r *http.Request) {
		if cp == nil {
			http.Error(w, notDeployed, http.StatusServiceUnavailable)
			return
		}
		var in struct{ ID string }
		if !DecodePost(w, r, &in) || in.ID == "" {
			return
		}
		inc, ok := bridge.Get(in.ID)
		if !ok {
			http.Error(w, "no such incident", http.StatusNotFound)
			return
		}
		s, err := cp.Summarise(r.Context(), inc, CorrelationContext(bridge, inc))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		WriteJSON(w, http.StatusOK, s)
	})
	handle("/copilot/propose", func(w http.ResponseWriter, r *http.Request) {
		if cp == nil {
			http.Error(w, notDeployed, http.StatusServiceUnavailable)
			return
		}
		var in struct{ ID string }
		if !DecodePost(w, r, &in) || in.ID == "" {
			return
		}
		inc, ok := bridge.Get(in.ID)
		if !ok {
			http.Error(w, "no such incident", http.StatusNotFound)
			return
		}
		accepted, refused, err := cp.Propose(r.Context(), inc.ID, inc, CorrelationContext(bridge, inc))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if accepted == nil {
			accepted = []copilot.Proposal{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"proposals": accepted, "refused": refused})
	})
	handle("/proposals/approve", func(w http.ResponseWriter, r *http.Request) {
		if cp == nil {
			http.Error(w, b.opts.Persona+" copilot not deployed", http.StatusServiceUnavailable)
			return
		}
		var in struct{ ID, Who string }
		if !Decide(w, r, &in) {
			return
		}
		p, err := cp.Gate.Approve(in.ID, in.Who)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		// The human gate has been passed: dispatch exactly the approved body.
		d := incident.Dispatch{Rule: "copilot:" + p.ID, Service: p.Service, Endpoint: p.Endpoint, Body: p.Body, At: time.Now().UTC(), By: in.Who}
		res, derr := fo.Post(r.Context(), p.Service, p.Endpoint, p.Body)
		out := map[string]any{"proposal": p}
		if derr != nil {
			d.Error = derr.Error()
			out["dispatchError"] = derr.Error()
			logger.Printf("proposal %s approved by %s: dispatch failed: %v", p.ID, in.Who, derr)
		} else {
			d.Result = res
			var rm map[string]any
			_ = json.Unmarshal(res, &rm)
			cp.Gate.MarkDispatched(p.ID, rm)
			out["dispatched"] = true
			out["downstream"] = res
			logger.Printf("DISPATCHED proposal %s action=%s by=%s -> %s%s", p.ID, p.Action, in.Who, p.Service, p.Endpoint)
		}
		if p.Incident != "" {
			_ = bridge.AddDispatch(p.Incident, d)
		}
		WriteJSON(w, http.StatusOK, out)
	})
	handle("/proposals/reject", func(w http.ResponseWriter, r *http.Request) {
		if cp == nil {
			http.Error(w, b.opts.Persona+" copilot not deployed", http.StatusServiceUnavailable)
			return
		}
		var in struct{ ID, Who string }
		if !Decide(w, r, &in) {
			return
		}
		p, err := cp.Gate.Reject(in.ID, in.Who)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"proposal": p})
	})
	return mux
}

// CorrelationContext gathers what the copilot correlates an incident
// against: the other open incidents that share a unit, section or
// station, and the incident's own dispatch trail.
func CorrelationContext(b *incident.Bridge, inc incident.Incident) map[string]any {
	var related []map[string]any
	for _, o := range b.List() {
		if o.ID == inc.ID || o.State == "closed" {
			continue
		}
		same := (inc.Location.Section != "" && o.Location.Section == inc.Location.Section) ||
			(inc.Location.Station != "" && o.Location.Station == inc.Location.Station) ||
			(inc.Refs["train"] != "" && o.Refs["train"] == inc.Refs["train"])
		if same {
			related = append(related, map[string]any{"id": o.ID, "kind": o.Kind, "severity": o.Severity, "text": o.Text, "location": o.Location, "refs": o.Refs})
		}
	}
	return map[string]any{"related_open_incidents": related, "dispatches_so_far": inc.Dispatches}
}

// DecodePost decodes a POST JSON body (1 MiB bound) into dst; false
// means the response was already written.
func DecodePost(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err := json.Unmarshal(body, dst); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// Decide decodes {id, who}; an unattributed decision is refused.
func Decide(w http.ResponseWriter, r *http.Request, dst *struct{ ID, Who string }) bool {
	var raw struct {
		ID  string `json:"id"`
		Who string `json:"who"`
	}
	if !DecodePost(w, r, &raw) {
		return false
	}
	if raw.ID == "" || strings.TrimSpace(raw.Who) == "" {
		http.Error(w, "id and who are required (an unattributed decision is not a decision)", http.StatusBadRequest)
		return false
	}
	dst.ID, dst.Who = raw.ID, raw.Who
	return true
}

// WriteJSON writes v as a JSON response with the given status.
func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// Serve runs an HTTP server until ctx ends, logging bind errors.
func Serve(ctx context.Context, logger *log.Logger, name, addr string, h http.Handler) {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		logger.Printf("%s server listening on %s", name, addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Printf("%s server: %v", name, err)
		}
	}()
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
}
