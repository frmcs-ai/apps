// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package iwfsrv is the interworking-function service both planes run
// between the MCX plane and a legacy radio system, on the mmt-mcx/mciwf
// core (3GPP TS 23.283; TS 29.379 on IWF-1; TS 29.582 on IWF-2). The
// railway plane pairs it with GSM-R / VHF sides, public safety with
// TETRA / P25 / DMR; every side but the bench loopback is an explicit
// not-deployed adapter until its gateway contract exists.
//
// LMR → MCX (the IWF performing the participating role for its homed
// users): the plane mounts LMREvent at POST /lmr/event and the legacy
// gateway (or the tester as the LMR side) posts {kind, lmr_user,
// lmr_group | lmr_target, text, priority}: group-call / group-release →
// prearranged group call INVITE / BYE toward the MCPTT server (TS 29.379
// 10.1.3.1.1, 6.6.2.1.3); private-call / private-release → private call
// (11.1.2.1.1); emergency / emergency-cancel → SIP MESSAGE emergency
// notification (12.1.1); sds → standalone SDS through the MCData client
// (TS 29.582 9.2.2.2.1).
//
// MCX → LMR: what the MC servers tell the IWF is delivered to the LMR
// side through the adapter: SDS terminated at the IWF's registered
// MCData contacts (the IWF registers every homed user's MCData ID,
// TS 29.582 5.2.1) reaches the LMR user; a group call the MCPTT server
// starts on an interworking group with IWF-homed members is announced by
// the server's IWF hook and answered here.
//
// Identity mapping (TS 23.283 8.1) is the map JSON; nothing is derived
// by pattern. Affiliation of the homed users to the interworking groups
// (10.1.2.2) is the servers' configuration; the IWF states which users
// it homes on /status.
package iwfsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mciwf"
	"github.com/makemytechnology/mmt-mcx/mcptt"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
	"github.com/makemytechnology/mmt-mcx/sdp"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

// Options is everything the service reads; the plane fills it from its
// -iwf-* flags (the same names on both planes).
type Options struct {
	ServiceName       string // echoed on /status ("mciwf")
	MapFile           string // JSON identity mapping (TS 23.283 8.1); required
	LMRSystem         string // loopback | tetra | p25 | dmr | gsm-r | analogue-fm; must match the map
	LMRGateway        string // legacy gateway address; empty = that side explicitly not deployed
	LocalIP           string
	SIPPort           int
	RTPPort           int
	FloorPort         int
	MCPTTServer       string // host:port of the MCPTT server's SIP listener (IWF-1)
	ControllingPSI    string
	ParticipatingPSI  string
	SessionExpires    int
	MCDataServer      string // empty = SDS interworking NOT deployed
	MCDataPSI         string
	MCDataPort        int
	MCDataMaxSDSBytes int
}

// IWF is the running service.
type IWF struct {
	o       Options
	m       *mciwf.Map
	side    mciwf.LMRSide
	state   *mciwf.State
	log     *log.Logger
	tr      *sipstack.SipTransport
	server  *net.UDPAddr
	mu      sync.Mutex
	dialogs map[string]*dialog // by Call-ID (outgoing INVITEs)
	seq     int
	mcd     map[string]*mcdata.Client // per homed user (MCData ID)
	mcdSnap func() map[string]any
	stats   map[string]int
}

type dialog struct {
	callID, fromTag, toTag, remoteURI string
	cseq                              int
	session                           string
	status                            int
	answer                            string
}

