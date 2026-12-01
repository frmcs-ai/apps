// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// server.go — the MCPTT server mount: Start wires the terminating side
// of 3GPP TS 24.379 (call control, the optional services, clause 8 /
// 9 / 9A / 12 / 16 procedures, location management), TS 24.380 floor
// control, TS 33.180 end-to-end media security and group keying, MC
// QoS invocation and the LMR interworking hook from one Config; the
// plane's cmd owns the flags, the sub-app policy, the application
// catalogue and the process bootstrap. One mount per process.
package mcpttsrv

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcserver"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

// Runtime is what the procedures need from the process: a logger.
type Runtime struct {
	Log *log.Logger
}

// Server is the handle Start returns: the operator routes and the
// /status view of the mount.
type Server struct {
	routes map[string]http.Handler
}

var (
	voiceMedia   *mediaServer
	voiceFloor   *floorRTCPServer
	mcpttProfile *profileController
	cfg          *Config
)

// Start mounts the server from c. It refuses a nil policy or QoS hook
// set; every "not deployed" branch is logged and reported on /status.
func Start(ctx context.Context, c *Config, logger *log.Logger) (*Server, error) {
	if c == nil || logger == nil {
		return nil, fmt.Errorf("mcpttsrv: a Config and a logger are required")
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	cfg = c
	rt := &Runtime{Log: logger}
	s := &Server{}
	// MC QoS invocation toward the 5G core AF (TS 29.514
	// §4.2.2.19) — admitted calls get a mission-critical
	// dedicated QoS flow (5QI 65, pre-emption-capable ARP).
	if cfg.QoS.AFURL != "" {
		notify := cfg.QoS.NotifyURI
		if notify == "" {
			notify = "http://" + cfg.LocalIP + "/mcptt-af-notify"
		}
		qos = newAFQoS(cfg.QoS.AFURL, notify)
		rt.Log.Printf("MC QoS invocation enabled toward AF %s (dnn=%s)", cfg.QoS.AFURL, cfg.QoS.DNN)
	} else {
		rt.Log.Println("MC QoS invocation disabled (-" + cfg.Prefix + "-af-url empty)")
	}
	// MC group state: functional-alias resolution (§9A) and
	// affiliation (§9), seeded from flags. The GMS/CMS
	// management surface (TS 23.280 §5) is mounted on the
	// status server so the registry is manageable at runtime.
	// End-to-end media security (TS 33.180 §7.2.2): provision
	// this server from its KMS before any INVITE can arrive. nil
	// only under the explicit "off" policy.
	var err error
	e2eRef, err = newE2ETerminator(ctx, rt.Log)
	if err != nil {
		return nil, err
	}
	// Group keying (TS 33.180 clause 7.3): subscribe to the GMS
	// for the GMKs of the groups this server terminates as a member.
	if err := startGMC(ctx, rt.Log); err != nil {
		return nil, err
	}
	groups = newMCGroups()
	mcMgmt := mcserver.New(groups, nil).Handler()
	mcpttProfile = newProfileController(groups, cfg.ServiceURI, cfg.ResourceSharing)
	// Optional MCPTT services (TS 24.379 private call, ambient
	// listening, broadcast group call): deployed only with user profiles.
	sipRef = &sipResponder{rt: rt}
	if mcpttSvc, err = newMCPTTServices(rt.Log); err != nil {
		return nil, err
	}
	// LMR interworking (TS 23.283 10.3.3.2 step 3): explicit deployment.
	if iwfHookRef, err = newIWFHook(); err != nil {
		return nil, err
	}
	if iwfHookRef == nil {
		rt.Log.Printf("LMR interworking NOT deployed (IWF PSI empty)")
	} else {
		rt.Log.Printf("LMR interworking deployed: IWF %s at %s for %d interworking group(s)", iwfHookRef.psi, iwfHookRef.addr, len(iwfHookRef.groups))
	}
	if mcpttSvc != nil {
		// A server release (6.3.3.1.5) tears the call down like a
		// client BYE: key context, floor, bindings, MC QoS.
		mcpttSvc.OnReleased(func(callID string) {
			if e2eRef != nil {
				e2eRef.release(callID)
			}
			floor.BeginRelease(callID)
			if voiceFloor != nil {
				voiceFloor.RemoveCall(callID)
			}
			floor.RemoveCall(callID)
			if qos != nil {
				go qos.release(rt.Log.Printf, callID)
			}
		})
		floor.OnBroadcastComplete(func(callID string) {
			mcpttSvc.ReleaseByServer(sipRef, callID, "broadcast transmission complete (TS 24.379 4.12, 6.3.8.1)")
		})
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-t.C:
					mcpttSvc.Tick(sipRef, now)
				}
			}
		}()
	}
	if cfg.SIPPort > 0 {
		if cfg.RTPPort > 0 {
			var err error
			voiceMedia, err = startMediaServer(ctx, rt.Log, cfg.SIPHost, cfg.RTPPort, cfg.AMRWBJSONL, cfg.AMRWBForward)
			if err != nil {
				return nil, err
			}
			rt.Log.Printf("AMR-WB RTP listener bound to %s (RFC 4867 octet-align=1)", voiceMedia.conn.LocalAddr())
			if cfg.AMRWBForward != "" {
				rt.Log.Printf("validated AMR-WB RTP forwarded to physical playback endpoint %s", cfg.AMRWBForward)
			}
		}
		if cfg.FloorPort > 0 {
			var err error
			voiceFloor, err = startFloorRTCPServer(ctx, rt.Log, cfg.SIPHost, cfg.FloorPort, floor)
			if err != nil {
				return nil, err
			}
			rt.Log.Printf("MCPTT floor-control RTCP APP listener bound to %s (TS 24.380)", voiceFloor.conn.LocalAddr())
		}
		startSIPListener(ctx, rt, cfg.SIPHost, cfg.SIPPort)
	} else {
		rt.Log.Println("SIP listener disabled (-" + cfg.Prefix + "-sip-port 0)")
	}
	if err := startLocation(ctx, rt); err != nil {
		return nil, err
	}
	s.routes = map[string]http.Handler{
		"/gms/":   mcMgmt,
		"/cms/":   mcMgmt,
		"/mcptt/": mcpttProfile.Handler(),
	}
	if mcpttSvc != nil {
		svcHandler := mcpttSvc.Handler(sipRef)
		for _, p := range []string{"/mcptt/answer", "/mcptt/decline", "/mcptt/release"} {
			s.routes[p] = svcHandler
		}
	}
	if locRef != nil {
		s.routes["/location/"] = locRef.handler()
	}
	return s, nil
}

