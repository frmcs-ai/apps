// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Minimal status server: /healthz returns 200 once the bridge has
// registered its AE; /status returns the Snapshot JSON. Matches the
// shape used by every other trackside service.
package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

// StatusServer is the observability listener.
type StatusServer struct {
	addr   string
	bridge *Bridge
	log    *log.Logger
	srv    *http.Server
}

// NewStatusServer constructs the listener. addr=="" disables it.
func NewStatusServer(addr string, bridge *Bridge, logger *log.Logger) *StatusServer {
	return &StatusServer{addr: addr, bridge: bridge, log: logger}
}

// Start binds the listener. Returns nil when addr is empty.
func (s *StatusServer) Start(ctx context.Context) error {
	if s.addr == "" {
		s.log.Printf("status server disabled (addr empty)")
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		includeSubs := strings.EqualFold(r.URL.Query().Get("subs"), "true")
		snap := s.bridge.Snapshot(includeSubs)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	})
	s.srv = &http.Server{
		Addr:              s.addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	ln, err := listen(ctx, s.addr)
	if err != nil {
		return err
	}
	go func() {
		s.log.Printf("status server up on %s (/healthz, /status)", s.addr)
		if err := s.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.log.Printf("status server: %v", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.srv.Shutdown(shutCtx)
	}()
	return nil
}