// Start loads the map, mounts the LMR side, binds the SIP endpoint and,
// when an MCData server is named, registers the homed users' MCData
// clients. It refuses every missing required option.
func Start(ctx context.Context, o Options, logger *log.Logger) (*IWF, error) {
	if logger == nil {
		return nil, errors.New("iwfsrv: a logger is required")
	}
	if o.MapFile == "" || o.LMRSystem == "" || o.SIPPort == 0 || o.RTPPort == 0 || o.FloorPort == 0 || o.MCPTTServer == "" || o.ControllingPSI == "" {
		return nil, errors.New("required: -iwf-map -iwf-lmr -iwf-sip-port -iwf-rtp-port -iwf-floor-port -iwf-mcptt-server -iwf-controlling-psi")
	}
	if o.LocalIP == "" {
		o.LocalIP = "127.0.0.1"
	}
	if o.ServiceName == "" {
		o.ServiceName = "mciwf"
	}
	m, err := mciwf.LoadMap(o.MapFile)
	if err != nil {
		return nil, err
	}
	if string(m.System) != o.LMRSystem {
		return nil, fmt.Errorf("mciwf: -iwf-lmr %q does not match the map's system %q", o.LMRSystem, m.System)
	}
	side, err := mciwf.NewAdapter(m.System, o.LMRGateway)
	if err != nil {
		return nil, err
	}
	srv, err := net.ResolveUDPAddr("udp", o.MCPTTServer)
	if err != nil {
		return nil, fmt.Errorf("-iwf-mcptt-server: %w", err)
	}
	f := &IWF{o: o, m: m, side: side, state: mciwf.NewState(nil), log: logger, server: srv, dialogs: map[string]*dialog{}, mcd: map[string]*mcdata.Client{}, stats: map[string]int{}}
	f.tr = sipstack.NewSipTransport(o.LocalIP, o.SIPPort, f.dispatch)
	if err := f.tr.Start(); err != nil {
		return nil, fmt.Errorf("SIP: %w", err)
	}
	if o.MCDataServer != "" {
		if err := f.startMCData(ctx); err != nil {
			f.tr.Stop()
			return nil, err
		}
	} else {
		logger.Printf("SDS interworking (IWF-2) NOT deployed (-iwf-mcdata-server empty)")
	}
	go func() { <-ctx.Done(); f.tr.Stop() }()
	logger.Printf("mciwf up: system %s (%s), %d homed users, %d interworking groups, MCPTT server %s, controlling PSI %s", m.System, side.Status()["gateway"], len(m.Users), len(m.Groups), o.MCPTTServer, o.ControllingPSI)
	return f, nil
}

// Routes are the service's HTTP handlers: /lmr/event (the LMR-side
// intake) and /status.
func (f *IWF) Routes() map[string]http.Handler {
	return map[string]http.Handler{
		"/lmr/event": http.HandlerFunc(f.lmrEvent),
		"/status":    http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, f.Snapshot()) }),
	}
}

// Snapshot is the /status view.
func (f *IWF) Snapshot() map[string]any { return f.snapshot() }

// offer is the IWF's SDP offer (TS 29.379 6.6.2.1.1.1): one speech
// stream (i=speech) and one media-floor control entity.
func (f *IWF) offer() []byte {
	return []byte(fmt.Sprintf("v=0\r\no=iwf 1 1 IN IP4 %s\r\ns=IWF\r\nc=IN IP4 %s\r\nt=0 0\r\n"+
		"m=audio %d RTP/AVP 97\r\ni=speech\r\na=rtpmap:97 AMR-WB/16000\r\na=fmtp:97 octet-align=1;mode-change-capability=2\r\na=sendrecv\r\n"+
		"m=application %d udp MCPTT\r\na=fmtp:MCPTT mc_queueing;mc_priority=0;mc_floor_ssrc=%d\r\n", f.o.LocalIP, f.o.LocalIP, f.o.RTPPort, f.o.FloorPort, 0x1f00+f.o.FloorPort%0xff))
}

