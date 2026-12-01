// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// atp — Automatic Train Protection (on-board). ETCS EVC side.
//
// Specs: UIC FRMCS FIS Fig 2 (on-board ATP box); ETCS EVC talks
// Subset-037-3 v4.1.4 packet-switched FIS to the trackside RBC
// across the on-board FRMCS (OB_APP) bearer. TOBA FRS §11.1 covers
// on-board ATP integration.
//
// This service is an *initiator* — the EVC opens the ATP session
// towards the RBC at train start, maintains it throughout the
// journey, and tears it down on request. On
// openSessionFinalAnswerNotif Success the service binds a UDP
// U-plane socket on localAppIPAddress and connects to the RBC's
// destApplicationIPAddress (§9.11.1.9.2); inbound Movement Authority
// / Track Description PDUs are decoded by the UPlane recv loop and
// dispatched to the bearer registry.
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
	localAppIP = flag.String("atp-local-ip", "127.0.0.1", "Local EVC application IPv4 address")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/connect address. Empty = disabled.")

	atpCategory = flag.String("atp-category", "etcs-atp",
		"CommunicationCategory for ATP sessions (FRS §11.1)")

	defaultRBC = flag.String("atp-default-rbc", "",
		"Default RBC functional-alias URI (empty = must be provided per request)")

	uplanePort     = flag.Int("atp-uplane-port", 27821, "Local UDP port for Subset-037-3 U-plane (0 = OS-picked)")
	uplaneDestPort = flag.Int("atp-uplane-dest-port", 27821, "Remote RBC U-plane UDP port")
)

var (
	bearers = newBearerRegistry()
	planes  = newPlaneRegistry()

	// Pending sessions waiting for openSessionFinalAnswerNotif so the
	// U-plane can be established to the resolved destApplicationIPAddress.
	pendingMu sync.Mutex
	pending   = make(map[obapp.SessionId]string) // sid → RBC URI
)

func main() {
	frmcsapp.App{
		Name:            "atp",
		Description:     "On-board ATP / ETCS EVC (UIC FRMCS FIS Fig 2; TOBA FRS §11.1; Subset-037-3)",
		AppCategory:     obapp.AppETCS,
		DefaultStaticID: "atp-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				obapp.V4From(obapp.Ipv4Address(*localAppIP)),
				obapp.CommunicationCategory(*atpCategory),
			)
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "atp",
				Extra: func() map[string]any {
					return map[string]any{
						"bearer":  bearers.Snapshot(),
						"uplanes": planes.Snapshot(),
						"etcs":    bearers.ETCS().Snapshot(),
					}
				},
				Routes: map[string]http.Handler{
					"/connect":     connectHandler(rt, obapp.V4From(obapp.Ipv4Address(*localAppIP))),
					"/disconnect":  disconnectHandler(rt),
					"/send":        sendHandler(rt),
					"/etcs/balise": etcsBaliseHandler(bearers.ETCS()),
					"/etcs/loop":   etcsLoopHandler(bearers.ETCS()),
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
			rt.Log.Printf("atp: session closed sid=%s by=%s", ev.SessionId, ev.SessionOriginator)
		},
	}.Main()
}

func onSessionReady(rt *frmcsapp.Runtime, s *obapp.OpenSessionFinalAnswerNotifSuccessData) {
	pendingMu.Lock()
	rbc, ok := pending[s.SessionId]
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
		rt.Log.Printf("atp: cannot start U-plane sid=%s (localIP=%v destIP=%v)", s.SessionId, localIP, destIP)
		return
	}
	plane, err := StartUPlane(string(s.SessionId), localIP, *uplanePort, destIP, *uplaneDestPort, func(sid string, pdu subset037.PDU) {
		bearers.OnRxPDU(sid, pdu)
		rt.Log.Printf("atp: rx sid=%s type=%s seq=%d payload=%dB", sid, pdu.Header.Type, pdu.Header.SeqNo, len(pdu.Payload))
	})
	if err != nil {
		rt.Log.Printf("atp: U-plane bind sid=%s: %v", s.SessionId, err)
		return
	}
	planes.Add(string(s.SessionId), plane)
	rt.Log.Printf("atp: U-plane up sid=%s rbc=%s peer=%s:%d", s.SessionId, rbc, destIP, *uplaneDestPort)
}

func connectHandler(rt *frmcsapp.Runtime, localIP obapp.IpAddress) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			RBC string `json:"rbc,omitempty"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rbc := body.RBC
		if rbc == "" {
			rbc = *defaultRBC
		}
		if rbc == "" {
			http.Error(w, "rbc recipient required", http.StatusBadRequest)
			return
		}
		out, err := rt.Client.OpenSession(r.Context(), rt.Session.DynamicId, obapp.OBSessionOpenData{
			LocalAppIPAddress:     localIP,
			CommunicationCategory: obapp.CommunicationCategory(*atpCategory),
			Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(rbc)},
		})
		if err != nil {
			http.Error(w, fmt.Sprintf("open atp: %v", err), http.StatusBadGateway)
			return
		}
		rt.TrackOutgoing(out.SessionId, obapp.RemoteId(rbc), obapp.CommunicationCategory(*atpCategory))
		bearers.Track(string(out.SessionId), rbc)
		pendingMu.Lock()
		pending[out.SessionId] = rbc
		pendingMu.Unlock()
		rt.Log.Printf("atp: connect sid=%s rbc=%s (awaiting Success for U-plane)", out.SessionId, rbc)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": out.SessionId, "rbc": rbc})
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

// sendHandler accepts POST /send with {sessionId, payload_b64, hp?}
// and emits a Subset-037-3 DATA (or HP_DATA) PDU on the U-plane.
// Useful for test harnesses that simulate the EVC application layer.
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
