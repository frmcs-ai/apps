// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package aibridge is the shared runtime for FRMCS AI sidecar
// services (cctv-analytics, voice-ai, wayside-ml).
//
// An AI sidecar is an OPERATOR-PLANE client, not an FRMCS
// application: it registers nothing on TS_APP/OB_APP and opens no
// FRMCS sessions. It receives engine events on its /event seam and
// forwards decisions to the operator endpoints of the conformant
// services (trackside-warning:/warn, advisory-messaging:/advisory),
// which own all FRMCS session behaviour. This split is the safety
// argument: the AI can only ever say things that the spec-conformant
// services are already certified to transmit.
//
// The /event seam is deliberately engine-neutral JSON over HTTP: the
// DeepStream, Riva/NIM and RAPIDS adapters POST there in production,
// and the conformance tester POSTs there in tier-1 tests — one code
// path for both.
package aibridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Counter is a concurrency-safe monotonically increasing counter.
type Counter struct{ n atomic.Int64 }

func (c *Counter) Inc() int64      { return c.n.Add(1) }
func (c *Counter) Value() int64    { return c.n.Load() }
func (c *Counter) MarshalJSON() ([]byte, error) { return json.Marshal(c.n.Load()) }

// DecodeJSON reads a bounded JSON body into dst. Limit 1 MiB — the
// same bound the conformance services apply to operator requests.
func DecodeJSON(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, dst)
}

// WriteJSON writes obj as an application/json response.
func WriteJSON(w http.ResponseWriter, code int, obj any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(obj)
}

// Forwarder posts JSON payloads to one operator endpoint of a
// conformant service. A Forwarder with an empty URL is disabled:
// Post records the intent and returns ErrDisabled, so a sidecar
// degrades to observe-only when its output path is not configured.
type Forwarder struct {
	Name string // e.g. "warn", "advisory" — appears in /status
	URL  string // e.g. http://127.0.0.1:8402/warn; empty = disabled

	Sent    Counter
	Failed  Counter
	Skipped Counter // calls while disabled

	client *http.Client
	mu     sync.Mutex
	last   json.RawMessage // last successful downstream response
}

// ErrDisabled marks a Post on a Forwarder with no URL configured.
var ErrDisabled = fmt.Errorf("forwarder disabled (no URL configured)")

func (f *Forwarder) httpClient() *http.Client {
	if f.client == nil {
		f.client = &http.Client{Timeout: 10 * time.Second}
	}
	return f.client
}

// Post sends payload to the forwarder's URL. The downstream JSON
// response (the conformant service's per-target session results) is
// retained for /status and returned raw so callers can pass wire
// evidence back to their own caller.
func (f *Forwarder) Post(ctx context.Context, payload any) (json.RawMessage, error) {
	if f.URL == "" {
		f.Skipped.Inc()
		return nil, ErrDisabled
	}
	body, err := json.Marshal(payload)
	if err != nil {
		f.Failed.Inc()
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.URL, bytes.NewReader(body))
	if err != nil {
		f.Failed.Inc()
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.httpClient().Do(req)
	if err != nil {
		f.Failed.Inc()
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		f.Failed.Inc()
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		f.Failed.Inc()
		return nil, fmt.Errorf("%s: downstream %s: %s", f.Name, resp.Status, out)
	}
	f.Sent.Inc()
	f.mu.Lock()
	f.last = json.RawMessage(out)
	f.mu.Unlock()
	return json.RawMessage(out), nil
}

// Stats reports the forwarder's counters for /status.
func (f *Forwarder) Stats() map[string]any {
	f.mu.Lock()
	last := f.last
	f.mu.Unlock()
	s := map[string]any{
		"url": f.URL, "sent": f.Sent.Value(),
		"failed": f.Failed.Value(), "skipped": f.Skipped.Value(),
	}
	if last != nil {
		s["lastResponse"] = last
	}
	return s
}

// App is an AI sidecar's HTTP surface: /healthz, /status plus the
// service's own routes (at minimum the /event engine seam). It
// mirrors the frmcsapp.StatusServer idiom so operators see one shape
// across the estate — minus any FRMCS session state, which a sidecar
// must not have.
type App struct {
	// Name is the service name echoed in logs and /status.
	Name string
	// Extra, if non-nil, contributes top-level /status fields.
	Extra func() map[string]any
	// Routes registers the service's handlers (e.g. "/event").
	Routes map[string]http.Handler
}

// Serve runs the sidecar's HTTP server on addr until ctx is
// cancelled. It blocks; callers wrap it in Main for signal handling.
func (a App) Serve(ctx context.Context, addr string, logger *log.Logger) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, _ *http.Request) {
		out := map[string]any{"service": a.Name, "plane": "ai-operator"}
		if a.Extra != nil {
			for k, v := range a.Extra() {
				out[k] = v
			}
		}
		WriteJSON(w, http.StatusOK, out)
	})
	for path, h := range a.Routes {
		mux.Handle(path, h)
	}
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() {
		logger.Printf("listening on %s", addr)
		errc <- srv.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errc:
		return err
	}
}

// Main is the one-line entrypoint for a sidecar binary: builds the
// logger, installs SIGINT/SIGTERM handling, serves until stopped.
// Flag parsing stays in the service's main() so each service owns its
// own configuration surface.
func (a App) Main(addr string) {
	logger := log.New(os.Stderr, fmt.Sprintf("[%s] ", a.Name), log.LstdFlags|log.Lmicroseconds)
	if addr == "" {
		logger.Fatal("listen address required (-status-addr)")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := a.Serve(ctx, addr, logger); err != nil {
		logger.Fatalf("serve: %v", err)
	}
	logger.Println("shutdown complete")
}

// Logger builds the standard sidecar logger for services that need it
// before App.Main (e.g. while loading config files).
func Logger(name string) *log.Logger {
	return log.New(os.Stderr, fmt.Sprintf("[%s] ", name), log.LstdFlags|log.Lmicroseconds)
}
