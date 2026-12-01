// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// safety-device — On-board Driver Safety Device (DSD) voice application.
//
// Specs: UIC FRMCS FRS §5.1 + §11.34 — the DSD is the dead-man's
// device that fires a safety voice call to the controller when the
// driver becomes incapacitated. TOBA FRS §5.1 / §11.34 scopes the
// on-board side. MCPTT signalling per 3GPP TS 24.379.
//
// DSD calls are involuntary (vigilance-timer fires) and carry the
// same emergency priority as REC — Resource-Priority "mcpr.500"
// (TS 24.379 §6.2.8). Service flow:
//
//   POST /alarm → OpenSession(mcptt-dsd-alarm) → openSessionFinalAnswerNotif
//   → SIP INVITE with Resource-Priority mcpr.500 to the IMS core.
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

	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip/sipua"
)

var (
	localAppIP = flag.String("dsd-local-ip", "127.0.0.1", "Local application IPv4 address")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/alarm address. Empty = disabled.")

	dsdCategory = flag.String("dsd-category", "mcptt-dsd-alarm",
		"CommunicationCategory for DSD alarm (FRS §5.1, §11.34)")

	dsdRecipient = flag.String("dsd-recipient", "sip:dsd-controller@frmcs.example.com",
		"Recipient functional-alias URI for DSD alarms (SRS §11.6.5)")

	sipLocalURI = flag.String("dsd-sip-uri", "sip:dsd-onboard-01@frmcs.example.com",
		"This UE's local SIP URI")
	sipLocalPort = flag.Int("dsd-sip-port", 0, "Local UDP port for the SIP UAC (0 = ephemeral)")
	imsSipPort   = flag.Int("dsd-ims-sip-port", 5060, "Remote IMS SIP port")
	dsdRTPPort   = flag.Int("dsd-rtp-port", 40006, "Local RTP port offered in the INVITE SDP (0 = bodyless delayed-offer)")
)

type pendingCall struct {
	Recipient obapp.RemoteId
}

type dsdState struct {
	mu      sync.Mutex
	fired   int
	invited int
	last    time.Time
	pending map[obapp.SessionId]pendingCall
}

func newDSDState() *dsdState { return &dsdState{pending: make(map[obapp.SessionId]pendingCall)} }

func (s *dsdState) Stats() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{
		"safety_device": map[string]any{
			"alarms_fired": s.fired,
			"invites_sent": s.invited,
			"pending":      len(s.pending),
			"last_alarm":   s.last.UTC().Format(time.RFC3339Nano),
		},
	}
}

var uaRef *sipua.UAC

func main() {
	state := newDSDState()
	frmcsapp.App{
		Name:            "safety-device",
		Description:     "On-board Driver Safety Device (UIC FRMCS FRS §5.1 / §11.34; TOBA FRS §5.1 / §11.34)",
		AppCategory:     obapp.AppVAS,
		DefaultStaticID: "dsd-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(obapp.V4From(obapp.Ipv4Address(*localAppIP)))
			ua, err := sipua.NewUAC(sipua.Config{
				LocalURI:   *sipLocalURI,
				LocalHost:  *localAppIP,
				LocalPort:  *sipLocalPort,
				IMSSipPort: *imsSipPort,
			})
			if err != nil {
				return fmt.Errorf("sip ua: %w", err)
			}
			uaRef = ua
			go func() { <-ctx.Done(); ua.Close() }()
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "safety-device",
				Extra: func() map[string]any {
					out := state.Stats()
					for k, v := range ua.Snapshot() {
						out[k] = v
					}
					return out
				},
				Routes: map[string]http.Handler{
					"/alarm": alarmHandler(rt, state, obapp.V4From(obapp.Ipv4Address(*localAppIP))),
				},
			}.Start(ctx, rt)
		},
		OnOpenSessionFinalAnswer: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
			state.onAnswer(rt, ev)
		},
	}.Main()
}

func alarmHandler(rt *frmcsapp.Runtime, s *dsdState, localIP obapp.IpAddress) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		out, err := rt.Client.OpenSession(r.Context(), rt.Session.DynamicId, obapp.OBSessionOpenData{
			LocalAppIPAddress:     localIP,
			CommunicationCategory: obapp.CommunicationCategory(*dsdCategory),
			Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(*dsdRecipient)},
		})
		if err != nil {
			http.Error(w, fmt.Sprintf("open DSD: %v", err), http.StatusBadGateway)
			return
		}
		rt.TrackOutgoing(out.SessionId, obapp.RemoteId(*dsdRecipient), obapp.CommunicationCategory(*dsdCategory))
		s.mu.Lock()
		s.fired++
		s.last = time.Now()
		s.pending[out.SessionId] = pendingCall{Recipient: obapp.RemoteId(*dsdRecipient)}
		s.mu.Unlock()
		rt.Log.Printf("SAFETY: DSD alarm fired sid=%s to=%s (awaiting U-plane for INVITE)", out.SessionId, *dsdRecipient)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": out.SessionId})
	})
}

func (s *dsdState) onAnswer(rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
	var sid obapp.SessionId
	switch {
	case ev.Success != nil:
		sid = ev.Success.SessionId
	case ev.Failed != nil:
		sid = ev.Failed.SessionId
	case ev.Declined != nil:
		sid = ev.Declined.SessionId
	default:
		return
	}
	s.mu.Lock()
	p, ok := s.pending[sid]
	if ok {
		delete(s.pending, sid)
	}
	s.mu.Unlock()
	if !ok || ev.Success == nil {
		return
	}
	dest := extractIP(ev.Success.DestApplicationIPAddress)
	if dest == nil || uaRef == nil {
		return
	}
	callID, err := uaRef.Invite(sipua.InviteParams{
		RemoteURI: string(p.Recipient),
		DestIP:    dest,
		Priority:  sipua.PriorityEmergency,
		Subject:   "Driver Safety Device alarm",
		MediaPort: *dsdRTPPort,
	})
	if err != nil {
		rt.Log.Printf("dsd: INVITE failed: %v", err)
		return
	}
	s.mu.Lock()
	s.invited++
	s.mu.Unlock()
	rt.Log.Printf("SAFETY: DSD INVITE sent sid=%s callID=%s dest=%s", sid, callID, dest)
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