// Routes are the operator endpoints of the mount, keyed by path.
func (s *Server) Routes() map[string]http.Handler { return s.routes }

// Snapshot is the /status view of the mount.
func (s *Server) Snapshot() map[string]any {
	out := floor.Snapshot()
	if locRef != nil {
		out["location"] = locRef.snapshot()
	}
	if voiceMedia != nil {
		out["amrwb"] = voiceMedia.Snapshot()
	}
	if voiceFloor != nil {
		out["floor_control"] = voiceFloor.Snapshot()
	}
	if mcpttProfile != nil {
		out["mcptt"] = mcpttProfile.Snapshot()
	}
	out["mcptt_services"] = mcpttSvc.Snapshot()
	out["iwf"] = iwfHookRef.Snapshot()
	if e2eRef != nil {
		out["e2e"] = e2eRef.Snapshot()
	}
	return out
}

// startSIPListener spawns a UDP SIP listener that handles INVITE,
// ACK, BYE, and CANCEL per the TS 24.379 MCPTT flows.
func startSIPListener(ctx context.Context, rt *Runtime, host string, port int) {
	tr := sipstack.NewSipTransport(host, port, func(msg any, addr *net.UDPAddr) {
		handleSIP(rt, msg, addr)
	})
	if err := tr.Start(); err != nil {
		rt.Log.Printf("SIP transport start: %v", err)
		return
	}
	listenSIP = tr
	rt.Log.Printf("SIP listener bound to %s:%d (UDP)", host, port)
	go func() {
		<-ctx.Done()
		tr.Stop()
	}()
}

