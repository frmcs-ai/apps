// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// server.go — the MCVideo server both planes run (railway track-side
// CCTV for on-board video push, public-safety control room for body-worn
// / vehicle video push): it terminates the INVITE of
// 3GPP TS 24.281 §10.2.2.2.1 (session types "one-to-one video push" /
// "push-to-server", Annex F.1.3) with the automatic commencement 200 OK
// of §6.2.3.1.1 and the §6.2.2 SDP answer carrying the TS 24.581 §4.3
// media plane control channel, then runs the transmission control
// interface of TS 24.581 §6.3.5 toward that client: the implicit
// request in the offer (§6.4) is granted with a Transmission Granted
// carrying the Video SSRC the client must use; RTP video is accepted
// only under that SSRC, anything else draws a Transmission Revoked
// (cause #3, §6.3.5.3.8); BYE releases. Configured by the
// -" + cfg.Prefix + "-mcvideo-* flags; -" + cfg.Prefix + "-sip-port 0 leaves the MCVideo server
// off and says so.
package mcvideosrv

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mcvideo"
	"github.com/makemytechnology/mmt-mcx/sdp"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

type videoCall struct {
	callID      string
	caller      string
	sessionType string
	clientIP    net.IP
	ctrlDest    *net.UDPAddr
	assoc       *mcvideo.ServerAssociation
	videoSSRC   uint32 // allocated for the client's video
	answerSSRC  uint32 // SSRC the client uses in its control messages toward us
	startedAt   time.Time
	mu          sync.Mutex
	rtpPackets  int
	rtpBytes    int
	unpermitted int
	events      []string
}

func (v *videoCall) note(s string) {
	v.mu.Lock()
	v.events = append(v.events, s)
	if len(v.events) > 32 {
		v.events = v.events[len(v.events)-32:]
	}
	v.mu.Unlock()
}

type Server struct {
	log      *log.Logger
	tr       *sipstack.SipTransport
	ctrl     *net.UDPConn
	video    *net.UDPConn
	policy   mcvideo.ServerPolicy
	mu       sync.Mutex
	calls    map[string]*videoCall // Call-ID → call
	bySSRC   map[uint32]*videoCall // video SSRC → call
	byAnswer map[uint32]*videoCall // answer SSRC → call
	stats    map[string]int
}

// Start binds the control channel, the video port and the SIP endpoint
// and serves until ctx ends. With Config.Optional and SIPPort 0 the
// server is off: (nil, nil) and a log line saying so.
func Start(ctx context.Context, c *Config, logger *log.Logger) (*Server, error) {
	if c == nil || logger == nil {
		return nil, errors.New("mcvideosrv: a Config and a logger are required")
	}
	cfg = c
	if cfg.SIPPort <= 0 && cfg.Optional {
		logger.Printf("MCVideo server off (-%s-sip-port 0): no transmission control in this deployment", cfg.Prefix)
		return nil, nil
	}
	if cfg.SIPPort <= 0 || cfg.PSI == "" || cfg.VideoPort <= 0 || cfg.AudioPort <= 0 || cfg.ControlPort <= 0 || cfg.SessionExpires <= 0 {
		return nil, fmt.Errorf("mcvideo: -%s-sip-port, the PSI, video-port, audio-port, control-port and session-expires are required", cfg.Prefix)
	}
	if cfg.MaxPriority < 0 || cfg.MaxPriority > 255 || cfg.GrantDuration < 0 || cfg.GrantDuration > 65535 {
		return nil, errors.New("mcvideo: max-priority is 0..255 and grant-duration 0..65535")
	}
	ctrl, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(cfg.LocalIP), Port: cfg.ControlPort})
	if err != nil {
		return nil, fmt.Errorf("mcvideo: control channel bind: %w", err)
	}
	video, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(cfg.LocalIP), Port: cfg.VideoPort})
	if err != nil {
		_ = ctrl.Close()
		return nil, fmt.Errorf("mcvideo: video port bind: %w", err)
	}
	s := &Server{log: logger, ctrl: ctrl, video: video, calls: map[string]*videoCall{}, bySSRC: map[uint32]*videoCall{}, byAnswer: map[uint32]*videoCall{}, stats: map[string]int{},
		policy: mcvideo.ServerPolicy{Duration: uint16(cfg.GrantDuration), MaxPriority: uint8(cfg.MaxPriority), AckRequired: cfg.AckRequired}}
	s.tr = sipstack.NewSipTransport(cfg.SIPHost, cfg.SIPPort, s.handleSIP)
	if err := s.tr.Start(); err != nil {
		_ = ctrl.Close()
		_ = video.Close()
		return nil, fmt.Errorf("mcvideo: SIP transport: %w", err)
	}
	go s.controlLoop()
	go s.videoLoop()
	go func() { <-ctx.Done(); s.tr.Stop(); _ = ctrl.Close(); _ = video.Close() }()
	logger.Printf("MCVideo server %s: SIP %s:%d, video RTP %s:%d, control channel %s:%d", cfg.PSI, cfg.SIPHost, cfg.SIPPort, cfg.LocalIP, cfg.VideoPort, cfg.LocalIP, cfg.ControlPort)
	return s, nil
}

