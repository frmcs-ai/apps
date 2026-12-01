// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// HTTP server that receives oneM2M notifications from the CSE and
// hands them to the Bridge. Notification body shape per ETSI
// TS-0001 §7.5 / TS-0004:
//
//   { "m2m:sgn": { "sur": "/id-in/.../sub-rn",
//                  "nev": { "rep": { "<resource>": { ... } }, "net": <int> } } }
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"
)

// NotifyServer terminates the CSE's HTTP push channel.
type NotifyServer struct {
	addr   string
	bridge *Bridge
	log    *log.Logger
	srv    *http.Server
}

// NewNotifyServer wires the listener with the bridge as the dispatcher.
func NewNotifyServer(addr string, bridge *Bridge, logger *log.Logger) *NotifyServer {
	return &NotifyServer{addr: addr, bridge: bridge, log: logger}
}

// Start launches the listener and arranges graceful shutdown on
// ctx.Done. Returns once the listener is bound (or immediately if
// addr is empty).
func (n *NotifyServer) Start(ctx context.Context) error {
	if n.addr == "" {
		return errors.New("notify-listen is required")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/notify", n.handleNotify)
	n.srv = &http.Server{
		Addr:              n.addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
	}
	ln, err := listen(ctx, n.addr)
	if err != nil {
		return err
	}
	go func() {
		n.log.Printf("notify listener up on %s (POST /notify)", n.addr)
		if err := n.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			n.log.Printf("notify server: %v", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = n.srv.Shutdown(shutCtx)
	}()
	return nil
}

func (n *NotifyServer) handleNotify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ev, ok := parseNotification(raw)
	if !ok {
		// Some CSEs send a verification GET-like POST with an
		// empty/different body when first wiring a subscription.
		// Acknowledge without dispatch.
		n.log.Printf("notify: ignoring non-sgn body")
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := n.bridge.OnNotification(r.Context(), ev); err != nil {
		n.log.Printf("notify dispatch: %v", err)
		// Returning 200 anyway — oneM2M retries on 5xx and we don't
		// want to flood the CSE for downstream fan-out failures.
	}
	w.WriteHeader(http.StatusOK)
}

// NotificationEvent is the bridge-internal flattened view of an
// m2m:sgn notification.
type NotificationEvent struct {
	SubscriptionRef string         // sur — e.g. /id-in/.../sub-rn
	NetCode         int            // net — 1 update of res, 3 create of child, ...
	Resource        map[string]any // rep — first inner object (e.g. m2m:cin)
	ResourceType    string         // the key from rep ("m2m:cin", "m2m:cnt", ...)
	Raw             map[string]any // original m2m:sgn (kept for debugging)
}

func parseNotification(raw map[string]any) (NotificationEvent, bool) {
	sgn, ok := raw["m2m:sgn"].(map[string]any)
	if !ok {
		return NotificationEvent{}, false
	}
	ev := NotificationEvent{Raw: sgn}
	if s, ok := sgn["sur"].(string); ok {
		ev.SubscriptionRef = s
	}
	nev, _ := sgn["nev"].(map[string]any)
	if nev == nil {
		// No event payload (verification request style). Treat as a
		// non-dispatchable but valid signal so we ack 200.
		return ev, true
	}
	if n, ok := nev["net"].(float64); ok {
		ev.NetCode = int(n)
	}
	if rep, ok := nev["rep"].(map[string]any); ok {
		for k, v := range rep {
			if obj, ok := v.(map[string]any); ok {
				ev.ResourceType = k
				ev.Resource = obj
				break
			}
		}
	}
	return ev, true
}