func handleSIP(rt *Runtime, msg any, addr *net.UDPAddr) {
	req, ok := msg.(*sipstack.SipRequest)
	if !ok {
		if resp, isResp := msg.(*sipstack.SipResponse); isResp && iwfHookRef.onResponse(sipRef, resp, addr, rt.Log.Printf) {
			return
		}
		rt.Log.Printf("SIP response from %s (ignored)", addr)
		return
	}
	if mcpttProfile != nil && mcpttProfile.Handle(rt, req, addr) {
		return
	}
	switch req.Method {
	case "INVITE":
		handleInvite(rt, req, addr)
	case "ACK":
		// ACK completes the 3-way INVITE handshake — no action.
	case "BYE":
		handleBye(rt, req, addr)
	case "CANCEL":
		respond(rt, req, addr, 200, "OK")
	case "OPTIONS":
		respond(rt, req, addr, 200, "OK")
	default:
		rt.Log.Printf("SIP %s from %s — not implemented", req.Method, addr)
		respond(rt, req, addr, 501, "Not Implemented")
	}
}

// handleInvite dispatches on the server sub-app (REC / Voice / Shunting
// / Safety-Device — FIS Fig 2 four blue pills) classified from the
// SIP Resource-Priority header, then applies the per-sub-app
// admission + floor-priority rules.
func handleInvite(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) {
	callID := req.GetHeader("Call-ID")
	from := req.GetHeader("From")
	rp := req.GetHeader("Resource-Priority")

	sub := cfg.Policy.Classify(rp)
	priority := cfg.Policy.Priority(sub)

	// Functional-alias resolution (§9A) + group affiliation (§9): the
	// From URI resolves to the caller's MC service ID, and a group
	// call is admitted only if the caller is affiliated to the target
	// group (the INVITE To/Request-URI). Emergency sub-apps bypass the
	// gate. A non-affiliated caller is rejected with 403 (§9).
	// Classification (TS 24.379 Annex F.1 <session-type>, <broadcast-ind>,
	// RFC 4826 resource list, RFC 5373 answer modes): a bare INVITE is
	// the selected-profile FRMCS voice session; an mcptt-info body names
	// a prearranged group call, a broadcast group call, a private call or
	// an ambient listening call (services.go).
	cr, refusal := classifyMCPTTCall(req)
	if refusal != nil {
		rt.Log.Printf("SIP INVITE call=%s from=%s → %d: %s", callID, from, refusal.Code, refusal.Warning)
		respondWarning(rt, req, addr, refusal.Code, refusal.Reason, refusal.Warning)
		return
	}
	target := cr.Target
	fromURI := extractURI(from)
	if iwfHookRef != nil && fromURI == iwfHookRef.psi && cr.Info != nil && cr.Info.CallingUserID != "" {
		// A request from the IWF on behalf of an LMR user: the calling user
		// is <mcptt-calling-user-id> (TS 29.379 10.1.3.1.1 item 7; TS 23.283
		// 8.1 identity mapping), not the IWF's own identity.
		fromURI = cr.Info.CallingUserID
		rt.Log.Printf("SIP INVITE call=%s from the IWF on behalf of %s", callID, fromURI)
	}
	caller, _ := groups.Resolve(fromURI)
	if cr.optional() {
		// 11.1.1.3.1.1 / 11.1.6.3.1.1 / 4.12: the optional services decide
		// authorisation from the user profiles; the affiliation gate
		// still applies to the broadcast group call's group.
		if refusal := mcpttSvc.authorise(cr, string(caller)); refusal != nil {
			rt.Log.Printf("SIP INVITE call=%s from=%s %s → %d: %s", callID, from, cr.Kind, refusal.Code, refusal.Warning)
			respondWarning(rt, req, addr, refusal.Code, refusal.Reason, refusal.Warning)
			return
		}
	}
	if cr.Kind == kindPrivate || cr.Kind == kindAmbient {
		target = "" // no group admission for a call to the dispatcher position
	}
	participant, admitted := admit(groups, sub, fromURI, target)
	if !admitted {
		rt.Log.Printf("SIP INVITE call=%s from=%s → 403: not affiliated to group %s (§9)",
			callID, participant, target)
		respond(rt, req, addr, 403, "Forbidden")
		return
	}
	floor.AddParticipant(callID, participant, priority)

	// TS 24.379 4.12: a participant joining an established broadcast
	// group call only receives; it never requests the floor at INVITE
	// time (TS 24.380 denies it) and must not displace the originator.
	joinOnly := false
	if cr.Kind == kindBroadcast {
		if bc, orig := floor.IsBroadcast(callID); bc && orig != participant {
			joinOnly = true
		}
	}
	granted := false
	if !joinOnly {
		granted = floor.RequestFloor(callID, participant)
	}
	// The plane's mandatory-accept sub-apps (railway: REC + safety
	// device per FRS §10.11.1.1 + §5.1): if the plain request was
	// queued, force-preempt the current holder and retry.
	if !granted && cfg.Policy.MandatoryAccept(sub) {
		floor.mu.Lock()
		h := ""
		if c, ok := floor.calls[callID]; ok {
			h = c.holder
		}
		floor.mu.Unlock()
		if h != "" && h != participant {
			floor.ReleaseFloor(callID, h)
			granted = floor.RequestFloor(callID, participant)
		}
	}

	// SDP offer/answer (RFC 3264): learn the caller's audio RTP
	// endpoint for port-exact QoS and prepare the answer for the 200.
	media, haveOffer := parseOffer(cr.SDPType, cr.SDP)
	if cr.SDPType == "" {
		media, haveOffer = parseOffer(req.GetHeader("Content-Type"), req.Body)
	}
	offerBody := req.Body
	if cr.SDP != "" {
		offerBody = cr.SDP
	}
	e2eTarget := target
	if cr.Kind == kindPrivate || cr.Kind == kindAmbient {
		e2eTarget = cr.Target // the dispatcher position: PCK path
	}

	// End-to-end security gate (TS 24.379 §6.2.1 item 4; RFC 4567
	// §4.1.2): the offer must carry an I_MESSAGE that authenticates and
	// decapsulates for this server, else the session is refused with 488
	// and a Warning naming the cause. Nothing proceeds in the clear.
	if e2eRef != nil {
		if !haveOffer {
			floor.RemoveCall(callID)
			respondWarning(rt, req, addr, 488, "Not Acceptable Here", "end-to-end security is required: INVITE carries no SDP offer with a=key-mgmt:mikey (TS 24.379 6.2.1)")
			return
		}
		if err := e2eRef.acceptOffer(context.Background(), callID, e2eTarget, offerBody); err != nil {
			floor.RemoveCall(callID)
			rt.Log.Printf("SIP INVITE call=%s from=%s → 488: %v", callID, participant, err)
			respondWarning(rt, req, addr, 488, "Not Acceptable Here", err.Error())
			return
		}
	}
	ueIP := addr.IP.String()
	if haveOffer && media.ip != "" {
		ueIP = media.ip // c= in the offer wins over the UDP source
	}
	serverFloorSSRC := uint32(0)
	if haveOffer && voiceFloor != nil && media.floorPort > 0 && media.floorSSRC != 0 {
		floorIP := net.ParseIP(media.floorIP)
		if floorIP == nil {
			floorIP = addr.IP
		}
		serverFloorSSRC = voiceFloor.Register(callID, participant, floorIP, media.floorPort, media.floorSSRC, media.audioSSRC, media.floorQueueing)
	}

	rt.Log.Printf("SIP INVITE call=%s from=%s sub-app=%s priority=%d floor=%v media=%s:%d",
		callID, participant, sub, priority, granted, ueIP, media.rtpPort)

	// Invoke mission-critical QoS toward the 5G core for the admitted
	// call (TS 29.514 §4.2.2.19) — asynchronously: call setup never
	// waits on the AF, the call rides the default flow until the
	// dedicated 5QI-65 flow lands. The learned RTP port makes the SDF
	// filter port-exact; 0 (no offer) falls back to a whole-IP filter.
	if qos != nil {
		go qos.request(rt.Log.Printf, callID, sub, participant, ueIP, media.rtpPort)
	}

	if cr.Kind == kindBroadcast && !joinOnly {
		// TS 24.379 4.12: only the originator transmits; the floor server
		// carries the Floor Indicator and denies the others (floor.go).
		floor.SetBroadcast(callID, participant)
	}
	if !granted && !joinOnly {
		respond(rt, req, addr, 183, "Session Progress")
		return
	}
	answer := ""
	if haveOffer {
		answer = buildAnswerWithFloor(offerBody, cfg.LocalIP, cfg.RTPPort, cfg.FloorPort, serverFloorSSRC)
	}
	if cr.optional() {
		if answer == "" {
			floor.RemoveCall(callID)
			respondWarning(rt, req, addr, 488, "Not Acceptable Here", "no acceptable media stream in the offer (11.1.1.4.2 item 5)")
			return
		}
		if cr.Kind == kindBroadcast {
			// The broadcast group call is answered like any group call, with
			// the dialog recorded so the server can release it (6.3.8.1).
			tag := safeToken("srv" + callID)
			mcpttSvc.RegisterGroupCall(req, addr, cr, participant, tag)
			sipRef.respondCall(req, addr, 200, "OK", answer, nil, tag)
			return
		}
		if cr.AnswerMode == "Manual" {
			pendingInvites.mu.Lock()
			pendingInvites.m[callID] = pendingInvite{req: req, addr: addr}
			pendingInvites.mu.Unlock()
		}
		mcpttSvc.accept(sipRef, req, addr, cr, participant, answer)
		return
	}
	// 200 OK with an SDP answer when the offer carried a codec we
	// accept; otherwise a bodyless 200 (delayed-offer / re-offer).
	if answer != "" {
		respondSDP(rt, req, addr, 200, "OK", answer)
		if !iwfHookRef.originated(extractURI(from)) { // the IWF is already on an LMR-originated call
			iwfHookRef.groupCallStarted(sipRef, callID, target, participant, answer)
		}
		return
	}
	respond(rt, req, addr, 200, "OK")
}