func (s *Server) count(k string) {
	s.mu.Lock()
	s.stats[k]++
	s.mu.Unlock()
}

func (s *Server) handleSIP(msg any, addr *net.UDPAddr) {
	req, ok := msg.(*sipstack.SipRequest)
	if !ok {
		return
	}
	switch req.Method {
	case "INVITE":
		s.handleInvite(req, addr)
	case "ACK":
	case "BYE":
		s.handleBye(req, addr)
	case "OPTIONS", "CANCEL":
		s.respond(req, addr, 200, "OK", nil, "", "")
	default:
		s.respond(req, addr, 405, "Method Not Allowed", nil, "", "")
	}
}

// respond echoes the mandatory headers (RFC 3261 §8.2.6.2); extra
// headers, an SDP body and a Warning text (warn-code 399, RFC 3261
// §20.43) are optional.
func (s *Server) respond(req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason string, extra map[string]string, sdpBody, warning string) {
	resp := &sipstack.SipResponse{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, StatusCode: code, Reason: reason}
	for _, h := range []string{"Via", "From", "To", "Call-ID", "CSeq"} {
		for _, v := range req.GetHeaderValues(h) {
			resp.AddHeader(h, v, false)
		}
	}
	if code >= 200 && !strings.Contains(resp.GetHeader("To"), ";tag=") {
		resp.SetHeader("To", resp.GetHeader("To")+";tag="+sipstack.GenerateTag()) // RFC 3261 §12.1.1
	}
	for k, v := range extra {
		resp.SetHeader(k, v)
	}
	if warning != "" {
		resp.SetHeader("Warning", fmt.Sprintf("399 %s %q", cfg.LocalIP, warning))
	}
	if sdpBody != "" {
		resp.SetHeader("Content-Type", "application/sdp")
		resp.Body = sdpBody
	}
	resp.SetHeader("Content-Length", strconv.Itoa(len(sdpBody)))
	if err := s.tr.SendMessage(resp, addr); err != nil {
		s.log.Printf("mcvideo: respond %d: %v", code, err)
	}
}

// bodies splits the INVITE body into the MIME parts the procedures need.
func bodies(contentType, body string) (info, sdpText, resourceList []byte, err error) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, nil, nil, err
	}
	place := func(ct string, data []byte) {
		switch ct {
		case mcvideo.MIMEInfo:
			info = data
		case "application/sdp":
			sdpText = data
		case mcdata.MIMEResourceL:
			resourceList = data
		}
	}
	if !strings.HasPrefix(mt, "multipart/") {
		place(mt, []byte(body))
		return
	}
	r := multipart.NewReader(strings.NewReader(body), params["boundary"])
	for {
		p, perr := r.NextPart()
		if perr == io.EOF {
			return
		}
		if perr != nil {
			return nil, nil, nil, perr
		}
		pt, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		data, _ := io.ReadAll(io.LimitReader(p, 1<<20))
		place(pt, data)
	}
}

