// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// ato — On-board Automatic Train Operation (ATO-OB).
//
// Specs: UIC FRMCS FIS Fig 2 (on-board ATO box); FRS §11.5 ATO
// communication; FIS §4.2 ATO flows; ERA Subset-037-3 v4.1.4
// packet-switched FIS binding. TOBA FRS §11.5 scopes the on-board
// side. The on-board ATO opens a session to the trackside ATO-TS at
// mission start and exchanges Journey Profile, Segment Profile, and
// plan-vs-actual reports over it.
//
// On openSessionFinalAnswerNotif Success the service binds a UDP
// U-plane on localAppIPAddress and connects to the
// destApplicationIPAddress (§9.11.1.9.2); inbound Subset-037-3 PDUs
// are decoded by the recv loop and dispatched to bearers.OnRxPDU.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"sync"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

var (
	localAppIP = flag.String("ato-local-ip", "127.0.0.1", "Local ATO-OB application IPv4 address")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/connect address. Empty = disabled.")

	atoCategory = flag.String("ato-category", "ato-comm",
		"CommunicationCategory for ATO sessions (FRS §11.5)")

	defaultATOTS = flag.String("ato-default-ts", "",
		"Default ATO-TS functional-alias URI (empty = must be provided per request)")

	uplanePort     = flag.Int("ato-uplane-port", 27822, "Local UDP port for Subset-037-3 U-plane")
	uplaneDestPort = flag.Int("ato-uplane-dest-port", 27822, "Remote ATO-TS U-plane UDP port")
)

var (
	bearers = newBearerRegistry()
	planes  = newPlaneRegistry()

	pendingMu sync.Mutex
	pending   = make(map[obapp.SessionId]string) // sid → ATO-TS URI
)

func main() {
	frmcsapp.App{
		Name:            "ato",
		Description:     "On-board Automatic Train Operation (UIC FRMCS FRS §11.5; TOBA FRS §11.5; Subset-037-3)",
		AppCategory:     obapp.AppATO,
		DefaultStaticID: "ato-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				obapp.V4From(obapp.Ipv4Address(*localAppIP)),
				obapp.CommunicationCategory(*atoCategory),
			)
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "ato",
				Extra: func() map[string]any {
					return map[string]any{
						"bearer":  bearers.Snapshot(),
						"uplanes": planes.Snapshot(),
					}
				},
				Routes: map[string]http.Handler{
					"/connect":    connectHandler(rt, obapp.V4From(obapp.Ipv4Address(*localAppIP))),
					"/disconnect": disconnectHandler(rt),
					"/send":       sendHandler(rt),
				},
			}.Start(ctx, rt)
		},
		OnOpenSessionFinalAnswer: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
			switch {
			case ev.Success != nil:
				onSessionReady(rt, ev.Success)
			case ev.Failed != nil:
				pendingMu.Lock()
				delete(pending, ev.Failed.SessionId)
				pendingMu.Unlock()
				bearers.Remove(string(ev.Failed.SessionId))
			case ev.Declined != nil:
				pendingMu.Lock()
				delete(pending, ev.Declined.SessionId)
				pendingMu.Unlock()
				bearers.Remove(string(ev.Declined.SessionId))
			}
		},
		OnSessionClosure: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.SessionClosureNotifData) {
			planes.Remove(string(ev.SessionId))
			bearers.Remove(string(ev.SessionId))
			rt.Log.Printf("ato: session closed sid=%s by=%s", ev.SessionId, ev.SessionOriginator)
		},
	}.Main()
}

func onSessionReady(rt *frmcsapp.Runtime, s *obapp.OpenSessionFinalAnswerNotifSuccessData) {
	pendingMu.Lock()
	ts, ok := pending[s.SessionId]
	if ok {
		delete(pending, s.SessionId)
	}
	pendingMu.Unlock()
	if !ok {
		return
	}
	localIP := net.ParseIP(*localAppIP)
	destIP := extractIP(s.DestApplicationIPAddress)
	if localIP == nil || destIP == nil {
		rt.Log.Printf("ato: cannot start U-plane sid=%s", s.SessionId)
		return
	}
	plane, err := StartUPlane(string(s.SessionId), localIP, *uplanePort, destIP, *uplaneDestPort, func(sid string, pdu subset037.PDU) {
		bearers.OnRxPDU(sid, pdu)
		rt.Log.Printf("ato: rx sid=%s type=%s seq=%d payload=%dB", sid, pdu.Header.Type, pdu.Header.SeqNo, len(pdu.Payload))
	})
	if err != nil {
		rt.Log.Printf("ato: U-plane bind sid=%s: %v", s.SessionId, err)
		return
	}
	planes.Add(string(s.SessionId), plane)
	rt.Log.Printf("ato: U-plane up sid=%s ats=%s peer=%s:%d", s.SessionId, ts, destIP, *uplaneDestPort)
}