// sipResponder is the SIP surface the optional services use.
type sipResponder struct{ rt *Runtime }

// listenSIP is the server's listening SIP transport: requests the server
// originates (IWF INVITEs, server BYEs) go out from it so that the
// responses come back to the socket the server reads (RFC 3261 18.1.1).
var listenSIP *sipstack.SipTransport

var sipRef *sipResponder

// respondCall sends a response with extra headers and, for a final
// answer creating a dialog, the server's To tag (RFC 3261 §12.1.1).
func (v *sipResponder) respondCall(req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason, sdp string, extra map[string]string, toTag string) {
	resp := &sipstack.SipResponse{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, StatusCode: code, Reason: reason}
	for _, h := range []string{"Via", "From", "To", "Call-ID", "CSeq"} {
		if val := req.GetHeader(h); val != "" {
			if h == "To" && toTag != "" && headerParam(val, "tag") == "" {
				val += ";tag=" + toTag
			}
			resp.SetHeader(h, val)
		}
	}
	for k, val := range extra {
		resp.SetHeader(k, val)
	}
	if sdp != "" {
		resp.SetHeader("Content-Type", "application/sdp")
		resp.Body = sdp
	}
	resp.SetHeader("Content-Length", strconv.Itoa(len(sdp)))
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		v.rt.Log.Printf("SIP respond dial: %v", err)
		return
	}
	defer conn.Close()
	_, _ = conn.Write(resp.Serialize())
}

