// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// tcms — On-board Train Control & Management gateway.
//
// Specs: UIC FRMCS FRS §11.8 TCMS remote-diagnostics & control;
// FIS §4.5 TCMS flows; ERA Subset-147 v1.0.0 consist network +
// IEC 61375-2-5 URI addressing. TOBA FRS §11.8 scopes the on-board
// side.
//
// This is the TCMS *agent* — it sits on the Ethernet Consist Network
// (ECN) inside the train, collects telegrams from per-car TCN
// participants (brake, traction, HVAC, etc), and relays selected
// telemetry outbound on an OB_APP session to the trackside TCMS
// back-office.
//
// Two ingest paths:
//
//   - TRDP multicast listener on the consist network (configured via
//     -trdp-group / -trdp-port / -trdp-iface). Joins the multicast
//     group and decodes inbound Subset-147 PD telegrams.
//   - POST /telegram for test harnesses that don't want to simulate
//     the multicast path.
//
// The consist-network URI (§9.4.1 remoteId format) identifies the
// on-board participant; `-consist-uri` is its self-identity.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset147"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

var (
	localAppIP = flag.String("tcms-local-ip", "127.0.0.1", "Local application IPv4 address")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/telemetry address. Empty = disabled.")

	tcmsCategory = flag.String("tcms-category", "tcms-mgmt",
		"CommunicationCategory for TCMS sessions (FRS §11.8)")

	consistURI = flag.String("consist-uri", "tcms-onboard.gw@veh1.consist1.train1",
		"This agent's IEC 61375-2-5 consist-network URI (§9.4.1)")

	backOfficeURI = flag.String("tcms-back-office", "",
		"Trackside TCMS back-office functional-alias URI (empty = no outbound session)")

	// TRDP multicast listener — IEC 61375-2-3 conventions.
	trdpGroup = flag.String("trdp-group", "239.255.0.1",
		"IPv4 multicast group for TRDP PD telegrams (IEC 61375-2-3 Annex D)")
	trdpPort = flag.Int("trdp-port", 17224, "UDP port for TRDP PD telegrams")
	trdpIface = flag.String("trdp-iface", "",
		"Local interface to join the multicast group on (empty = OS default)")
	trdpEnable = flag.Bool("trdp-enable", true,
		"Enable the TRDP multicast listener")
)

type tcmsState struct {
	mu          sync.RWMutex
	lastComId   uint32
	lastRx      time.Time
	telegramsRx int
	telegramsTx int
	sessionID   obapp.SessionId
}

func (s *tcmsState) Stats() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return map[string]any{
		"tcms": map[string]any{
			"consist_uri":   *consistURI,
			"session_id":    s.sessionID,
			"telegrams_rx":  s.telegramsRx,
			"telegrams_tx":  s.telegramsTx,
			"last_com_id":   s.lastComId,
			"last_rx":       s.lastRx.UTC().Format(time.RFC3339Nano),
		},
	}
}

func main() {
	state := &tcmsState{}
	var listener *TRDPListener
	frmcsapp.App{
		Name:            "tcms",
		Description:     "On-board TCMS gateway (UIC FRMCS FRS §11.8; TOBA FRS §11.8; ERA Subset-147; IEC 61375-2-3)",
		AppCategory:     obapp.AppTCMS,
		DefaultStaticID: "tcms-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			if _, err := subset147.ParseURI(*consistURI); err != nil {
				return fmt.Errorf("invalid -consist-uri %q: %w", *consistURI, err)
			}
			rt.Router = frmcsapp.NewCategoryRouter(
				obapp.V4From(obapp.Ipv4Address(*localAppIP)),
				obapp.CommunicationCategory(*tcmsCategory),
			)
			if *backOfficeURI != "" {
				out, err := rt.Client.OpenSession(ctx, rt.Session.DynamicId, obapp.OBSessionOpenData{
					LocalAppIPAddress:     obapp.V4From(obapp.Ipv4Address(*localAppIP)),
					CommunicationCategory: obapp.CommunicationCategory(*tcmsCategory),
					Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(*backOfficeURI)},
				})
				if err != nil {
					return fmt.Errorf("open back-office session: %w", err)
				}
				rt.TrackOutgoing(out.SessionId, obapp.RemoteId(*backOfficeURI), obapp.CommunicationCategory(*tcmsCategory))
				state.mu.Lock()
				state.sessionID = out.SessionId
				state.mu.Unlock()
				rt.Log.Printf("tcms: opened back-office sid=%s to=%s", out.SessionId, *backOfficeURI)
			}
			if *trdpEnable {
				group := net.ParseIP(*trdpGroup)
				if group == nil {
					return fmt.Errorf("invalid -trdp-group %q", *trdpGroup)
				}
				var iface *net.Interface
				if *trdpIface != "" {
					i, err := net.InterfaceByName(*trdpIface)
					if err != nil {
						return fmt.Errorf("lookup -trdp-iface %q: %w", *trdpIface, err)
					}
					iface = i
				}
				l, err := StartTRDPListener(group, *trdpPort, iface, func(pd subset147.PDTelegram) {
					state.mu.Lock()
					state.telegramsRx++
					state.lastComId = pd.Header.ComID
					state.lastRx = time.Now()
					state.mu.Unlock()
					rt.Log.Printf("tcms: trdp com_id=%d seq=%d len=%d", pd.Header.ComID, pd.Header.SeqNo, len(pd.Payload))
				})
				if err != nil {
					rt.Log.Printf("tcms: trdp listener disabled: %v", err)
				} else {
					listener = l
					rt.Log.Printf("tcms: trdp listener joined %s:%d", *trdpGroup, *trdpPort)
					go func() {
						<-ctx.Done()
						l.Stop()
					}()
				}
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "tcms",
				Extra: func() map[string]any {
					out := state.Stats()
					if listener != nil {
						out["trdp"] = listener.Stats()
					}
					return out
				},
				Routes: map[string]http.Handler{
					"/telegram": telegramHandler(rt, state),
				},
			}.Start(ctx, rt)
		},
	}.Main()
}

// telegramHandler accepts POST /telegram with a TRDP PD payload.
// Retained alongside the multicast listener so test harnesses can
// inject frames without joining a group.
func telegramHandler(rt *frmcsapp.Runtime, s *tcmsState) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			ComID      uint32 `json:"com_id"`
			PayloadB64 string `json:"payload_b64"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, fmt.Sprintf("decode: %v", err), http.StatusBadRequest)
			return
		}
		payload, err := base64Decode(body.PayloadB64)
		if err != nil {
			http.Error(w, fmt.Sprintf("payload: %v", err), http.StatusBadRequest)
			return
		}
		pd := subset147.PDTelegram{
			Header:  subset147.PDHeader{ComID: body.ComID},
			Payload: payload,
		}
		encoded := pd.Encode()
		s.mu.Lock()
		s.telegramsRx++
		s.lastComId = body.ComID
		s.lastRx = time.Now()
		s.mu.Unlock()
		rt.Log.Printf("tcms: telegram com_id=%d bytes=%d", body.ComID, len(encoded))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"encoded_bytes": len(encoded)})
	})
}
