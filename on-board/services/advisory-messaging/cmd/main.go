// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// advisory-messaging — On-board Driver Advisory Message receiver.
//
// Specs: UIC FRMCS FRS §11.15 Critical advisory messaging +
// FRS §11.25 Driver advisory system (DAS / EEM). FIS §4.8 advisory
// flows; TOBA FRS §11.15 / §11.25 scope the on-board side.
//
// This service is a *receiver* — it accepts incoming advisory sessions
// from the trackside (OB_APP incoming-session notifications) and
// terminates the advisory text carried as MCData standalone SDS
// (3GPP TS 24.282 §9.2.2.2.2) through the track-side MCData server,
// answering DELIVERED / READ dispositions (§12.2.1). It exposes the
// last-N sessions and the SDS inbox for the driver's HMI.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

var (
	localAppIP = flag.String("advisory-local-ip", "127.0.0.1", "Local application IPv4 address (also the MCData client's)")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/messages address. Empty = disabled.")

	acceptCats = flag.String("advisory-accept-category",
		"advisory-critical,advisory-driver",
		"Comma-separated CommunicationCategory values accepted — covers FRS §11.15 critical + §11.25 driver advisory")

	maxKeep = flag.Int("advisory-max-keep", 128, "Number of recent session notifications to keep in-memory")

	// MCData SDS termination (TS 24.282). Empty -advisory-sds-server means
	// this deployment carries no MCData SDS: only session notifications
	// are recorded and /messages says so.
	sdsServer   = flag.String("advisory-sds-server", "", "host:port of the track-side MCData server SIP listener (TS 24.282). Empty = MCData SDS not deployed.")
	sdsPSI      = flag.String("advisory-sds-psi", "", "Participating MCData function PSI (TS 24.282 §6.2.4.1)")
	sdsMCDataID = flag.String("advisory-sds-mcdata-id", "", "This cab's MCData ID (SIP URI) — the trackside's SDS target")
	sdsClientID = flag.String("advisory-sds-client-id", "", "MCData client ID (<mcdata-client-id>, TS 24.282 §9.2.2.2.1 item 2b)")
	sdsPort     = flag.Int("advisory-sds-sip-port", 0, "Local UDP port of the MCData client (registered Contact port)")
	sdsExpires  = flag.Int("advisory-sds-register-expires", 0, "Registration lifetime in seconds (RFC 3261 §10.2.1.1)")
	sdsMaxBytes = flag.Int("advisory-sds-max-data-size-sds-bytes", 0, "<max-data-size-sds-bytes> of the MCData service configuration (TS 24.484; TS 24.282 §11.1 item 3)")
)

type message struct {
	SessionID obapp.SessionId             `json:"sessionId"`
	RemoteID  obapp.RemoteId              `json:"remoteId"`
	Category  obapp.CommunicationCategory `json:"category"`
	At        time.Time                   `json:"at"`
}

type advisoryState struct {
	mu      sync.RWMutex
	history []message
	client  *mcdata.Client // nil when MCData SDS is not deployed
}

func (s *advisoryState) add(m message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append(s.history, m)
	if len(s.history) > *maxKeep {
		s.history = s.history[len(s.history)-*maxKeep:]
	}
}

func (s *advisoryState) Stats() map[string]any {
	s.mu.RLock()
	n := len(s.history)
	c := s.client
	s.mu.RUnlock()
	out := map[string]any{"sessions_received": n}
	if c == nil {
		out["mcdata"] = "not deployed"
	} else {
		out["mcdata"] = c.Snapshot()
	}
	return out
}

func main() {
	state := &advisoryState{}
	frmcsapp.App{
		Name:            "advisory-messaging",
		Description:     "On-board advisory messaging receiver (UIC FRMCS FRS §11.15 + §11.25; TOBA FRS §11.15, §11.25) over MCData SDS (TS 24.282)",
		AppCategory:     "ext.advisory",
		DefaultStaticID: "advisory-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				obapp.V4From(obapp.Ipv4Address(*localAppIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			if *sdsServer != "" {
				client, err := mcxsip.StartClient(ctx, mcxsip.ClientOptions{LocalIP: *localAppIP, LocalPort: *sdsPort, Server: *sdsServer,
					MCDataID: *sdsMCDataID, ClientID: *sdsClientID, PSI: *sdsPSI, RegisterExpires: *sdsExpires, MaxSDSBytes: *sdsMaxBytes, Log: rt.Log.Printf})
				if err != nil {
					return fmt.Errorf("mcdata client: %w", err)
				}
				state.mu.Lock()
				state.client = client
				state.mu.Unlock()
				rt.Log.Printf("MCData SDS client %s -> %s", *sdsMCDataID, *sdsServer)
			} else {
				rt.Log.Printf("MCData SDS not deployed (-advisory-sds-server empty): session notifications only, no advisory text is received")
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "advisory-messaging",
				Extra:   state.Stats,
				Routes: map[string]http.Handler{
					"/messages": messagesHandler(state),
					"/read":     readHandler(state),
				},
			}.Start(ctx, rt)
		},
		OnIncomingSession: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.IncomingSessionNotifData) (obapp.IncomingSessionNotificationResponseData, error) {
			if rt.Router.Decide(ev.CommunicationCategory) != frmcsapp.PolicyAccept {
				return obapp.Reject(), nil
			}
			state.add(message{
				SessionID: ev.SessionId,
				RemoteID:  ev.RemoteId,
				Category:  ev.CommunicationCategory,
				At:        time.Now().UTC(),
			})
			rt.Log.Printf("advisory: session sid=%s from=%s cat=%s", ev.SessionId, ev.RemoteId, ev.CommunicationCategory)
			return obapp.Accept(rt.Router.LocalAppIP), nil
		},
	}.Main()
}

// messagesHandler returns the session notifications and, when MCData is
// deployed, the SDS inbox (advisory text, sender, dispositions).
func messagesHandler(s *advisoryState) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		hist := make([]message, len(s.history))
		copy(hist, s.history)
		c := s.client
		s.mu.RUnlock()
		out := map[string]any{"sessions": hist}
		if c == nil {
			out["sds"] = "not deployed"
		} else {
			out["sds"] = c.Inbox()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
}

// readHandler lets the driver HMI acknowledge an advisory: POST
// {message_id} sends the READ notification when the sender asked for it
// (TS 24.282 §12.2.1.1).
func readHandler(s *advisoryState) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		var in struct {
			MessageID string `json:"message_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.RLock()
		c := s.client
		s.mu.RUnlock()
		if c == nil {
			http.Error(w, "MCData SDS not deployed", http.StatusPreconditionFailed)
			return
		}
		if err := c.MarkRead(strings.TrimSpace(in.MessageID)); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
}