// sendRequest sends a server-originated request (BYE) to a client.
func (v *sipResponder) sendRequest(req *sipstack.SipRequest, addr *net.UDPAddr) {
	if listenSIP != nil {
		if err := listenSIP.SendMessage(req, addr); err != nil {
			v.rt.Log.Printf("SIP %s send: %v", req.Method, err)
		}
		return
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		v.rt.Log.Printf("SIP %s dial: %v", req.Method, err)
		return
	}
	defer conn.Close()
	if _, err := conn.Write(req.Serialize()); err != nil {
		v.rt.Log.Printf("SIP %s send: %v", req.Method, err)
	}
}

func handleBye(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) {
	callID := req.GetHeader("Call-ID")
	if e2eRef != nil {
		e2eRef.release(callID)
	}
	mcpttSvc.Released(callID)
	iwfHookRef.groupCallReleased(sipRef, callID)
	floor.BeginRelease(callID)
	if voiceFloor != nil {
		voiceFloor.RemoveCall(callID)
	}
	floor.RemoveCall(callID)
	// Release the call's MC QoS app session so the PCF removes the MC
	// PCC rule and the SMF tears the dedicated flow down.
	if qos != nil {
		go qos.release(rt.Log.Printf, callID)
	}
	rt.Log.Printf("SIP BYE call=%s", callID)
	respond(rt, req, addr, 200, "OK")
}

