// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// shunting — On-board Shunting voice application.
//
// Specs: UIC FRMCS FRS §10.8 Shunting communication — MCPTT-based
// voice for shunting team coordination (driver + ground staff).
// FIS §4.4 shunting flows. TOBA FRS §10.8 scopes the on-board side.
//
// Shunting calls are typically group-based ("shunting group N") and
// carry imminent-peril priority (below REC, above routine voice).
// The service both originates (driver joins/creates a group) and
// receives (ground radio summons). On session Success the SIP UAC
// sends an INVITE with Resource-Priority "mcpr.300".
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"sync"

	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip/sipua"
)

var (
	localAppIP = flag.String("shunt-local-ip", "127.0.0.1", "Local application IPv4 address")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/join address. Empty = disabled.")

	shuntCategory = flag.String("shunt-category", "mcptt-shunting-group",
		"CommunicationCategory for shunting calls (FRS §10.8)")

	sipLocalURI = flag.String("shunt-sip-uri", "sip:shunting-onboard-01@frmcs.example.com",
		"This UE's local SIP URI")
	sipLocalPort = flag.Int("shunt-sip-port", 0, "Local UDP port for the SIP UAC (0 = ephemeral)")
	imsSipPort   = flag.Int("shunt-ims-sip-port", 5060, "Remote IMS SIP port")
	shuntRTPPort = flag.Int("shunt-rtp-port", 40004, "Local RTP port offered in the INVITE SDP (0 = bodyless delayed-offer)")
)

type pendingCall struct {
	Group    string
	Priority sipua.Priority
}

type shuntState struct {
	mu       sync.RWMutex
	joined   map[string]obapp.SessionId // group URI → session id
	pending  map[obapp.SessionId]pendingCall
	callIDs  map[obapp.SessionId]string
	received int
	invited  int
}

func newShuntState() *shuntState {
	return &shuntState{
		joined:  make(map[string]obapp.SessionId),
		pending: make(map[obapp.SessionId]pendingCall),
		callIDs: make(map[obapp.SessionId]string),
	}
}

func (s *shuntState) Stats() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	groups := make([]string, 0, len(s.joined))
	for g := range s.joined {
		groups = append(groups, g)
	}
	return map[string]any{
		"shunting": map[string]any{
			"joined_groups":  groups,
			"received_total": s.received,
			"invites_sent":   s.invited,
			"pending":        len(s.pending),
		},
	}
}

var uaRef *sipua.UAC

func main() {
	state := newShuntState()
	frmcsapp.App{
		Name:            "shunting",
		Description:     "On-board Shunting voice (UIC FRMCS FRS §10.8; TOBA FRS §10.8; 3GPP TS 24.379)",
		AppCategory:     obapp.AppVAS,
		DefaultStaticID: "shunting-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				obapp.V4From(obapp.Ipv4Address(*localAppIP)),
				obapp.CommunicationCategory(*shuntCategory),
			)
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
				Service: "shunting",
				Extra: func() map[string]any {
					out := state.Stats()
					for k, v := range ua.Snapshot() {
						out[k] = v
					}
					return out
				},
				Routes: map[string]http.Handler{
					"/join":  joinHandler(rt, state, obapp.V4From(obapp.Ipv4Address(*localAppIP))),
					"/leave": leaveHandler(rt, state),
				},
			}.Start(ctx, rt)
		},
		OnIncomingSession: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.IncomingSessionNotifData) (obapp.IncomingSessionNotificationResponseData, error) {
			if rt.Router.Decide(ev.CommunicationCategory) != frmcsapp.PolicyAccept {
				return obapp.Reject(), nil
			}
			state.mu.Lock()
			state.received++
			state.mu.Unlock()
			rt.Log.Printf("shunting: accept sid=%s remote=%s", ev.SessionId, ev.RemoteId)
			return obapp.Accept(rt.Router.LocalAppIP), nil
		},
		OnOpenSessionFinalAnswer: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
			state.onAnswer(rt, ev)
		},
	}.Main()
}

func joinHandler(rt *frmcsapp.Runtime, s *shuntState, localIP obapp.IpAddress) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Group string `json:"group"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Group == "" {
			http.Error(w, "group required", http.StatusBadRequest)
			return
		}
		out, err := rt.Client.OpenSession(r.Context(), rt.Session.DynamicId, obapp.OBSessionOpenData{
			LocalAppIPAddress:     localIP,
			CommunicationCategory: obapp.CommunicationCategory(*shuntCategory),
			Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(body.Group)},
		})
		if err != nil {
			http.Error(w, fmt.Sprintf("open: %v", err), http.StatusBadGateway)
			return
		}
		rt.TrackOutgoing(out.SessionId, obapp.RemoteId(body.Group), obapp.CommunicationCategory(*shuntCategory))
		s.mu.Lock()
		s.joined[body.Group] = out.SessionId
		s.pending[out.SessionId] = pendingCall{Group: body.Group, Priority: sipua.PriorityImminentPeril}
		s.mu.Unlock()
		rt.Log.Printf("shunting: joined group=%s sid=%s (awaiting U-plane for INVITE)", body.Group, out.SessionId)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": out.SessionId, "group": body.Group})
	})
}

func leaveHandler(rt *frmcsapp.Runtime, s *shuntState) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Group string `json:"group"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Group == "" {
			http.Error(w, "group required", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		sid, ok := s.joined[body.Group]
		if ok {
			delete(s.joined, body.Group)
		}
		callID := s.callIDs[sid]
		delete(s.callIDs, sid)
		s.mu.Unlock()
		if !ok {
			http.Error(w, "not joined", http.StatusNotFound)
			return
		}
		if callID != "" && uaRef != nil {
			if err := uaRef.Bye(callID); err != nil {
				rt.Log.Printf("shunting: bye %s: %v", callID, err)
			}
		}
		if _, err := rt.Client.CloseSession(r.Context(), rt.Session.DynamicId, sid); err != nil {
			rt.Log.Printf("shunting: close %s: %v", sid, err)
		}
		rt.Log.Printf("shunting: left group=%s sid=%s", body.Group, sid)
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *shuntState) onAnswer(rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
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
		RemoteURI: p.Group,
		DestIP:    dest,
		Priority:  p.Priority,
		Subject:   "Shunting group call",
		MediaPort: *shuntRTPPort,
	})
	if err != nil {
		rt.Log.Printf("shunting: INVITE failed: %v", err)
		return
	}
	s.mu.Lock()
	s.invited++
	s.callIDs[sid] = callID
	s.mu.Unlock()
	rt.Log.Printf("shunting: INVITE sent sid=%s callID=%s dest=%s", sid, callID, dest)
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