func (f *IWF) lmrEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var ev mciwf.Event
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ev.At = time.Now().UTC()
	if err := ev.Validate(f.m); err != nil {
		f.count("events_refused")
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.count("events_" + ev.Kind)
	out := map[string]any{"kind": ev.Kind}
	var err error
	switch ev.Kind {
	case "group-call":
		out["session"], err = f.groupCall(r.Context(), ev)
	case "group-release":
		out["session"], err = f.groupRelease(ev)
	case "private-call":
		out["session"], err = f.privateCall(ev)
	case "private-release":
		out["session"], err = f.privateRelease(ev)
	case "emergency", "emergency-cancel":
		out["message"], err = f.emergency(ev, ev.Kind == "emergency-cancel")
	case "sds":
		out["sds"], err = f.sds(ev)
	default:
		err = fmt.Errorf("event %s is not interworked on IWF-1 in this build (floor PTT relays ride the server's floor control)", ev.Kind)
	}
	if err != nil {
		out["error"] = err.Error()
		f.count("events_failed")
		writeJSON(w, http.StatusBadGateway, out)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (f *IWF) sendInvite(p *mciwf.InviteParams, sess mciwf.Session) (*mciwf.Session, error) {
	f.mu.Lock()
	f.seq++
	callID := fmt.Sprintf("iwf-%d-%d@%s", time.Now().UnixNano(), f.seq, f.o.LocalIP)
	d := &dialog{callID: callID, fromTag: fmt.Sprintf("iwf%d", f.seq), remoteURI: p.RequestURI, cseq: 1}
	f.dialogs[callID] = d
	f.mu.Unlock()
	req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "INVITE", RequestURI: p.RequestURI}
	req.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bK%s", f.o.LocalIP, f.o.SIPPort, d.fromTag))
	req.SetHeader("Max-Forwards", "70")
	req.SetHeader("From", "<"+f.m.IWFID+">;tag="+d.fromTag)
	req.SetHeader("To", "<"+p.RequestURI+">")
	req.SetHeader("Call-ID", callID)
	req.SetHeader("CSeq", "1 INVITE")
	req.SetHeader("Contact", fmt.Sprintf("<sip:iwf@%s:%d>%s", f.o.LocalIP, f.o.SIPPort, p.ContactTags))
	for k, vs := range p.Headers {
		req.Headers[k] = vs
	}
	req.SetHeader("Content-Type", p.ContentType)
	req.Body = string(p.Body)
	req.SetHeader("Content-Length", strconv.Itoa(len(p.Body)))
	sess.CallID, sess.State = callID, "inviting"
	stored := f.state.Put(sess)
	d.session = callID
	if err := f.tr.SendMessage(req, f.server); err != nil {
		return stored, fmt.Errorf("INVITE toward %s: %w", f.o.MCPTTServer, err)
	}
	f.log.Printf("IWF-1 INVITE %s → %s (%s %s)", callID, p.RequestURI, sess.Kind, sess.MCGroup+sess.MCUser)
	return stored, nil
}

func (f *IWF) groupCall(ctx context.Context, ev mciwf.Event) (*mciwf.Session, error) {
	g, _ := f.m.GroupByLMR(ev.LMRGroup)
	u, _ := f.m.UserByLMR(ev.LMRUser)
	if cur := f.state.ByGroup(g.MCGroupID); cur != nil {
		return cur, fmt.Errorf("interworking group %s already has session %s (%s)", g.MCGroupID, cur.CallID, cur.State)
	}
	p, err := mciwf.GroupCallInvite(f.m, f.o.ControllingPSI, ev.LMRUser, ev.LMRGroup, ev.Priority, f.offer(), f.o.SessionExpires)
	if err != nil {
		return nil, err
	}
	sess, err := f.sendInvite(p, mciwf.Session{Kind: "group", MCGroup: g.MCGroupID, LMRGroup: g.LMRID, LMRUser: u.LMRID, MCUser: u.MCPTTID, Origin: "lmr", Priority: ev.Priority})
	if err != nil {
		return sess, err
	}
	_ = f.side.GroupCallSetup(ctx, g, u, ev.Priority == "emergency") // the LMR side already knows: it originated
	return sess, nil
}

func (f *IWF) privateCall(ev mciwf.Event) (*mciwf.Session, error) {
	if f.o.ParticipatingPSI == "" {
		return nil, errors.New("private calls toward MC users need -iwf-participating-psi (TS 24.379 11.1.1.2.1.1 item 1)")
	}
	u, _ := f.m.UserByLMR(ev.LMRUser)
	p, err := mciwf.PrivateCallInvite(f.m, f.o.ParticipatingPSI, ev.LMRUser, ev.LMRTarget, "Auto", f.offer(), f.o.SessionExpires)
	if err != nil {
		return nil, err
	}
	return f.sendInvite(p, mciwf.Session{Kind: "private", MCUser: ev.LMRTarget, LMRUser: u.LMRID, Origin: "lmr"})
}

func (f *IWF) release(sess *mciwf.Session) (*mciwf.Session, error) {
	f.mu.Lock()
	d := f.dialogs[sess.CallID]
	if d != nil {
		d.cseq++
	}
	f.mu.Unlock()
	if d == nil {
		return sess, fmt.Errorf("no dialog for session %s", sess.CallID)
	}
	if sess.State != "established" {
		// 6.6.2.1.3 applies to an established session; an unanswered
		// INVITE is cancelled instead.
		req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "CANCEL", RequestURI: d.remoteURI}
		req.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bK%s", f.o.LocalIP, f.o.SIPPort, d.fromTag))
		req.SetHeader("From", "<"+f.m.IWFID+">;tag="+d.fromTag)
		req.SetHeader("To", "<"+d.remoteURI+">")
		req.SetHeader("Call-ID", d.callID)
		req.SetHeader("CSeq", "1 CANCEL")
		req.SetHeader("Content-Length", "0")
		_ = f.tr.SendMessage(req, f.server)
	} else {
		req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "BYE", RequestURI: d.remoteURI}
		req.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bKbye%s%d", f.o.LocalIP, f.o.SIPPort, d.fromTag, d.cseq))
		req.SetHeader("Max-Forwards", "70")
		req.SetHeader("From", "<"+f.m.IWFID+">;tag="+d.fromTag)
		to := "<" + d.remoteURI + ">"
		if d.toTag != "" {
			to += ";tag=" + d.toTag
		}
		req.SetHeader("To", to)
		req.SetHeader("Call-ID", d.callID)
		req.SetHeader("CSeq", strconv.Itoa(d.cseq)+" BYE")
		req.SetHeader("P-Asserted-Identity", "<"+f.m.IWFID+">") // 6.6.2.1.3 item 4
		req.SetHeader("Content-Length", "0")
		_ = f.tr.SendMessage(req, f.server)
	}
	out, _ := f.state.Update(sess.CallID, func(s *mciwf.Session) { s.State = "released" })
	f.log.Printf("IWF-1 release %s (%s)", sess.CallID, sess.Kind)
	return out, nil
}

