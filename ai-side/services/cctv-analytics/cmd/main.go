// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// cctv-analytics — AI sidecar for the CCTV FRMCS application.
// Consumes object detections from a video-analytics engine (NVIDIA
// DeepStream in production; see ../deepstream/) and turns armed-zone
// hits into UIC FRMCS FRS §11.7 trackside maintenance warnings and
// FRS §11.15 critical advisories — dispatched exclusively through the
// conformant trackside-warning and advisory-messaging services'
// operator endpoints. Holds no FRMCS session surface of its own
// (design rule 2, docs/FRMCS-APPS-ACCELERATION.md).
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
)

var (
	statusAddr    = flag.String("status-addr", "", "HTTP status/healthz/event address (required)")
	warnURL       = flag.String("warn-url", "", "trackside-warning operator endpoint, e.g. http://127.0.0.1:8402/warn")
	advisoryURL   = flag.String("advisory-url", "", "advisory-messaging operator endpoint, e.g. http://127.0.0.1:8403/advisory")
	zonesFile     = flag.String("zones", "", "JSON camera-zone config (required); see deepstream/zones.sample.json")
	minConfidence = flag.Float64("min-confidence", 0.5, "Detections below this confidence are suppressed")
)

// Zone arms one camera: which object classes matter there, where it
// is, and who must be told. Targets are FRMCS RemoteIds handed to the
// conformant services — the sidecar never resolves or contacts them.
type Zone struct {
	Location        string   `json:"location"`        // e.g. "LC-241 level crossing, km 87.4"
	ArmedClasses    []string `json:"armedClasses"`    // e.g. ["person","vehicle"]
	WarnTargets     []string `json:"warnTargets"`     // FRS §11.7 recipients (approaching trains, lookouts)
	AdvisoryTargets []string `json:"advisoryTargets"` // FRS §11.15 recipients (dispatcher console)
}

type zonesConfig struct {
	Cameras map[string]Zone `json:"cameras"`
}

// Detection is the engine-neutral /event payload. The DeepStream
// adapter maps nvmsgconv output onto this schema; the tier-1
// conformance tester posts it directly.
type Detection struct {
	Camera     string    `json:"camera"`
	Class      string    `json:"class"`
	Confidence float64   `json:"confidence"`
	TsMs       int64     `json:"tsMs,omitempty"`
	BBox       []float64 `json:"bbox,omitempty"`   // [x, y, w, h] normalized
	Source     string    `json:"source,omitempty"` // engine identifier, e.g. "deepstream:peoplenet"
}

type decision struct {
	Action   string          `json:"action"` // "warned" | "suppressed"
	Reason   string          `json:"reason,omitempty"`
	Location string          `json:"location,omitempty"`
	Text     string          `json:"text,omitempty"`
	Warn     json.RawMessage `json:"warn,omitempty"`     // trackside-warning per-target results
	Advisory json.RawMessage `json:"advisory,omitempty"` // advisory-messaging per-target results
}

func main() {
	flag.Parse()
	logger := aibridge.Logger("cctv-analytics")

	if *zonesFile == "" {
		logger.Fatal("-zones is required (camera-zone config)")
	}
	raw, err := os.ReadFile(*zonesFile)
	if err != nil {
		logger.Fatalf("read zones: %v", err)
	}
	var zones zonesConfig
	if err := json.Unmarshal(raw, &zones); err != nil {
		logger.Fatalf("parse zones: %v", err)
	}

	warn := &aibridge.Forwarder{Name: "warn", URL: *warnURL}
	advisory := &aibridge.Forwarder{Name: "advisory", URL: *advisoryURL}

	var (
		events     aibridge.Counter
		warned     aibridge.Counter
		suppressed aibridge.Counter
		mu         sync.Mutex
		recent     []decision // last decisions, newest last, capped
	)

	remember := func(d decision) {
		mu.Lock()
		recent = append(recent, d)
		if len(recent) > 100 {
			recent = recent[len(recent)-100:]
		}
		mu.Unlock()
	}

	handle := func(ctx context.Context, det Detection) decision {
		zone, ok := zones.Cameras[det.Camera]
		if !ok {
			return decision{Action: "suppressed", Reason: "unknown-camera"}
		}
		armed := false
		for _, c := range zone.ArmedClasses {
			if c == det.Class {
				armed = true
				break
			}
		}
		if !armed {
			return decision{Action: "suppressed", Reason: "class-not-armed"}
		}
		if det.Confidence < *minConfidence {
			return decision{Action: "suppressed", Reason: "below-confidence"}
		}

		text := "AI CCTV: " + det.Class + " detected at " + zone.Location +
			" (camera " + det.Camera + ")"
		d := decision{Action: "warned", Location: zone.Location, Text: text}

		if len(zone.WarnTargets) > 0 {
			res, err := warn.Post(ctx, map[string]any{
				"severity": "critical",
				"location": zone.Location,
				"text":     text,
				"targets":  zone.WarnTargets,
			})
			if err != nil && err != aibridge.ErrDisabled {
				logger.Printf("warn forward: %v", err)
			}
			d.Warn = res
		}
		if len(zone.AdvisoryTargets) > 0 {
			res, err := advisory.Post(ctx, map[string]any{
				"kind":    "critical",
				"text":    text,
				"targets": zone.AdvisoryTargets,
			})
			if err != nil && err != aibridge.ErrDisabled {
				logger.Printf("advisory forward: %v", err)
			}
			d.Advisory = res
		}
		return d
	}

	eventH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		var det Detection
		if err := aibridge.DecodeJSON(r, &det); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if det.Camera == "" || det.Class == "" {
			http.Error(w, "camera and class required", http.StatusBadRequest)
			return
		}
		events.Inc()
		d := handle(r.Context(), det)
		if d.Action == "warned" {
			warned.Inc()
			logger.Printf("WARNED camera=%s class=%s conf=%.2f -> %s",
				det.Camera, det.Class, det.Confidence, d.Location)
		} else {
			suppressed.Inc()
		}
		remember(d)
		aibridge.WriteJSON(w, http.StatusOK, d)
	})

	aibridge.App{
		Name: "cctv-analytics",
		Extra: func() map[string]any {
			mu.Lock()
			rec := append([]decision(nil), recent...)
			mu.Unlock()
			return map[string]any{
				"counts": map[string]int64{
					"events":     events.Value(),
					"warned":     warned.Value(),
					"suppressed": suppressed.Value(),
				},
				"forwarders": map[string]any{"warn": warn.Stats(), "advisory": advisory.Stats()},
				"cameras":    len(zones.Cameras),
				"recent":     rec,
			}
		},
		Routes: map[string]http.Handler{"/event": eventH},
	}.Main(*statusAddr)
}
