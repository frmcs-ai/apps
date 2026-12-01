// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// voice-ai — AI sidecar for the Voice Application Subsystem (VAS).
// Assembles live transcripts of FRMCS voice calls (UIC FRMCS FRS
// §10.11 REC, §10.2 generic voice) from a speech engine (NVIDIA
// Riva / NIM ASR in production; see ../riva/) and attaches them to
// call records. Safety-relevant keywords in a final segment raise an
// FRS §11.15 critical advisory through the conformant
// advisory-messaging service.
//
// HARD RULE (design rule 2, docs/FRMCS-APPS-ACCELERATION.md): this
// sidecar is an OBSERVATION-ONLY tap. It is never in the call setup
// or media path — REC latency is untouched whether this service is
// up, down, or slow. It holds no FRMCS session surface.
package main

import (
	"flag"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/mmt-studio/railway-apps-go/ai-side/libs/aibridge"
)

var (
	statusAddr      = flag.String("status-addr", "", "HTTP status/healthz/event/transcripts address (required)")
	advisoryURL     = flag.String("advisory-url", "", "advisory-messaging operator endpoint; empty = pure observation")
	advisoryTargets = flag.String("advisory-targets", "", "Comma-separated FRMCS RemoteIds for keyword advisories")
	keywords        = flag.String("keywords", "emergency,fire,obstacle,collision,derail,person on track",
		"Comma-separated safety keywords that raise a critical advisory")
	maxCalls = flag.Int("max-calls", 1000, "Retained call records before oldest are evicted")
)

// Segment is the engine-neutral /event payload: one recognized span
// of speech in one call. The Riva/NIM adapter posts these as
// recognition results stream in; the tier-1 tester posts them
// directly.
type Segment struct {
	CallID  string `json:"callId"`
	Lang    string `json:"lang,omitempty"`
	Text    string `json:"text"`
	BeginMs int64  `json:"beginMs"`
	EndMs   int64  `json:"endMs,omitempty"`
	Final   bool   `json:"final"`
	Source  string `json:"source,omitempty"` // e.g. "riva:parakeet-1.1b"
}

// CallRecord is the assembled transcript of one call.
type CallRecord struct {
	CallID   string    `json:"callId"`
	Segments []Segment `json:"segments"`
	Text     string    `json:"text"`  // final segments joined in time order
	Langs    []string  `json:"langs"` // languages seen
}

type store struct {
	mu    sync.Mutex
	calls map[string]*CallRecord
	order []string // insertion order for eviction
	max   int
}

func (s *store) add(seg Segment) *CallRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.calls[seg.CallID]
	if !ok {
		rec = &CallRecord{CallID: seg.CallID}
		s.calls[seg.CallID] = rec
		s.order = append(s.order, seg.CallID)
		if len(s.order) > s.max {
			delete(s.calls, s.order[0])
			s.order = s.order[1:]
		}
	}
	rec.Segments = append(rec.Segments, seg)
	sort.SliceStable(rec.Segments, func(i, j int) bool {
		return rec.Segments[i].BeginMs < rec.Segments[j].BeginMs
	})
	var finals []string
	langs := map[string]bool{}
	for _, sg := range rec.Segments {
		if sg.Final {
			finals = append(finals, sg.Text)
		}
		if sg.Lang != "" {
			langs[sg.Lang] = true
		}
	}
	rec.Text = strings.Join(finals, " ")
	rec.Langs = rec.Langs[:0]
	for l := range langs {
		rec.Langs = append(rec.Langs, l)
	}
	sort.Strings(rec.Langs)
	cp := *rec // snapshot under lock
	cp.Segments = append([]Segment(nil), rec.Segments...)
	return &cp
}

func (s *store) get(id string) (*CallRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.calls[id]
	if !ok {
		return nil, false
	}
	cp := *rec
	cp.Segments = append([]Segment(nil), rec.Segments...)
	return &cp, true
}

func (s *store) ids() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.order...)
}

func splitCSV(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func main() {
	flag.Parse()
	logger := aibridge.Logger("voice-ai")

	advisory := &aibridge.Forwarder{Name: "advisory", URL: *advisoryURL}
	kws := splitCSV(strings.ToLower(*keywords))
	targets := splitCSV(*advisoryTargets)
	calls := &store{calls: map[string]*CallRecord{}, max: *maxCalls}

	var segments, advisories aibridge.Counter

	matchKeyword := func(text string) string {
		lower := strings.ToLower(text)
		for _, kw := range kws {
			if strings.Contains(lower, kw) {
				return kw
			}
		}
		return ""
	}

	eventH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		var seg Segment
		if err := aibridge.DecodeJSON(r, &seg); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if seg.CallID == "" || seg.Text == "" {
			http.Error(w, "callId and text required", http.StatusBadRequest)
			return
		}
		segments.Inc()
		rec := calls.add(seg)

		out := map[string]any{"callId": rec.CallID, "segments": len(rec.Segments)}
		if kw := matchKeyword(seg.Text); kw != "" && seg.Final && len(targets) > 0 {
			text := "AI VOICE (call " + seg.CallID + "): safety keyword \"" + kw +
				"\" heard: \"" + seg.Text + "\""
			res, err := advisory.Post(r.Context(), map[string]any{
				"kind": "critical", "text": text, "targets": targets,
			})
			if err != nil && err != aibridge.ErrDisabled {
				logger.Printf("advisory forward: %v", err)
			}
			if res != nil {
				advisories.Inc()
				logger.Printf("ADVISORY call=%s keyword=%q", seg.CallID, kw)
				out["advisory"] = res
				out["keyword"] = kw
			}
		}
		aibridge.WriteJSON(w, http.StatusOK, out)
	})

	transcriptsH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/transcripts")
		id = strings.TrimPrefix(id, "/")
		if id == "" {
			aibridge.WriteJSON(w, http.StatusOK, map[string]any{"calls": calls.ids()})
			return
		}
		rec, ok := calls.get(id)
		if !ok {
			http.Error(w, "unknown callId", http.StatusNotFound)
			return
		}
		aibridge.WriteJSON(w, http.StatusOK, rec)
	})

	aibridge.App{
		Name: "voice-ai",
		Extra: func() map[string]any {
			return map[string]any{
				"counts": map[string]int64{
					"segments":   segments.Value(),
					"advisories": advisories.Value(),
				},
				"forwarders": map[string]any{"advisory": advisory.Stats()},
				"calls":      len(calls.ids()),
				"keywords":   kws,
			}
		},
		Routes: map[string]http.Handler{
			"/event":       eventH,
			"/transcripts": transcriptsH,
			"/transcripts/": transcriptsH,
		},
	}.Main(*statusAddr)
}