func connectHandler(rt *frmcsapp.Runtime, localIP obapp.IpAddress) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			ATOTS string `json:"ats,omitempty"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		ts := body.ATOTS
		if ts == "" {
			ts = *defaultATOTS
		}
		if ts == "" {
			http.Error(w, "ats recipient required", http.StatusBadRequest)
			return
		}
		out, err := rt.Client.OpenSession(r.Context(), rt.Session.DynamicId, obapp.OBSessionOpenData{
			LocalAppIPAddress:     localIP,
			CommunicationCategory: obapp.CommunicationCategory(*atoCategory),
			Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(ts)},
		})
		if err != nil {
			http.Error(w, fmt.Sprintf("open ato: %v", err), http.StatusBadGateway)
			return
		}
		rt.TrackOutgoing(out.SessionId, obapp.RemoteId(ts), obapp.CommunicationCategory(*atoCategory))
		bearers.Track(string(out.SessionId), ts)
		pendingMu.Lock()
		pending[out.SessionId] = ts
		pendingMu.Unlock()
		rt.Log.Printf("ato: connect sid=%s ats=%s (awaiting Success for U-plane)", out.SessionId, ts)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": out.SessionId, "ats": ts})
	})
}

func disconnectHandler(rt *frmcsapp.Runtime) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.SessionID == "" {
			http.Error(w, "sessionId required", http.StatusBadRequest)
			return
		}
		planes.Remove(body.SessionID)
		if _, err := rt.Client.CloseSession(r.Context(), rt.Session.DynamicId, obapp.SessionId(body.SessionID)); err != nil {
			http.Error(w, fmt.Sprintf("close: %v", err), http.StatusBadGateway)
			return
		}
		bearers.Remove(body.SessionID)
		w.WriteHeader(http.StatusNoContent)
	})
}

func sendHandler(rt *frmcsapp.Runtime) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			SessionID  string `json:"sessionId"`
			PayloadB64 string `json:"payload_b64"`
			HP         bool   `json:"hp,omitempty"`
			// Batch form: N data units down the SAME session in one
			// request. The scale ladder measured why this exists: the
			// estate's driver made one HTTP round trip per emitted
			// data unit, and at 10K+ tiers that machinery — not the
			// sends — was ~54% of the driver's CPU. Each item is still
			// one real Subset-037-3 PDU on the U-plane.
			Batch []struct {
				PayloadB64 string `json:"payload_b64"`
				HP         bool   `json:"hp,omitempty"`
			} `json:"batch,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		plane := planes.Get(body.SessionID)
		if plane == nil {
			http.Error(w, "session has no U-plane", http.StatusNotFound)
			return
		}
		if len(body.Batch) > 0 {
			sent, failed := 0, 0
			for _, it := range body.Batch {
				payload, err := base64Decode(it.PayloadB64)
				if err != nil {
					failed++
					continue
				}
				if err := plane.Send(payload, it.HP); err != nil {
					failed++
					continue
				}
				bearers.OnTx(body.SessionID)
				sent++
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"sent":%d,"failed":%d}`, sent, failed)
			return
		}
		payload, err := base64Decode(body.PayloadB64)
		if err != nil {
			http.Error(w, fmt.Sprintf("payload: %v", err), http.StatusBadRequest)
			return
		}
		if err := plane.Send(payload, body.HP); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		bearers.OnTx(body.SessionID)
		w.WriteHeader(http.StatusNoContent)
	})
}

func extractIP(ip obapp.IpAddress) net.IP {
	if ip.V4 != nil {
		return net.ParseIP(string(*ip.V4))
	}
	if ip.V6 != nil {
		return net.ParseIP(string(*ip.V6))
	}
	return nil
}