func (f *IWF) groupRelease(ev mciwf.Event) (*mciwf.Session, error) {
	g, _ := f.m.GroupByLMR(ev.LMRGroup)
	cur := f.state.ByGroup(g.MCGroupID)
	if cur == nil {
		return nil, fmt.Errorf("no interworked session on %s", g.MCGroupID)
	}
	out, err := f.release(cur)
	_ = f.side.GroupCallRelease(context.Background(), g)
	return out, err
}

func (f *IWF) privateRelease(ev mciwf.Event) (*mciwf.Session, error) {
	u, _ := f.m.UserByLMR(ev.LMRUser)
	var cur *mciwf.Session
	for _, s := range f.state.Snapshot()["sessions"].([]mciwf.Session) {
		if s.Kind == "private" && s.LMRUser == u.LMRID && s.State != "released" {
			c := s
			cur = &c
		}
	}
	if cur == nil {
		return nil, fmt.Errorf("no private session for %s", ev.LMRUser)
	}
	return f.release(cur)
}

func (f *IWF) emergency(ev mciwf.Event, cancel bool) (map[string]any, error) {
	p, err := mciwf.EmergencyAlertMessage(f.m, f.o.ControllingPSI, ev.LMRUser, ev.LMRGroup, cancel)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.seq++
	n := f.seq
	f.mu.Unlock()
	callID := fmt.Sprintf("iwf-msg-%d@%s", n, f.o.LocalIP)
	req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "MESSAGE", RequestURI: p.RequestURI}
	req.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bKmsg%d", f.o.LocalIP, f.o.SIPPort, n))
	req.SetHeader("Max-Forwards", "70")
	req.SetHeader("From", fmt.Sprintf("<%s>;tag=iwfm%d", f.m.IWFID, n))
	req.SetHeader("To", "<"+p.RequestURI+">")
	req.SetHeader("Call-ID", callID)
	req.SetHeader("CSeq", "1 MESSAGE")
	for k, vs := range p.Headers {
		req.Headers[k] = vs
	}
	req.SetHeader("Content-Type", p.ContentType)
	req.Body = string(p.Body)
	req.SetHeader("Content-Length", strconv.Itoa(len(p.Body)))
	if err := f.tr.SendMessage(req, f.server); err != nil {
		return nil, err
	}
	f.count("emergency_messages")
	return map[string]any{"call_id": callID, "cancel": cancel, "request_uri": p.RequestURI}, nil
}

