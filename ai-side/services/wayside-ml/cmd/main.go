// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// wayside-ml — AI sidecar for predictive maintenance over the oneM2M
// wayside sensor estate (axle counters, hot-box detectors, point
// machines; UIC FRMCS FRS §11.15 critical advisories carry the
// output). An anomaly-scoring engine (NVIDIA RAPIDS cuML in
// production, pure-Python fallback for CPU boxes; see ../rapids/)
// posts scored events to /event; scores at or above threshold raise a
// critical advisory through the conformant advisory-messaging
// service toward depot / maintenance targets.
//
// Holds no FRMCS session surface (design rule 2,
// docs/FRMCS-APPS-ACCELERATION.md); vital applications untouched.
package main

import (
	"flag"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/mmt-studio/railway-apps-go/ai-side/libs/aibridge"
)

var (
	statusAddr      = flag.String("status-addr", "", "HTTP status/healthz/event/anomalies address (required)")
	advisoryURL     = flag.String("advisory-url", "", "advisory-messaging operator endpoint")
	advisoryTargets = flag.String("advisory-targets", "", "Comma-separated default FRMCS RemoteIds for anomaly advisories")
	scoreThreshold  = flag.Float64("score-threshold", 0.8, "Anomaly scores >= this raise a critical advisory")
)

// Anomaly is the engine-neutral /event payload: one scored
// observation window for one sensor. The RAPIDS job posts these; the
// tier-1 tester posts them directly.
type Anomaly struct {
	Sensor  string            `json:"sensor"`  // e.g. "pm-017" (point machine 17)
	Kind    string            `json:"kind"`    // e.g. "point-machine-current"
	Score   float64           `json:"score"`   // 0..1, higher = more anomalous
	Window  string            `json:"window,omitempty"`  // e.g. "2026-07-28T06:00/07:00"
	Details map[string]string `json:"details,omitempty"` // engine features, model id
	Targets []string          `json:"targets,omitempty"` // overrides -advisory-targets
}

type outcome struct {
	Anomaly
	Action   string `json:"action"` // "advised" | "recorded"
	Advisory any    `json:"advisory,omitempty"`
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
	logger := aibridge.Logger("wayside-ml")

	advisory := &aibridge.Forwarder{Name: "advisory", URL: *advisoryURL}
	defaultTargets := splitCSV(*advisoryTargets)

	var (
		events   aibridge.Counter
		advised  aibridge.Counter
		recorded aibridge.Counter
		mu       sync.Mutex
		history  []outcome
	)

	eventH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		var a Anomaly
		if err := aibridge.DecodeJSON(r, &a); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if a.Sensor == "" || a.Kind == "" {
			http.Error(w, "sensor and kind required", http.StatusBadRequest)
			return
		}
		events.Inc()
		out := outcome{Anomaly: a, Action: "recorded"}
		if a.Score >= *scoreThreshold {
			targets := a.Targets
			if len(targets) == 0 {
				targets = defaultTargets
			}
			if len(targets) > 0 {
				text := "AI WAYSIDE: " + a.Kind + " anomaly on " + a.Sensor +
					" (score " + trimFloat(a.Score) + ")"
				if a.Window != "" {
					text += " window " + a.Window
				}
				res, err := advisory.Post(r.Context(), map[string]any{
					"kind": "critical", "text": text, "targets": targets,
				})
				if err != nil && err != aibridge.ErrDisabled {
					logger.Printf("advisory forward: %v", err)
				}
				if res != nil {
					out.Action = "advised"
					out.Advisory = res
					advised.Inc()
					logger.Printf("ADVISED sensor=%s kind=%s score=%.2f",
						a.Sensor, a.Kind, a.Score)
				}
			}
		}
		if out.Action == "recorded" {
			recorded.Inc()
		}
		mu.Lock()
		history = append(history, out)
		if len(history) > 200 {
			history = history[len(history)-200:]
		}
		mu.Unlock()
		aibridge.WriteJSON(w, http.StatusOK, out)
	})

	anomaliesH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		mu.Lock()
		cp := append([]outcome(nil), history...)
		mu.Unlock()
		aibridge.WriteJSON(w, http.StatusOK, map[string]any{"anomalies": cp})
	})

	aibridge.App{
		Name: "wayside-ml",
		Extra: func() map[string]any {
			return map[string]any{
				"counts": map[string]int64{
					"events":   events.Value(),
					"advised":  advised.Value(),
					"recorded": recorded.Value(),
				},
				"forwarders":     map[string]any{"advisory": advisory.Stats()},
				"scoreThreshold": *scoreThreshold,
			}
		},
		Routes: map[string]http.Handler{
			"/event":     eventH,
			"/anomalies": anomaliesH,
		},
	}.Main(*statusAddr)
}

func trimFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', 2, 64)
}
