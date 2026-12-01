// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// pis — On-board Passenger Information System (display receiver).
//
// Specs: UIC FRMCS FRS §11.22 PIS — distribution of passenger-facing
// announcements and sign content from the trackside PIS back-office
// to on-board displays and PA. FIS §4.7 PIS flows; TOBA FRS §11.22.
//
// This service is a *receiver*: it accepts incoming PIS sessions
// (announcements pushed by trackside) and terminates the announcement
// text carried as MCData standalone SDS (3GPP TS 24.282 §9.2.2.2.2)
// through the track-side MCData server, exposing the last-N sessions
// and the SDS inbox for the on-board HMI to render.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

var (
	localAppIP = flag.String("pis-local-ip", "127.0.0.1", "Local application IPv4 address (also the MCData client's)")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/announcements address. Empty = disabled.")
	acceptCats = flag.String("pis-accept-category", "pis-announce,pis-display",
		"Comma-separated CommunicationCategory values accepted (FRS §11.22)")
	maxKeep = flag.Int("pis-max-keep", 64, "Number of recent session notifications to keep in-memory")

	// MCData SDS termination (TS 24.282). Empty -pis-sds-server means this
	// deployment carries no MCData SDS: only session notifications are
	// recorded and /announcements says so.
	sdsServer   = flag.String("pis-sds-server", "", "host:port of the track-side MCData server SIP listener (TS 24.282). Empty = MCData SDS not deployed.")
	sdsPSI      = flag.String("pis-sds-psi", "", "Participating MCData function PSI (TS 24.282 §6.2.4.1)")
	sdsMCDataID = flag.String("pis-sds-mcdata-id", "", "This train's PIS MCData ID (SIP URI), the trackside's SDS target")
	sdsClientID = flag.String("pis-sds-client-id", "", "MCData client ID (<mcdata-client-id>, TS 24.282 §9.2.2.2.1 item 2b)")
	sdsPort     = flag.Int("pis-sds-sip-port", 0, "Local UDP port of the MCData client (registered Contact port)")
	sdsExpires  = flag.Int("pis-sds-register-expires", 0, "Registration lifetime in seconds (RFC 3261 §10.2.1.1)")
	sdsMaxBytes = flag.Int("pis-sds-max-data-size-sds-bytes", 0, "<max-data-size-sds-bytes> of the MCData service configuration (TS 24.484; TS 24.282 §11.1 item 3)")
)

type announcement struct {
	SessionID obapp.SessionId             `json:"sessionId"`
	RemoteID  obapp.RemoteId              `json:"remoteId"`
	Category  obapp.CommunicationCategory `json:"category"`
	At        time.Time                   `json:"at"`
}

type pisState struct {
	mu      sync.RWMutex
	history []announcement
	client  *mcdata.Client // nil when MCData SDS is not deployed
}

func (s *pisState) add(a announcement) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append(s.history, a)
	if len(s.history) > *maxKeep {
		s.history = s.history[len(s.history)-*maxKeep:]
	}
}

func (s *pisState) Stats() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]announcement, len(s.history))
	copy(out, s.history)
	st := map[string]any{"pis": map[string]any{"count": len(out), "recent": out}}
	if s.client == nil {
		st["mcdata"] = "not deployed"
	} else {
		st["mcdata"] = s.client.Snapshot()
	}
	return st
}

func main() {
	state := &pisState{}
	frmcsapp.App{
		Name:            "pis",
		Description:     "On-board Passenger Information display (UIC FRMCS FRS §11.22; TOBA FRS §11.22) over MCData SDS (TS 24.282)",
		AppCategory:     "ext.pis",
		DefaultStaticID: "pis-onboard-01",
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
				rt.Log.Printf("MCData SDS not deployed (-pis-sds-server empty): session notifications only, no announcement text is received")
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "pis",
				Extra:   state.Stats,
				Routes: map[string]http.Handler{
					"/announcements": announcementsHandler(state),
				},
			}.Start(ctx, rt)
		},
		OnIncomingSession: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.IncomingSessionNotifData) (obapp.IncomingSessionNotificationResponseData, error) {
			if rt.Router.Decide(ev.CommunicationCategory) != frmcsapp.PolicyAccept {
				return obapp.Reject(), nil
			}
			state.add(announcement{
				SessionID: ev.SessionId,
				RemoteID:  ev.RemoteId,
				Category:  ev.CommunicationCategory,
				At:        time.Now().UTC(),
			})
			rt.Log.Printf("pis: session sid=%s from=%s cat=%s", ev.SessionId, ev.RemoteId, ev.CommunicationCategory)
			return obapp.Accept(rt.Router.LocalAppIP), nil
		},
	}.Main()
}

// announcementsHandler returns the session notifications and, when
// MCData is deployed, the SDS inbox (announcement text and sender).
func announcementsHandler(s *pisState) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		hist := make([]announcement, len(s.history))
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
