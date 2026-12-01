// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// voice — Generic on-board voice application.
//
// Specs: UIC FRMCS FRS §10.2–§10.5 covering the generic voice call
// family (driver ↔ controller, multi-train, point-to-point). FIS §4.4
// describes the flows; 3GPP TS 24.379 defines the MCPTT signalling.
// TOBA FRS §10.2–§10.5 scopes the on-board side.
//
// Originates voice calls via OB_APP + SIP INVITE (normal priority,
// Resource-Priority "mcpr.100" per TS 24.379 §6.2.8) and accepts
// incoming sessions from the trackside dispatcher. The MC client itself
// — e2e keying, group keying, the physical media session, the optional
// services, location management — is the shared mmt-mcx/mcxsip/mcpttcli
// mount, the same code the public-safety field PTT runs; this binary
// owns the OB_APP bearer, the /call surface and the location feed.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"sync"

	"github.com/makemytechnology/mmt-mcx/mclocation"
	"github.com/makemytechnology/mmt-mcx/mcxsip/mcpttcli"
	"github.com/makemytechnology/mmt-mcx/mcxsip/sipua"
	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

var (
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/call address. Empty = disabled.")

	acceptCats = flag.String("voice-accept-category",
		"mcptt-voice-p2p,mcptt-voice-controller,mcptt-voice-multi,mcptt-voice-broadcast",
		"Comma-separated CommunicationCategory values accepted (FRS §10.2–§10.5; TS 24.379)")

	defaultCategory = flag.String("voice-default-category", "mcptt-voice-p2p",
		"Default CommunicationCategory for originated calls")

	imsSipPort = flag.Int("voice-ims-sip-port", 5060, "Remote IMS SIP port")

	// cfg carries every -voice-* flag of the shared MC client mount
	// (e2e keying, GMC, media, location, the optional services).
	cfg = mcpttcli.Flags("voice", mcpttcli.Defaults{
		LocalIP:     "127.0.0.1",
		SIPLocalURI: "sip:voice-onboard-01@frmcs.example.com",
		RTPPort:     40002,
		SIPURIHelp:  "This UE's local SIP URI",
	})
)

type voiceState struct {
	mu            sync.Mutex
	orig, term    int
	invited       int
	lastRecipient obapp.RemoteId
	pending       map[obapp.SessionId]pendingCall
}

type pendingCall struct {
	Recipient obapp.RemoteId
	Priority  sipua.Priority
	// Kind is the optional MCPTT service requested ("" = the selected
	// profile FRMCS voice session): private, ambient-listening, broadcast.
	Kind       string
	AnswerMode string // private call commencement mode (RFC 5373)
}

func newState() *voiceState { return &voiceState{pending: make(map[obapp.SessionId]pendingCall)} }

func (s *voiceState) Stats() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{
		"voice": map[string]any{
			"originated":     s.orig,
			"terminated":     s.term,
			"invites_sent":   s.invited,
			"pending":        len(s.pending),
			"last_recipient": s.lastRecipient,
		},
	}
}