func (s *Server) handleInvite(req *sipstack.SipRequest, addr *net.UDPAddr) {
	callID := req.GetHeader("Call-ID")
	caller := mcdata.ExtractURI(req.GetHeader("From"))
	s.count("invites")
	if !strings.Contains(strings.Join(req.GetHeaderValues("Accept-Contact"), " "), "+"+mcvideo.FeatureTag) {
		s.respond(req, addr, 403, "Forbidden", nil, "", "Accept-Contact lacks the g.3gpp.mcvideo media feature tag (TS 24.281 10.2.2.2.1 item 4)")
		s.count("refused")
		return
	}
	infoXML, sdpText, _, err := bodies(req.GetHeader("Content-Type"), req.Body)
	if err != nil || len(infoXML) == 0 || len(sdpText) == 0 {
		s.respond(req, addr, 403, "Forbidden", nil, "", "INVITE must carry application/vnd.3gpp.mcvideo-info+xml and an SDP offer (TS 24.281 10.2.2.2.1 items 9, 11c)")
		s.count("refused")
		return
	}
	info, err := mcvideo.ParseInfo(infoXML)
	if err != nil {
		s.respond(req, addr, 403, "Forbidden", nil, "", err.Error())
		s.count("refused")
		return
	}
	switch info.Params.SessionType {
	case mcvideo.SessionOneToOnePush, mcvideo.SessionPushToServer:
	default:
		s.respond(req, addr, 403, "Forbidden", nil, "", fmt.Sprintf("session-type %q is not a video push this server terminates (TS 24.281 Annex F.1.3)", info.Params.SessionType))
		s.count("refused")
		return
	}
	offer, err := mcvideo.ParseSDP(sdpText)
	if err != nil {
		s.respond(req, addr, 488, "Not Acceptable Here", nil, "", err.Error())
		s.count("refused")
		return
	}
	if !offer.HasControl || !offer.ImplicitRequest {
		s.respond(req, addr, 488, "Not Acceptable Here", nil, "", "CCTV video push requires the media plane control channel with mc_implicit_request (TS 24.581 4.3, 14.2.5; TS 24.281 6.4)")
		s.count("refused")
		return
	}
	clientIP := net.ParseIP(offer.IP)
	if clientIP == nil {
		clientIP = addr.IP
	}
	videoSSRC, answerSSRC, err := s.allocateSSRCs()
	if err != nil {
		s.respond(req, addr, 500, "Server Internal Error", nil, "", err.Error())
		return
	}
	now := time.Now().Unix()
	answer, err := mcvideo.Answer{Origin: sdp.Origin{Username: mcdata.UserPart(cfg.PSI), SessionID: strconv.FormatInt(now, 10), SessionVer: strconv.FormatInt(now, 10), NetType: "IN", AddrType: "IP4", UnicastAddr: cfg.LocalIP},
		IP: cfg.LocalIP, AudioPort: cfg.AudioPort, VideoPort: cfg.VideoPort, ControlPort: cfg.ControlPort, TransmissionSSRC: answerSSRC, Priority: uint8(cfg.MaxPriority)}.Build(offer)
	if err != nil {
		s.respond(req, addr, 488, "Not Acceptable Here", nil, "", err.Error())
		s.count("refused")
		return
	}
	call := &videoCall{callID: callID, caller: caller, sessionType: info.Params.SessionType, clientIP: clientIP, ctrlDest: &net.UDPAddr{IP: clientIP, Port: offer.ControlPort}, videoSSRC: videoSSRC, answerSSRC: answerSSRC, startedAt: time.Now().UTC()}
	// §4.3 / §14.2.7: the offerer's mc_transmission_ssrc is the SSRC we use
	// in the control messages we send to it.
	assoc, err := mcvideo.NewServerAssociation(offer.TransmissionSSRC, caller, videoSSRC, s.policy, func(m mcvideo.Message) {
		b, err := m.MarshalBinary()
		if err != nil {
			return
		}
		call.note("tx " + m.String())
		s.count("control_tx")
		_, _ = s.ctrl.WriteToUDP(b, call.ctrlDest)
	}, func() { call.note("permitted"); s.count("granted") }, func() { call.note("permission ended"); s.count("ended") })
	if err != nil {
		s.respond(req, addr, 500, "Server Internal Error", nil, "", err.Error())
		return
	}
	call.assoc = assoc
	s.mu.Lock()
	others := false
	for _, c := range s.calls {
		if c.assoc.Permitted() {
			others = true
		}
	}
	s.calls[callID] = call
	s.bySSRC[videoSSRC] = call
	s.byAnswer[answerSSRC] = call
	s.mu.Unlock()
	// §6.2.3.1.1 items 2–5, 7: 200 OK with Require: timer, the feature
	// tags on Contact, Session-Expires refresher=uas and the SDP answer.
	extra := map[string]string{
		"Require":         "timer",
		"Contact":         fmt.Sprintf("<sip:%s@%s:%d>%s", mcdata.UserPart(cfg.PSI), cfg.LocalIP, cfg.SIPPort, mcvideo.ContactFeatureParams()),
		"Session-Expires": fmt.Sprintf("%d;refresher=uas", cfg.SessionExpires),
	}
	s.respond(req, addr, 200, "OK", extra, string(answer), "")
	call.note(fmt.Sprintf("200 OK %s from %s video-ssrc=%08x", info.Params.SessionType, caller, videoSSRC))
	s.log.Printf("mcvideo: call=%s %s from %s, video ssrc %08x, control -> %s", callID, info.Params.SessionType, caller, videoSSRC, call.ctrlDest)
	s.count("answered")
	// §6.3.5.2.2: the implicit request is processed once the 200 OK is sent.
	assoc.SessionInitiated(true, false, others)
}

