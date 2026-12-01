// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// crowd-analytics — AI sidecar for station crowd safety
// (CROWD-APPLICATIONS.md). It fuses platform vision, the
// network-as-sensor signal (per-cell device counts and RACH rate off
// the gNB's E2 KPM loop), station acoustics and operational context
// into a graded assessment, and proposes crowd-directing actions.
//
// The proposals go nowhere until a named operator approves them. Only
// then does the sidecar forward — through the conformant services'
// operator endpoints (advisory-messaging:/advisory, pis:/announce),
// exactly as design rule 2 of docs/FRMCS-APPS-ACCELERATION.md
// requires. Crowd-directing is a human decision: a wrong automated
// announcement causes the crush it was meant to prevent.
//
// Vital applications (ATP, KMS, PKI) are untouched by this service.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"sync"

	"github.com/mmt-studio/railway-apps-go/ai-side/libs/aibridge"
	"github.com/mmt-studio/railway-apps-go/ai-side/services/crowd-analytics/crowd"
)

var (
	statusAddr  = flag.String("status-addr", "", "HTTP status/healthz/event address (required)")
	advisoryURL = flag.String("advisory-url", "", "advisory-messaging operator endpoint, e.g. http://127.0.0.1:8403/advisory")
	pisURL      = flag.String("pis-url", "", "PIS operator endpoint, e.g. http://127.0.0.1:8404/announce")
	zonesFile   = flag.String("zones", "", "JSON station-zone config (required); see stations.sample.json")
)

type zonesConfig struct {
	Zones map[string]crowd.ZoneConfig `json:"zones"`
}

// approval is the operator's decision on one proposal.
type approval struct {
	ID   string `json:"id"`
	Who  string `json:"who"`
	Note string `json:"note,omitempty"`
}

func main() {
	flag.Parse()
	logger := aibridge.Logger("crowd-analytics")

	if *zonesFile == "" {
		logger.Fatal("-zones is required (station-zone config)")
	}
	raw, err := os.ReadFile(*zonesFile)
	if err != nil {
		logger.Fatalf("read zones: %v", err)
	}
	var cfg zonesConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		logger.Fatalf("parse zones: %v", err)
	}
	if len(cfg.Zones) == 0 {
		logger.Fatal("station-zone config is empty")
	}

	engine := crowd.NewEngine(cfg.Zones)
	advisory := &aibridge.Forwarder{Name: "advisory", URL: *advisoryURL}
	pis := &aibridge.Forwarder{Name: "pis", URL: *pisURL}

	var (
		observations aibridge.Counter
		proposed     aibridge.Counter
		approvedN    aibridge.Counter
		rejectedN    aibridge.Counter
		dispatched   aibridge.Counter
		mu           sync.Mutex
		recent       []crowd.Assessment
	)

	remember := func(a crowd.Assessment) {
		mu.Lock()
		recent = append(recent, a)
		if len(recent) > 100 {
			recent = recent[len(recent)-100:]
		}
		mu.Unlock()
	}

	// /event — one fused observation for one zone.
	eventH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		var obs crowd.Observation
		if err := aibridge.DecodeJSON(r, &obs); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if obs.Zone == "" {
			http.Error(w, "zone required", http.StatusBadRequest)
			return
		}
		observations.Inc()
		a := engine.Assess(obs)
		for range a.ProposalIDs {
			proposed.Inc()
		}
		if a.Level >= crowd.LevelAlert || a.Degraded {
			logger.Printf("%s zone=%s people=%.0f density=%.1f source=%s proposals=%v",
				a.Level, a.Zone, a.People, a.Density, a.PeopleSource, a.ProposalIDs)
		}
		remember(a)
		aibridge.WriteJSON(w, http.StatusOK, a)
	})

	// /proposals — what is waiting for a human.
	proposalsH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		aibridge.WriteJSON(w, http.StatusOK, map[string]any{"pending": engine.Pending()})
	})

	// dispatch sends an approved proposal through the conformant services.
	// It is only ever reached from the approve handler.
	dispatch := func(ctx context.Context, p crowd.Proposal) (json.RawMessage, error) {
		payload := map[string]any{
			"kind":    "critical",
			"text":    p.Text,
			"targets": p.Targets,
		}
		switch p.Action {
		case crowd.ActionPisAnnounce:
			return pis.Post(ctx, map[string]any{
				"text":    p.Text,
				"targets": p.Targets,
			})
		default:
			return advisory.Post(ctx, payload)
		}
	}

	// /proposals/approve — the human gate. Approval carries an identity,
	// and only an approved proposal is ever forwarded.
	approveH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		var a approval
		if err := aibridge.DecodeJSON(r, &a); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if a.ID == "" || a.Who == "" {
			// an unattributed approval is not an approval
			http.Error(w, "id and who are required", http.StatusBadRequest)
			return
		}
		p, err := engine.Approve(a.ID, a.Who)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		approvedN.Inc()
		res, derr := dispatch(r.Context(), p)
		out := map[string]any{"proposal": p}
		if derr != nil && derr != aibridge.ErrDisabled {
			logger.Printf("dispatch %s: %v", p.ID, derr)
			out["dispatchError"] = derr.Error()
		} else {
			engine.MarkDispatched(p.ID)
			dispatched.Inc()
			out["dispatched"] = true
			if res != nil {
				out["downstream"] = res
			}
			logger.Printf("DISPATCHED %s action=%s by=%s zone=%s", p.ID, p.Action, a.Who, p.Zone)
		}
		aibridge.WriteJSON(w, http.StatusOK, out)
	})

	// /proposals/reject — closing the loop without action is a decision too.
	rejectH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		var a approval
		if err := aibridge.DecodeJSON(r, &a); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p, err := engine.Reject(a.ID, a.Who)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		rejectedN.Inc()
		aibridge.WriteJSON(w, http.StatusOK, map[string]any{"proposal": p})
	})

	aibridge.App{
		Name: "crowd-analytics",
		Extra: func() map[string]any {
			mu.Lock()
			rec := append([]crowd.Assessment(nil), recent...)
			mu.Unlock()
			return map[string]any{
				"counts": map[string]int64{
					"observations": observations.Value(),
					"proposed":     proposed.Value(),
					"approved":     approvedN.Value(),
					"rejected":     rejectedN.Value(),
					"dispatched":   dispatched.Value(),
				},
				"gate":       "human approval required before any dispatch",
				"levels":     engine.Levels(),
				"pending":    engine.Pending(),
				"forwarders": map[string]any{"advisory": advisory.Stats(), "pis": pis.Stats()},
				"zones":      len(cfg.Zones),
				"recent":     rec,
			}
		},
		Routes: map[string]http.Handler{
			"/event":             eventH,
			"/proposals":         proposalsH,
			"/proposals/approve": approveH,
			"/proposals/reject":  rejectH,
		},
	}.Main(*statusAddr)
}