// dispatch handles what the MCPTT server sends back (responses to the
// IWF's INVITE / MESSAGE) and what it sends to the IWF (BYE on a
// released session; INVITEs of the server's IWF hook for MC-originated
// group calls, answered with the IWF's SDP).
func (f *IWF) dispatch(msg any, addr *net.UDPAddr) {
	switch m := msg.(type) {
	case *sipstack.SipResponse:
		callID := m.GetHeader("Call-ID")
		f.mu.Lock()
		d := f.dialogs[callID]
		f.mu.Unlock()
		if d == nil {
			return
		}
		d.status = m.StatusCode
		if tag := headerParam(m.GetHeader("To"), "tag"); tag != "" {
			d.toTag = tag
		}
		switch {
		case m.StatusCode >= 200 && m.StatusCode < 300:
			if cseq := m.GetHeader("CSeq"); strings.HasSuffix(cseq, "INVITE") {
				ack := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "ACK", RequestURI: d.remoteURI}
				ack.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bKack%s", f.o.LocalIP, f.o.SIPPort, d.fromTag))
				ack.SetHeader("From", m.GetHeader("From"))
				ack.SetHeader("To", m.GetHeader("To"))
				ack.SetHeader("Call-ID", callID)
				ack.SetHeader("CSeq", "1 ACK")
				ack.SetHeader("Content-Length", "0")
				_ = f.tr.SendMessage(ack, addr)
				d.answer = m.Body
				f.state.Update(callID, func(s *mciwf.Session) { s.State = "established" })
				f.count("invites_2xx")
				f.log.Printf("IWF-1 %s established (200 OK%s)", callID, mediaNote(m.Body))
			}
		case m.StatusCode >= 300:
			f.state.Update(callID, func(s *mciwf.Session) { s.State = fmt.Sprintf("refused-%d", m.StatusCode) })
			f.count("invites_refused")
			f.log.Printf("IWF-1 %s refused: %d %s %s", callID, m.StatusCode, m.Reason, m.GetHeader("Warning"))
		}
	case *sipstack.SipRequest:
		callID := m.GetHeader("Call-ID")
		switch m.Method {
		case "BYE":
			f.respond(m, addr, 200, "OK", nil)
			if s, ok := f.state.Update(callID, func(s *mciwf.Session) { s.State = "released" }); ok {
				f.count("server_byes")
				if s.Kind == "group" {
					if g, err := f.m.GroupByMC(s.MCGroup); err == nil {
						_ = f.side.GroupCallRelease(context.Background(), g)
					}
				}
			}
		case "INVITE":
			// The MCPTT server's IWF hook: an MC-originated group call on an
			// interworking group with IWF-homed members (TS 23.283 10.3.3.2
			// step 3). Answer with the IWF's offer as the SDP answer form.
			// The offer is the SDP part of a multipart body (mcptt-info + SDP,
			// TS 24.379 6.3.3.1.x) or a bare SDP body.
			offer := m.Body
			if parts, err := mcptt.SplitBodies(m.GetHeader("Content-Type"), []byte(m.Body)); err == nil {
				if sdpPart, ok := mcptt.FindPart(parts, mcptt.MIMESDP); ok {
					offer = string(sdpPart)
				}
			}
			ans := f.answerFor(offer)
			if ans == "" {
				f.log.Printf("IWF-1 server INVITE %s refused: no speech stream in the offer", callID)
				f.respond(m, addr, 488, "Not Acceptable Here", map[string]string{"Warning": fmt.Sprintf("399 %s %q", f.o.LocalIP, "no speech stream in the offer (TS 29.379 6.6.2.2.1)")})
				return
			}
			group := mcGroupOf(m)
			g, err := f.m.GroupByMC(group)
			if err != nil {
				f.log.Printf("IWF-1 server INVITE %s refused: %v", callID, err)
				f.respond(m, addr, 403, "Forbidden", map[string]string{"Warning": fmt.Sprintf("399 %s %q", f.o.LocalIP, err.Error())})
				return
			}
			tag := fmt.Sprintf("iwfs%d", time.Now().UnixNano()%1000000)
			f.respond(m, addr, 200, "OK", map[string]string{"Content-Type": "application/sdp", "Contact": fmt.Sprintf("<sip:iwf@%s:%d>", f.o.LocalIP, f.o.SIPPort), "P-Asserted-Identity": "<" + f.m.IWFID + ">", "__body": ans, "__totag": tag})
			f.state.Put(mciwf.Session{Kind: "group", MCGroup: g.MCGroupID, LMRGroup: g.LMRID, Origin: "mc", CallID: callID, State: "established"})
			f.count("server_invites")
			_ = f.side.GroupCallSetup(context.Background(), g, &mciwf.User{LMRID: "mc-originated"}, false)
			f.log.Printf("IWF-1 server INVITE %s for %s answered; LMR side told", callID, g.MCGroupID)
		case "ACK":
		case "OPTIONS":
			f.respond(m, addr, 200, "OK", nil)
		default:
			f.respond(m, addr, 501, "Not Implemented", nil)
		}
	}
}