func main() {
	state := newState()
	frmcsapp.App{
		Name:            "voice",
		Description:     "On-board generic voice (UIC FRMCS FRS §10.2–§10.5; 3GPP TS 24.379)",
		AppCategory:     obapp.AppVAS,
		DefaultStaticID: "voice-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				obapp.V4From(obapp.Ipv4Address(cfg.LocalIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			ua, err := sipua.NewUAC(sipua.Config{
				LocalURI:   cfg.SIPLocalURI,
				LocalHost:  cfg.LocalIP,
				LocalPort:  cfg.SIPLocalPort,
				IMSSipPort: *imsSipPort,
			})
			if err != nil {
				return fmt.Errorf("sip ua: %w", err)
			}
			uaRef = ua
			go func() { <-ctx.Done(); ua.Close() }()

			// End-to-end media security (TS 33.180 §7.2.2): provision
			// from the KMS now, so a call is only ever placed with key
			// material in hand. nil only under the explicit "off" policy.
			e2e, err := mcpttcli.NewE2EKeying(ctx, rt.Log)
			if err != nil {
				return err
			}
			e2eRef = e2e
			// A BYE from the VAS (TS 24.379 6.3.3.1.5: maximum private call
			// duration 6.3.8.2, broadcast transmission complete 6.3.8.1,
			// operator release) ends the call's key material here too.
			ua.OnRemoteBye(func(callID string) {
				rt.Log.Printf("voice: call %s released by the server (BYE answered 200)", callID)
				if e2e != nil {
					e2e.Release(callID)
				}
			})
			// Group keying (TS 33.180 clause 7.3): subscribe to the GMS
			// for the GMKs of the groups this client is a member of.
			if err := mcpttcli.StartGMC(ctx, rt.Log); err != nil {
				return err
			}

			// Physical media pump: microphone/tone -> AMR-WB -> RTP to
			// the negotiated VAS, and RTP -> AMR-WB -> speaker/WAV. A
			// no-op when both -audio-capture and -audio-playback are
			// off, so signalling-only deployments are byte-identical.
			ms := mcpttcli.NewMediaSession(ua, rt.Log, e2e)
			go ms.Run(ctx)
			if err := mcpttcli.StartLocation(ctx, rt.Log); err != nil {
				return err
			}

			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "voice",
				Extra: func() map[string]any {
					out := state.Stats()
					for k, v := range ua.Snapshot() {
						out[k] = v
					}
					for k, v := range ms.Stats() {
						out[k] = v
					}
					if e2e != nil {
						for k, v := range e2e.Stats() {
							out[k] = v
						}
					}
					if mcpttcli.LocationClient() != nil {
						out["location"] = mcpttcli.LocationClient().Snapshot()
					} else {
						out["location"] = "off"
					}
					return out
				},
				Routes: map[string]http.Handler{
					"/call": callHandler(rt, state, obapp.V4From(obapp.Ipv4Address(cfg.LocalIP))),
					"/bye":  byeHandler(ua, e2e),
				},
			}.Start(ctx, rt)
		},
		OnIncomingSession: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.IncomingSessionNotifData) (obapp.IncomingSessionNotificationResponseData, error) {
			if rt.Router.Decide(ev.CommunicationCategory) != frmcsapp.PolicyAccept {
				rt.Log.Printf("voice: reject sid=%s cat=%s", ev.SessionId, ev.CommunicationCategory)
				return obapp.Reject(), nil
			}
			state.mu.Lock()
			state.term++
			state.mu.Unlock()
			rt.Log.Printf("voice: accept sid=%s remote=%s cat=%s", ev.SessionId, ev.RemoteId, ev.CommunicationCategory)
			return obapp.Accept(rt.Router.LocalAppIP), nil
		},
		OnOpenSessionFinalAnswer: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
			state.onAnswer(rt, ev)
		},
		OnLocReport: onLocReport,
	}.Main()
}

// ua is a package-level pointer set in OnReady so OnOpenSessionFinalAnswer
// can fire INVITEs. Protected by onAnswer via the state.mu lock when it
// flips pending entries.
var uaRef *sipua.UAC

// e2eRef is the end-to-end keying state (nil under the explicit
// "off" policy), set in OnReady beside uaRef.
var e2eRef *mcpttcli.E2EKeying

// captureUA is set from OnReady in-line via a closure over state.
func callHandler(rt *frmcsapp.Runtime, s *voiceState, localIP obapp.IpAddress) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Recipient  string `json:"recipient"`
			Category   string `json:"category,omitempty"`
			Kind       string `json:"kind,omitempty"`        // "" | private | ambient-listening | broadcast (TS 24.379 11.1.2, 11.1.6, 6.2.8.2)
			AnswerMode string `json:"answer_mode,omitempty"` // private call: Auto | Manual (11.1.1.2.1.1 item 14)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Recipient == "" {
			http.Error(w, "recipient required", http.StatusBadRequest)
			return
		}
		if err := mcpttcli.ValidateCallKind(body.Kind, body.AnswerMode); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		cat := body.Category
		if cat == "" {
			cat = *defaultCategory
		}
		out, err := rt.Client.OpenSession(r.Context(), rt.Session.DynamicId, obapp.OBSessionOpenData{
			LocalAppIPAddress:     localIP,
			CommunicationCategory: obapp.CommunicationCategory(cat),
			Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(body.Recipient)},
		})
		if err != nil {
			http.Error(w, fmt.Sprintf("open session: %v", err), http.StatusBadGateway)
			return
		}
		rt.TrackOutgoing(out.SessionId, obapp.RemoteId(body.Recipient), obapp.CommunicationCategory(cat))
		s.mu.Lock()
		s.orig++
		s.lastRecipient = obapp.RemoteId(body.Recipient)
		s.pending[out.SessionId] = pendingCall{
			Recipient:  obapp.RemoteId(body.Recipient),
			Priority:   sipua.PriorityNormal,
			Kind:       body.Kind,
			AnswerMode: body.AnswerMode,
		}
		s.mu.Unlock()
		rt.Log.Printf("voice: originated sid=%s to=%s cat=%s (awaiting U-plane)", out.SessionId, body.Recipient, cat)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": out.SessionId})
	})
}