func (s *Server) allocateSSRCs() (uint32, uint32, error) {
	var out [2]uint32
	for i := range out {
		for tries := 0; tries < 16; tries++ {
			var b [4]byte
			if _, err := rand.Read(b[:]); err != nil {
				return 0, 0, err
			}
			v := binary.BigEndian.Uint32(b[:])
			s.mu.Lock()
			_, dup1 := s.bySSRC[v]
			_, dup2 := s.byAnswer[v]
			s.mu.Unlock()
			if v != 0 && !dup1 && !dup2 && (i == 0 || v != out[0]) {
				out[i] = v
				break
			}
		}
		if out[i] == 0 {
			return 0, 0, errors.New("mcvideo: could not allocate a unique SSRC")
		}
	}
	return out[0], out[1], nil
}

func (s *Server) handleBye(req *sipstack.SipRequest, addr *net.UDPAddr) {
	callID := req.GetHeader("Call-ID")
	s.mu.Lock()
	call := s.calls[callID]
	if call != nil {
		delete(s.calls, callID)
		delete(s.bySSRC, call.videoSSRC)
		delete(s.byAnswer, call.answerSSRC)
	}
	s.mu.Unlock()
	if call == nil {
		s.respond(req, addr, 481, "Call/Transaction Does Not Exist", nil, "", "")
		return
	}
	call.assoc.Release()
	call.note("BYE")
	s.count("byes")
	s.log.Printf("mcvideo: call=%s released after %d RTP packets (%d bytes)", callID, call.rtpPackets, call.rtpBytes)
	s.respond(req, addr, 200, "OK", nil, "", "")
}

