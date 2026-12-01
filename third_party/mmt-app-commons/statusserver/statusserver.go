// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package statusserver is the operator HTTP surface every service on
// both planes mounts: /healthz, /status (the service name plus whatever
// the service contributes) and the service's own routes. The railway
// bootstrap adds its gateway session counts through Extra; the
// public-safety bootstrap and the field radios use it as is.
//
// It is also where authentication is enforced, because it is the one
// place every service's routes pass through. Routes that only report
// go in Routes and stay open; routes that change what the system does
// go in Mutating, each naming the authorisation it needs, and are
// wrapped by the Guard. A service that declares a mutating route and
// supplies no guard does not start: every operator surface in this
// estate once answered any caller that could reach the port, and it
// got that way by omission rather than by decision, so omission is
// what this refuses. Running without authentication stays available
// through a guard that says so, and /status then says so too.
package statusserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

// Extra lets a service contribute top-level fields to /status. Called
// once per request; must be safe for concurrent use.
type Extra func() map[string]any

// Server configures the operator HTTP server.
type Server struct {
	// Addr is the bind address (e.g. ":8080"). Empty = disabled.
	Addr string
	// Service is the service name echoed in the /status body.
	Service string
	// Extra, if non-nil, provides additional top-level status fields.
	Extra Extra
	// Routes registers extra handlers beside /status and /healthz;
	// keys are http.ServeMux patterns. These are read-only surfaces:
	// anything that changes what the system does belongs in Mutating.
	Routes map[string]http.Handler
	// Mutating registers the routes that change something, each with
	// the authorisation a caller needs. A service that declares any
	// of these and supplies no Guard does not start — see Start.
	Mutating map[string]Protected
	// Guard decides who may reach a Mutating route. It is required
	// whenever Mutating is non-empty, and is reported on /status in
	// both of its states so that an unauthenticated deployment is
	// visible rather than assumed.
	Guard Guard
	// Log receives the listen / failure lines.
	Log *log.Logger
}

// Start spawns the server in a goroutine; ctx.Done shuts it down. When
// Addr is empty it logs and returns nil.
func (s Server) Start(ctx context.Context) error {
	logf := func(string, ...any) {}
	if s.Log != nil {
		logf = s.Log.Printf
	}
	if s.Addr == "" {
		logf("status server disabled (Addr empty)")
		return nil
	}
	// A service that exposes operations which change what the system
	// does, and has no guard in front of them, must not start. Every
	// operator surface in this estate once answered any caller that
	// could reach the port; that happened by omission, so omission is
	// what this refuses. Running unauthenticated stays possible, by
	// supplying a guard that says so out loud.
	if len(s.Mutating) > 0 && s.Guard == nil {
		return fmt.Errorf("statusserver: %s exposes %d operation(s) that change the system and no Guard was supplied; configure authentication, or supply a guard that states why this deployment runs without it", s.Service, len(s.Mutating))
	}
	for path, p := range s.Mutating {
		if len(p.Scopes) == 0 {
			return fmt.Errorf("statusserver: %s route %s changes the system but names no authorisation; state which scope it requires", s.Service, path)
		}
		if p.Handler == nil {
			return fmt.Errorf("statusserver: %s route %s has no handler", s.Service, path)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/status", func(w http.ResponseWriter, _ *http.Request) {
		out := map[string]any{"service": s.Service}
		if s.Extra != nil {
			for k, v := range s.Extra() {
				out[k] = v
			}
		}
		// The guard's disclosure is written last, so a service cannot
		// overwrite the statement of whether it is guarded — including
		// by accident, with an unrelated field of the same name.
		if s.Guard != nil {
			out["authentication"] = s.Guard.Status()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	for path, h := range s.Routes {
		mux.Handle(path, h)
	}
	for path, p := range s.Mutating {
		mux.Handle(path, s.Guard.ProtectScopes(p.Handler, p.Scopes))
	}
	// Bind here rather than inside the goroutine. ListenAndServe does
	// both, so a failure to bind — the port already taken, a address
	// that does not exist on this host — used to surface as a log line
	// from a background goroutine while Start had already returned nil
	// and the caller had already reported itself ready. For a process
	// whose entire job is to answer on this port, that is the failure
	// that most needs to be fatal, and it was the quietest.
	ln, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return fmt.Errorf("statusserver: %s cannot listen on %s: %w", s.Service, s.Addr, err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		logf("status server listening on %s", ln.Addr())
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			logf("status server: %v", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	return nil
}
