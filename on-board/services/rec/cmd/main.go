// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// rec — Railway Emergency Communication (on-board).
//
// Specs: UIC FRMCS FRS §10.11 REC — the highest-priority voice call
// usable by any train user to reach trackside responders in an
// emergency. TOBA FRS §10.11 places REC on the on-board side of VAS.
// MCPTT signalling per 3GPP TS 24.379, floor priority per §6.3.5.
//
// The on-board REC service is an *originator* — when the driver
// presses the emergency button, it:
//
//   1. Opens an OB_APP session with communicationCategory
//      "mcptt-rec-emergency" (SRS §24 / FFFIS §9.12.1).
//   2. On openSessionFinalAnswerNotif Success, fires a SIP INVITE
//      to the destApplicationIPAddress carrying Resource-Priority
//      "mcpr.500" (TS 24.379 §6.2.8) so the IMS core applies the
//      emergency priority.
//
// Local HMI endpoint POST /trigger triggers the whole chain.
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
	localAppIP = flag.String("rec-local-ip", "127.0.0.1", "Local application IPv4 address (FFFIS §9.12.5)")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/trigger address (e.g. :8088). Empty = disabled.")

	recCategory = flag.String("rec-category", "mcptt-rec-emergency",
		"CommunicationCategory used when opening a REC session (SRS §24; TS 24.379 §6.2.8)")

	recRecipient = flag.String("rec-recipient", "sip:rec-responder@frmcs.example.com",
		"Default recipient functional-alias URI for REC sessions (SRS §11.6.5)")

	sipLocalURI  = flag.String("rec-sip-uri", "sip:rec-onboard-01@frmcs.example.com",
		"This UE's local SIP URI in From / Contact headers")
	sipLocalPort = flag.Int("rec-sip-port", 0,
		"Local UDP port for the SIP UAC (0 = OS-picked ephemeral)")
	imsSipPort = flag.Int("rec-ims-sip-port", 5060, "Remote IMS SIP port")
	recRTPPort = flag.Int("rec-rtp-port", 40000, "Local RTP port offered in the INVITE SDP (0 = bodyless delayed-offer)")
)

func main() {
	trigger := &RECTrigger{pending: make(map[obapp.SessionId]pendingCall)}
	frmcsapp.App{
		Name:            "rec",
		Description:     "On-board Railway Emergency Communication (UIC FRMCS FRS §10.11; TOBA FRS §10.11; 3GPP TS 24.379)",
		AppCategory:     obapp.AppVAS,
		DefaultStaticID: "rec-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				obapp.V4From(obapp.Ipv4Address(*localAppIP)),
				obapp.CommunicationCategory(*recCategory),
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
			trigger.init(rt, ua, obapp.CommunicationCategory(*recCategory),
				obapp.RemoteId(*recRecipient),
				obapp.V4From(obapp.Ipv4Address(*localAppIP)))
			go func() { <-ctx.Done(); ua.Close() }()
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "rec",
				Extra: func() map[string]any {
					out := trigger.Stats()
					for k, v := range ua.Snapshot() {
						out[k] = v
					}
					return out
				},
				Routes: map[string]http.Handler{
					"/trigger": trigger.Handler(),
				},
			}.Start(ctx, rt)
		},
		OnOpenSessionFinalAnswer: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
			if ev.Success != nil {
				trigger.onSessionReady(ev.Success)
			} else if ev.Failed != nil {
				trigger.onSessionGone(ev.Failed.SessionId)
			} else if ev.Declined != nil {
				trigger.onSessionGone(ev.Declined.SessionId)
			}
		},
	}.Main()
}

// pendingCall describes a REC session waiting for its U-plane to come
// up before we fire the INVITE.
type pendingCall struct {
	Recipient obapp.RemoteId
	Priority  sipua.Priority
	Subject   string
}

// RECTrigger is the origination side of the REC: it coordinates the
// OB_APP session open and the subsequent SIP INVITE once the U-plane
// IPs are known.
type RECTrigger struct {
	rt        *frmcsapp.Runtime
	ua        *sipua.UAC
	category  obapp.CommunicationCategory
	recipient obapp.RemoteId
	localIP   obapp.IpAddress

	mu      sync.Mutex
	pending map[obapp.SessionId]pendingCall
	count   int
	invited int
}