func (f *IWF) respond(req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason string, extra map[string]string) {
	resp := &sipstack.SipResponse{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, StatusCode: code, Reason: reason}
	for _, h := range []string{"Via", "From", "To", "Call-ID", "CSeq"} {
		if v := req.GetHeader(h); v != "" {
			resp.SetHeader(h, v)
		}
	}
	body := ""
	for k, v := range extra {
		switch k {
		case "__body":
			body = v
		case "__totag":
			resp.SetHeader("To", req.GetHeader("To")+";tag="+v)
		default:
			resp.SetHeader(k, v)
		}
	}
	resp.Body = body
	resp.SetHeader("Content-Length", strconv.Itoa(len(body)))
	_ = f.tr.SendMessage(resp, addr)
}

// answerFor builds the IWF's SDP answer to a server offer: the IWF's
// speech port and floor port mirrored against the offer's audio /
// MCPTT floor media lines (TS 29.379 6.6.2.2.1 → 6.1.2).
func (f *IWF) answerFor(offer string) string {
	s, err := sdp.Parse([]byte(offer))
	if err != nil {
		return ""
	}
	hasAudio := false
	for _, m := range s.Media {
		if m.Type == "audio" {
			hasAudio = true
		}
	}
	if !hasAudio {
		return ""
	}
	return fmt.Sprintf("v=0\r\no=iwf 1 2 IN IP4 %s\r\ns=IWF\r\nc=IN IP4 %s\r\nt=0 0\r\nm=audio %d RTP/AVP 97\r\ni=speech\r\na=rtpmap:97 AMR-WB/16000\r\na=fmtp:97 octet-align=1\r\na=sendrecv\r\nm=application %d udp MCPTT\r\na=fmtp:MCPTT mc_floor_ssrc=%d\r\n", f.o.LocalIP, f.o.LocalIP, f.o.RTPPort, f.o.FloorPort, 0x1f00+f.o.FloorPort%0xff)
}