func byeHandler(ua *sipua.UAC, e2e *mcpttcli.E2EKeying) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			CallID string `json:"call_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.CallID == "" {
			http.Error(w, "call_id required", http.StatusBadRequest)
			return
		}
		if err := ua.Bye(body.CallID); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if e2e != nil {
			e2e.Release(body.CallID)
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s *voiceState) onAnswer(rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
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
	// With end-to-end security the INVITE's SDP offer carries a
	// MIKEY-SAKKE I_MESSAGE encapsulating a fresh PCK to the callee
	// (TS 24.379 §6.2.1 item 4; TS 33.180 §7.2.2 step 1). The call is
	// not placed when the I_MESSAGE cannot be built.
	// A call to a group this client holds a GMK for carries no
	// I_MESSAGE: its media is keyed by the GMK (TS 33.180 7.3.1).
	var keyMgmt []byte
	var material mikey.KeyMaterial
	group := ""
	if e2eRef != nil {
		if mcpttcli.IsKeyedGroup(string(p.Recipient)) {
			group = string(p.Recipient)
		} else {
			var err error
			keyMgmt, material, err = e2eRef.Offer(context.Background(), string(p.Recipient))
			if err != nil {
				rt.Log.Printf("voice: call to %s not placed: %v", p.Recipient, err)
				return
			}
		}
	}
	params := sipua.InviteParams{
		RemoteURI: string(p.Recipient),
		DestIP:    dest,
		Priority:  p.Priority,
		Subject:   "Voice call",
		MediaPort: cfg.RTPPort,
		KeyMgmt:   keyMgmt,
	}
	if p.Kind != "" {
		// The optional-service INVITE of TS 24.379 (private 11.1.1.2.1.1,
		// ambient listening 11.1.6.2.1.1, broadcast 6.2.8.2).
		if err := mcpttcli.ComposeServiceInvite(uaRef, &params, string(p.Recipient), p.Kind, p.AnswerMode, net.ParseIP(cfg.LocalIP), cfg.RTPPort, keyMgmt); err != nil {
			rt.Log.Printf("voice: %s call to %s not placed: %v", p.Kind, p.Recipient, err)
			return
		}
	}
	callID, err := uaRef.Invite(params)
	if err != nil {
		rt.Log.Printf("voice: INVITE failed: %v", err)
		return
	}
	if e2eRef != nil {
		var err error
		if group != "" {
			err = e2eRef.BindGroup(callID, group)
		} else {
			err = e2eRef.Bind(callID, material)
		}
		if err != nil {
			rt.Log.Printf("voice: SRTP context for call %s: %v", callID, err)
			_ = uaRef.Bye(callID)
			return
		}
	}
	s.mu.Lock()
	s.invited++
	s.mu.Unlock()
	rt.Log.Printf("voice: INVITE sent sid=%s callID=%s dest=%s", sid, callID, dest)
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

// onLocReport feeds an OB_APP location notification (FFFIS §9.11.3,
// GNSS fix per TS 23.032 §6.1/§8.7/§8.8) to the shared location client.
func onLocReport(_ context.Context, rt *frmcsapp.Runtime, ev *obapp.LocReportNotifData) {
	rt.Log.Printf("location: sub=%s type=%s lat=%.5f lon=%.5f speed=%d cell=%s", ev.SubscriptionId, ev.LocReportType, ev.Gnss.Latitude, ev.Gnss.Longitude, ev.Gnss.Speed, ev.ServingCellId)
	lc := mcpttcli.LocationClient()
	if lc == nil {
		return
	}
	lc.Update(mclocation.Fix{Lat: float64(ev.Gnss.Latitude), Lon: float64(ev.Gnss.Longitude), ECGI: string(ev.ServingCellId),
		SpeedKmh: float64(ev.Gnss.Speed), BearingDeg: float64(ev.Gnss.Direction)})
}
