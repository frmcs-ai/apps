// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package fanout posts rendered bodies to the plane's conformant
// services by name: the frmcs-bridge fan-out lifted out, with the
// "name=url,name=url" services map every bridge and copilot runtime
// on both planes configures the same way. An unmapped service is an
// error at call time and at rule-load time (rules.Parse takes the same
// map) — never a silent drop.
package fanout

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// ParseServicesMap parses "name=url,name=url".
func ParseServicesMap(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		name, url, ok := strings.Cut(item, "=")
		name, url = strings.TrimSpace(name), strings.TrimRight(strings.TrimSpace(url), "/")
		if !ok || name == "" || !strings.HasPrefix(url, "http") {
			return nil, fmt.Errorf("services map entry %q is not name=http(s)://host:port", item)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("services map names %q twice", name)
		}
		out[name] = url
	}
	return out, nil
}

// Fanout is the HTTP poster.
type Fanout struct {
	services map[string]string
	http     *http.Client
	mu       sync.Mutex
	stats    map[string]*counters
}

type counters struct{ Sent, OK, Failed int }

// New builds a fan-out over a services map.
func New(services map[string]string, timeout time.Duration) *Fanout {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Fanout{services: services, http: &http.Client{Timeout: timeout}, stats: map[string]*counters{}}
}

// Services lists the mapped names.
func (f *Fanout) Services() map[string]string { return f.services }

// Post sends body as JSON to services[service]+endpoint and returns the
// response body (the downstream service's own result document).
func (f *Fanout) Post(ctx context.Context, service, endpoint string, body map[string]any) (json.RawMessage, error) {
	base, ok := f.services[service]
	if !ok {
		return nil, fmt.Errorf("fanout: service %q is not mapped", service)
	}
	c := f.counter(service)
	f.mu.Lock()
	c.Sent++
	f.mu.Unlock()
	fail := func(err error) (json.RawMessage, error) {
		f.mu.Lock()
		c.Failed++
		f.mu.Unlock()
		return nil, err
	}
	b, err := json.Marshal(body)
	if err != nil {
		return fail(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+endpoint, bytes.NewReader(b))
	if err != nil {
		return fail(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.http.Do(req)
	if err != nil {
		return fail(fmt.Errorf("fanout: %s%s: %w", service, endpoint, err))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fail(fmt.Errorf("fanout: %s%s -> %s: %s", service, endpoint, resp.Status, strings.TrimSpace(string(data))))
	}
	f.mu.Lock()
	c.OK++
	f.mu.Unlock()
	if !json.Valid(data) {
		data, _ = json.Marshal(map[string]string{"raw": string(data)})
	}
	return json.RawMessage(data), nil
}

func (f *Fanout) counter(service string) *counters {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.stats[service]
	if c == nil {
		c = &counters{}
		f.stats[service] = c
	}
	return c
}

// Snapshot is the /status view: per-service counters, sorted by name.
func (f *Fanout) Snapshot() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.services))
	for n := range f.services {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		c := f.stats[n]
		if c == nil {
			c = &counters{}
		}
		out = append(out, map[string]any{"service": n, "url": f.services[n], "sent": c.Sent, "ok": c.OK, "failed": c.Failed})
	}
	return out
}
