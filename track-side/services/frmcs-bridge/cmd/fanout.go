// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Fanout is the bridge's downstream FRMCS client. Resolves a logical
// service name (Action.Service) to a base URL through the configured
// services map, then POSTs the rendered JSON body to the published
// service endpoint (e.g. advisory-messaging /advisory).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Fanout dispatches rendered rule bodies to the relevant trackside
// service over plain HTTP. Concurrency-safe; per-service counters
// surface in /status.
type Fanout struct {
	services map[string]string
	log      *log.Logger
	http     *http.Client

	mu    sync.Mutex
	stats map[string]*serviceStats
}

type serviceStats struct {
	Sent   atomic.Uint64 `json:"-"`
	OK     atomic.Uint64 `json:"-"`
	Failed atomic.Uint64 `json:"-"`
}

// ServiceStatsSnapshot is the immutable form surfaced by /status.
type ServiceStatsSnapshot struct {
	Service string `json:"service"`
	URL     string `json:"url"`
	Sent    uint64 `json:"sent"`
	OK      uint64 `json:"ok"`
	Failed  uint64 `json:"failed"`
}

// NewFanout wires the dispatcher with the resolved service map.
func NewFanout(services map[string]string, logger *log.Logger) *Fanout {
	return &Fanout{
		services: services,
		log:      logger,
		http:     &http.Client{Timeout: 10 * time.Second},
		stats:    map[string]*serviceStats{},
	}
}

// Post sends body as JSON to {services[service]}{endpoint}. The
// downstream services accept arbitrary JSON shapes per their
// published contracts (see service READMEs / cmd/main.go); the bridge
// does not impose its own schema.
func (f *Fanout) Post(ctx context.Context, service, endpoint string, body map[string]any) error {
	base, ok := f.services[service]
	if !ok {
		return fmt.Errorf("service %q not configured in -services-map", service)
	}
	stats := f.statsFor(service)
	stats.Sent.Add(1)

	b, err := json.Marshal(body)
	if err != nil {
		stats.Failed.Add(1)
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+endpoint, bytes.NewReader(b))
	if err != nil {
		stats.Failed.Add(1)
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.http.Do(req)
	if err != nil {
		stats.Failed.Add(1)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		stats.Failed.Add(1)
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("%s %s -> %s: %s", service, endpoint, resp.Status, string(msg))
	}
	stats.OK.Add(1)
	return nil
}

// Snapshot returns the current counters for /status. Order is not
// stable — UIs should sort by service.
func (f *Fanout) Snapshot() []ServiceStatsSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]ServiceStatsSnapshot, 0, len(f.stats))
	for name, s := range f.stats {
		out = append(out, ServiceStatsSnapshot{
			Service: name,
			URL:     f.services[name],
			Sent:    s.Sent.Load(),
			OK:      s.OK.Load(),
			Failed:  s.Failed.Load(),
		})
	}
	return out
}

func (f *Fanout) statsFor(name string) *serviceStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.stats[name]; ok {
		return s
	}
	s := &serviceStats{}
	f.stats[name] = s
	return s
}