// respond builds + sends a SIP response with the minimal compliant
// header echo set (Via, From, To, Call-ID, CSeq per RFC 3261 §8.2.6).
func respond(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason string) {
	respondSDP(rt, req, addr, code, reason, "")
}

// respondSDP is respond with an optional SDP answer body (RFC 3264
// §6): when sdpBody is non-empty the response carries it with
// Content-Type application/sdp and the matching Content-Length.
func respondSDP(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason, sdpBody string) {
	respondFull(rt, req, addr, code, reason, sdpBody, "")
}

// respondWarning is respond with a Warning header (RFC 3261 §20.43,
// warn-code 399 "Miscellaneous warning") carrying the refusal text —
// the form RFC 4567 §4.1.2 prescribes for a rejected key-management
// offer.
func respondWarning(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason, warning string) {
	respondFull(rt, req, addr, code, reason, "", fmt.Sprintf("399 %s %q", cfg.LocalIP, warning))
}

func respondFull(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason, sdpBody, warning string) {
	resp := &sipstack.SipResponse{
		SipMessage: sipstack.SipMessage{Headers: map[string][]string{}},
		StatusCode: code,
		Reason:     reason,
	}
	for _, h := range []string{"Via", "From", "To", "Call-ID", "CSeq"} {
		if v := req.GetHeader(h); v != "" {
			resp.SetHeader(h, v)
		}
	}
	if sdpBody != "" {
		resp.SetHeader("Content-Type", "application/sdp")
		resp.Body = sdpBody
	}
	if warning != "" {
		resp.SetHeader("Warning", warning)
	}
	resp.SetHeader("Content-Length", strconv.Itoa(len(sdpBody)))
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		rt.Log.Printf("SIP respond dial: %v", err)
		return
	}
	defer conn.Close()
	_, _ = conn.Write(resp.Serialize())
}

// extractURI pulls the URI out of a From/To header value like
// `"Driver" <sip:driver@mcptt.example.com>;tag=abc`.
func extractURI(header string) string {
	if i := strings.Index(header, "<"); i >= 0 {
		if j := strings.Index(header[i+1:], ">"); j >= 0 {
			return header[i+1 : i+1+j]
		}
	}
	s := strings.TrimSpace(header)
	if sc := strings.IndexAny(s, " ;"); sc >= 0 {
		return strings.TrimSpace(s[:sc])
	}
	return s
}