// controlLoop routes the clients' transmission control messages by the
// SSRC we assigned them in the answer.
func (s *Server) controlLoop() {
	buf := make([]byte, 2048)
	for {
		n, _, err := s.ctrl.ReadFromUDP(buf)
		if err != nil {
			return
		}
		m, err := mcvideo.Parse(buf[:n])
		if err != nil {
			s.count("control_unparsed")
			continue
		}
		s.mu.Lock()
		call := s.byAnswer[m.SSRC]
		others := false
		for _, c := range s.calls {
			if c != call && c.assoc.Permitted() {
				others = true
			}
		}
		s.mu.Unlock()
		if call == nil {
			s.count("control_unknown_session")
			continue
		}
		call.note("rx " + m.String())
		s.count("control_rx")
		call.assoc.Receive(m, others)
	}
}

// videoLoop counts RTP under the granted SSRC and revokes anything else
// (§6.3.5.3.8). With group keying deployed every packet must first
// authenticate as SRTP under the CCTV group GMK (TS 33.180 7.5.2); a
// packet that does not is dropped before its SSRC is even looked at.
func (s *Server) videoLoop() {
	buf := make([]byte, 65535)
	for {
		n, from, err := s.video.ReadFromUDP(buf)
		if err != nil {
			return
		}
		pkt := buf[:n]
		if gmcRef != nil {
			plain, mki, err := unprotectGroup(pkt)
			if err != nil {
				s.count("srtp_rejected")
				s.noteRejected(from, mki, err)
				continue
			}
			s.count("srtp_authenticated")
			pkt = plain
			n = len(pkt)
		}
		if n < 12 || pkt[0]>>6 != 2 { // RFC 3550 §5.1
			s.count("rtp_malformed")
			continue
		}
		ssrc := binary.BigEndian.Uint32(pkt[8:12])
		s.mu.Lock()
		call := s.bySSRC[ssrc]
		var suspect *videoCall
		if call == nil {
			for _, c := range s.calls {
				if c.clientIP.Equal(from.IP) {
					suspect = c
				}
			}
		}
		s.mu.Unlock()
		switch {
		case call != nil && call.assoc.Permitted():
			call.mu.Lock()
			call.rtpPackets++
			call.rtpBytes += n
			call.mu.Unlock()
			s.count("rtp_accepted")
		case call != nil:
			call.mu.Lock()
			call.unpermitted++
			call.mu.Unlock()
			s.count("rtp_unpermitted")
			call.assoc.MediaFromUnpermitted()
		case suspect != nil:
			suspect.mu.Lock()
			suspect.unpermitted++
			suspect.mu.Unlock()
			s.count("rtp_unpermitted")
			if suspect.assoc.MediaFromUnpermitted() {
				suspect.note(fmt.Sprintf("RTP with unknown ssrc %08x before/without permission", ssrc))
			}
		default:
			s.count("rtp_unknown")
		}
	}
}

// noteRejected records an SRTP rejection on the call the source
// address belongs to, when one exists.
func (s *Server) noteRejected(from *net.UDPAddr, mki string, err error) {
	s.mu.Lock()
	var call *videoCall
	for _, c := range s.calls {
		if c.clientIP.Equal(from.IP) {
			call = c
		}
	}
	s.mu.Unlock()
	if call != nil {
		call.note(fmt.Sprintf("srtp rejected (mki %s): %v", mki, err))
	}
}

// Snapshot is the /status view.
func (s *Server) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	calls := map[string]any{}
	for id, c := range s.calls {
		c.mu.Lock()
		calls[id] = map[string]any{"caller": c.caller, "session_type": c.sessionType, "state": string(c.assoc.State()), "video_ssrc": fmt.Sprintf("%08x", c.videoSSRC),
			"rtp_packets": c.rtpPackets, "rtp_bytes": c.rtpBytes, "unpermitted": c.unpermitted, "events": append([]string(nil), c.events...), "started_at": c.startedAt.Format(time.RFC3339)}
		c.mu.Unlock()
	}
	stats := map[string]int{}
	for k, v := range s.stats {
		stats[k] = v
	}
	return map[string]any{"psi": cfg.PSI, "calls": calls, "stats": stats, "gmc": GMCSnapshot()}
}