func (t *RECTrigger) init(rt *frmcsapp.Runtime, ua *sipua.UAC, cat obapp.CommunicationCategory, recipient obapp.RemoteId, localIP obapp.IpAddress) {
	t.rt = rt
	t.ua = ua
	t.category = cat
	t.recipient = recipient
	t.localIP = localIP
}

func (t *RECTrigger) Stats() map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	return map[string]any{
		"rec": map[string]any{
			"total_triggered":   t.count,
			"invites_sent":      t.invited,
			"pending_sessions":  len(t.pending),
			"category":          t.category,
			"default_recipient": t.recipient,
		},
	}
}

// Handler accepts POST /trigger {recipient?: uri} to fire an REC.
func (t *RECTrigger) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Recipient string `json:"recipient,omitempty"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		recipient := t.recipient
		if body.Recipient != "" {
			recipient = obapp.RemoteId(body.Recipient)
		}
		sid, err := t.open(r.Context(), recipient)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		t.mu.Lock()
		t.count++
		t.pending[sid] = pendingCall{
			Recipient: recipient,
			Priority:  sipua.PriorityEmergency,
			Subject:   "Railway Emergency Communication",
		}
		total := t.count
		t.mu.Unlock()
		t.rt.Log.Printf("rec fired: recipient=%s sid=%s total=%d (awaiting U-plane for INVITE)", recipient, sid, total)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": sid, "recipient": recipient})
	})
}

func (t *RECTrigger) open(ctx context.Context, recipient obapp.RemoteId) (obapp.SessionId, error) {
	out, err := t.rt.Client.OpenSession(ctx, t.rt.Session.DynamicId, obapp.OBSessionOpenData{
		LocalAppIPAddress:     t.localIP,
		CommunicationCategory: t.category,
		Recipient:             obapp.Recipient{RemoteId: recipient},
	})
	if err != nil {
		return "", fmt.Errorf("open REC: %w", err)
	}
	t.rt.TrackOutgoing(out.SessionId, recipient, t.category)
	return out.SessionId, nil
}

// onSessionReady fires when the OB_APP session reaches Success. We
// pull the pending call info and fire the SIP INVITE to the
// destApplicationIPAddress returned by the core.
func (t *RECTrigger) onSessionReady(s *obapp.OpenSessionFinalAnswerNotifSuccessData) {
	t.mu.Lock()
	p, ok := t.pending[s.SessionId]
	if ok {
		delete(t.pending, s.SessionId)
	}
	t.mu.Unlock()
	if !ok {
		return
	}
	dest := extractIP(s.DestApplicationIPAddress)
	if dest == nil {
		t.rt.Log.Printf("rec: no destApplicationIPAddress for sid=%s — cannot INVITE", s.SessionId)
		return
	}
	callID, err := t.ua.Invite(sipua.InviteParams{
		RemoteURI: string(p.Recipient),
		DestIP:    dest,
		Priority:  p.Priority,
		Subject:   p.Subject,
		// SDP offer so the trackside VAS binds port-exact MC QoS
		// (5QI 65) to this REC call's RTP stream. MediaIP defaults to
		// the local app IP inside the UAC.
		MediaPort: *recRTPPort,
	})
	if err != nil {
		t.rt.Log.Printf("rec: INVITE failed: %v", err)
		return
	}
	t.mu.Lock()
	t.invited++
	t.mu.Unlock()
	t.rt.Log.Printf("rec: INVITE sent sid=%s callID=%s dest=%s prio=%d", s.SessionId, callID, dest, p.Priority)
}

func (t *RECTrigger) onSessionGone(sid obapp.SessionId) {
	t.mu.Lock()
	delete(t.pending, sid)
	t.mu.Unlock()
}

// extractIP turns an obapp.IpAddress (CHOICE) into a net.IP, or nil
// if neither variant is set.
func extractIP(ip obapp.IpAddress) net.IP {
	if ip.V4 != nil {
		return net.ParseIP(string(*ip.V4))
	}
	if ip.V6 != nil {
		return net.ParseIP(string(*ip.V6))
	}
	return nil
}