func mcGroupOf(req *sipstack.SipRequest) string {
	if i := strings.Index(req.Body, "<mcptt-request-uri>"); i >= 0 {
		rest := req.Body[i+len("<mcptt-request-uri>"):]
		if j := strings.Index(rest, "</mcptt-request-uri>"); j > 0 {
			return rest[:j]
		}
	}
	return strings.Trim(strings.SplitN(req.GetHeader("To"), ";", 2)[0], "<> ")
}

func mediaNote(body string) string {
	if strings.Contains(body, "m=audio") {
		return ", speech answered"
	}
	return ""
}

func headerParam(h, name string) string {
	for _, p := range strings.Split(h, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
		if ok && strings.EqualFold(k, name) {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

// startMCData registers one MCData client per homed user (TS 29.582
// 5.2.1: the IWF serves originating and terminating users homed in it),
// each on its own SIP port from -iwf-mcdata-sip-port upward through the
// shared mcxsip runner (registration refresh included), and
// delivers SDS terminated at those contacts to the LMR side.
func (f *IWF) startMCData(ctx context.Context) error {
	if f.o.MCDataPSI == "" || f.o.MCDataPort == 0 || f.o.MCDataMaxSDSBytes == 0 {
		return errors.New("SDS interworking needs -iwf-mcdata-psi, -iwf-mcdata-sip-port and -iwf-mcdata-max-sds-bytes")
	}
	port := f.o.MCDataPort
	for i := range f.m.Users {
		u := &f.m.Users[i]
		var c *mcdata.Client
		var err error
		// one port per homed user from -iwf-mcdata-sip-port upward; a port
		// another process already holds is skipped (logged), not fatal
		for tries := 0; tries < 64; tries++ {
			c, err = mcxsip.StartClient(ctx, mcxsip.ClientOptions{LocalIP: f.o.LocalIP, LocalPort: port, Server: f.o.MCDataServer,
				MCDataID: u.MCDataID, ClientID: "urn:uuid:iwf-" + strings.NewReplacer(":", "-", "@", "-").Replace(u.LMRID), PSI: f.o.MCDataPSI,
				RegisterExpires: 300, MaxSDSBytes: f.o.MCDataMaxSDSBytes, Log: f.log.Printf})
			if err == nil || !strings.Contains(err.Error(), "address already in use") {
				break
			}
			f.log.Printf("mcdata client for %s: port %d in use, trying %d", u.MCDataID, port, port+1)
			port++
		}
		if err != nil {
			return fmt.Errorf("mcdata client for %s: %w", u.MCDataID, err)
		}
		f.mcd[u.MCDataID] = c
		go f.watchInbox(ctx, u.MCDataID, c)
		port++
	}
	f.log.Printf("IWF-2 SDS interworking deployed: %d homed users registering toward %s (ports %d..%d)", len(f.mcd), f.o.MCDataServer, f.o.MCDataPort, port-1)
	return nil
}

// watchInbox delivers newly terminated SDS of one homed user to the
// LMR side.
func (f *IWF) watchInbox(ctx context.Context, id string, c *mcdata.Client) {
	seen := map[string]bool{}
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, m := range c.Inbox() {
				if seen[m.MessageID] {
					continue
				}
				seen[m.MessageID] = true
				f.onSDS(id, m)
			}
		}
	}
}

func (f *IWF) sds(ev mciwf.Event) (*mcdata.SentMessage, error) {
	if len(f.mcd) == 0 {
		return nil, errors.New("SDS interworking not deployed (-iwf-mcdata-server empty)")
	}
	u, _ := f.m.UserByLMR(ev.LMRUser)
	c := f.mcd[u.MCDataID]
	req := mcdata.SendRequest{Text: ev.Text, Disposition: "delivery"}
	if ev.LMRGroup != "" {
		g, err := f.m.GroupByLMR(ev.LMRGroup)
		if err != nil {
			return nil, err
		}
		req.To, req.Group = g.MCGroupID, true
	} else {
		// one-to-one: the target is an LMR user's MC ID or an MC user's ID
		if t, err := f.m.UserByLMR(ev.LMRTarget); err == nil {
			req.To = t.MCDataID
		} else {
			req.To = ev.LMRTarget
		}
	}
	sent, err := c.Send(req)
	if err != nil {
		return nil, err
	}
	f.count("sds_originated")
	return sent, nil
}

// onSDS delivers a terminated SDS (the MCData server routed it to a
// homed user's contact) to the LMR side (TS 23.283 10.8.6 / 10.8.8).
func (f *IWF) onSDS(to string, in mcdata.InboxMessage) {
	u, err := f.m.UserByMC(to)
	if err != nil {
		return
	}
	target, group := u.LMRID, false
	if in.Group != "" {
		if g, err := f.m.GroupByMC(in.Group); err == nil {
			target, group = g.LMRID, true
		}
	}
	if err := f.side.SDS(context.Background(), target, group, in.Text); err != nil {
		f.count("sds_to_lmr_failed")
		f.log.Printf("IWF-2 SDS to LMR %s: %v", target, err)
		return
	}
	f.count("sds_to_lmr")
}

func (f *IWF) count(k string) {
	f.mu.Lock()
	f.stats[k]++
	f.mu.Unlock()
}

func (f *IWF) snapshot() map[string]any {
	f.mu.Lock()
	stats := map[string]int{}
	for k, v := range f.stats {
		stats[k] = v
	}
	f.mu.Unlock()
	out := map[string]any{"service": f.o.ServiceName, "profile": "MMT-TS23283-R19-IWF-1", "system": string(f.m.System), "iwf_id": f.m.IWFID, "homed_users": f.m.HomedIDs(), "groups": len(f.m.Groups),
		"lmr_side": f.side.Status(), "sessions": f.state.Snapshot(), "counts": stats,
		"claims": map[string]any{
			"iwf-1":       "TS 29.379: participating role for homed users — prearranged group call origination (10.1.3.1.1), private call (11.1.2.1.1 / 11.2.1.1), emergency notification MESSAGE (12.1.1), SDP offer 6.6.2.1.1.1, INVITE headers 6.6.2.1.2, BYE 6.6.2.1.3, terminating INVITE answer for MC-originated group calls (6.6.2.2), warning texts 4.2.2",
			"iwf-2":       "TS 29.582: SDS origination and termination for homed users (5.2.1, 9.2.2.2.1) via the shared mcdata client",
			"not-claimed": "floor control interworking detail (TS 29.380 held only as .doc), transcoding (10.7), encrypted speech (10.9), LMR security transport (10.12), group regroup (10.2.2), late entry (10.3.3.7), chat group (10.3.5), location (10.11)",
		}}
	if len(f.mcd) == 0 {
		out["iwf_2"] = "not deployed"
	} else {
		reg := 0
		for _, c := range f.mcd {
			if c.Registered() {
				reg++
			}
		}
		out["iwf_2"] = map[string]any{"clients": len(f.mcd), "registered": reg}
	}
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
