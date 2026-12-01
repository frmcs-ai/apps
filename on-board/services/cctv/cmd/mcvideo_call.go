// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// mcvideo_call.go — the on-board CCTV publisher as an MCVideo client
// (3GPP TS 24.281 private call originating procedures, §10.2.2.2.1,
// with the video-push session types of Annex F.1.3) under TS 24.581
// transmission control: the INVITE toward the track-side CCTV (the
// MCVideo server of this plane) carries mcvideo-info, the resource
// list naming the receiver and the §6.2.1 SDP offer with the media
// plane control channel and mc_implicit_request; RTP video starts only
// when the Transmission Granted message (or mc_granted) arrives, with
// the granted Video SSRC, and stops on revoke / end. Configured with
// the -cctv-mcvideo-* flags; without -cctv-mcvideo-server the publisher
// keeps the pre-MCVideo blind RTP path and says so.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"mime/multipart"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mcvideo"
	"github.com/makemytechnology/mmt-mcx/sdp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip/sipua"
)

var (
	mcvServer      = flag.String("cctv-mcvideo-server", "", "host:port of the track-side CCTV MCVideo SIP listener (TS 24.281). Empty = MCVideo not deployed: blind RTP to -cctv-rtp-dest-port.")
	mcvPSI         = flag.String("cctv-mcvideo-psi", "", "Public service identity of the MCVideo server, the INVITE Request-URI (TS 24.281 §10.2.2.2.1 item 1)")
	mcvID          = flag.String("cctv-mcvideo-id", "", "This train's MCVideo ID (SIP URI)")
	mcvClientID    = flag.String("cctv-mcvideo-client-id", "", "MCVideo client ID (<mcvideo-client-id>)")
	mcvSIPPort     = flag.Int("cctv-mcvideo-sip-port", 0, "Local UDP port of the SIP user agent")
	mcvTargets     = flag.String("cctv-mcvideo-targets", "", "OB_APP RemoteId to receiver MCVideo ID map, comma-separated remoteId=sip:uri")
	mcvAudio       = flag.String("cctv-mcvideo-audio", "", "Audio component of the offer (TS 24.281 §6.2.1 item 2) as '<pt> <encoding>/<clock>', e.g. '97 AMR-WB/16000'")
	mcvAudioPort   = flag.Int("cctv-mcvideo-audio-port", 0, "Local RTP port offered for the audio component")
	mcvVideoPort   = flag.Int("cctv-mcvideo-video-port", 0, "Local RTP port offered for the video component")
	mcvControlPort = flag.Int("cctv-mcvideo-control-port", 0, "Local RTCP port of the media plane control channel (TS 24.581 §4.3)")
	mcvVideoPT     = flag.Int("cctv-mcvideo-video-pt", 0, "Dynamic RTP payload type of the offered video (96..127)")
	mcvPriority    = flag.Int("cctv-mcvideo-priority", 0, "mc_priority requested in the offer (TS 24.581 §14.2.3); 0 omits it")
	mcvT100        = flag.Duration("cctv-mcvideo-t100", 0, "T100 Transmission Request timer (TS 24.484 <T100-transmission-request>)")
	mcvC100        = flag.Int("cctv-mcvideo-c100", 0, "C100 upper limit of T100 expiries")
	mcvT101        = flag.Duration("cctv-mcvideo-t101", 0, "T101 Transmission End Request timer (TS 24.484 <T101-transmission-end-request>)")
	mcvC101        = flag.Int("cctv-mcvideo-c101", 0, "C101 upper limit of T101 expiries")
)

// timerB is the INVITE client transaction timeout, 64*T1 (RFC 3261 §17.1.1.2).
const timerB = 64 * 500 * time.Millisecond

// sessionTypeForKind maps the operator's stream kind onto the
// TS 24.281 Annex F.1.3 session types: live CCTV to the OCC viewer is
// a one-to-one video push, archive upload a push-to-server.
func sessionTypeForKind(kind string) (string, error) {
	switch kind {
	case "live":
		return mcvideo.SessionOneToOnePush, nil
	case "archive":
		return mcvideo.SessionPushToServer, nil
	}
	return "", fmt.Errorf(`kind must be "live" (one-to-one video push) or "archive" (push-to-server)`)
}

type mcvideoClient struct {
	ua        *sipua.UAC
	server    *net.UDPAddr
	targets   map[obapp.RemoteId]string
	audio     mcvideo.AudioCodec
	timers    mcvideo.Timers
	mu        sync.Mutex
	calls     map[string]*mcvideoCall // camera → call
	stats     map[string]int
	ctrlConn  *net.UDPConn
	byOwnSSRC map[uint32]*mcvideoCall // SSRC assigned to us by the answerer → call
}

type mcvideoCall struct {
	camera      string
	callID      string
	sessionType string
	target      string
	participant *mcvideo.Participant
	ctrlDest    *net.UDPAddr
	videoDest   *net.UDPAddr
	videoPT     int
	pub         *RTPPublisher
	events      []string
	// pending holds control messages that arrived before the 200 OK was
	// processed and the participant existed (TS 24.581 §6.2.4.2.2 item 2).
	pending []mcvideo.Message
	mu      sync.Mutex
}

var mcv *mcvideoClient

// initMCVideoCall validates the -cctv-mcvideo-* flags and binds the SIP
// user agent and the control channel socket.
func initMCVideoCall(ctx context.Context, rt *frmcsapp.Runtime) error {
	if *mcvServer == "" {
		rt.Log.Printf("MCVideo not deployed (-cctv-mcvideo-server empty): CCTV publishes blind RTP without transmission control (GAP-PRO-003 open in this deployment)")
		return nil
	}
	if *mcvPSI == "" || *mcvID == "" || *mcvClientID == "" || *mcvSIPPort <= 0 || *mcvAudioPort <= 0 || *mcvVideoPort <= 0 || *mcvControlPort <= 0 {
		return errors.New("cctv mcvideo: -cctv-mcvideo-psi, -id, -client-id, -sip-port, -audio-port, -video-port and -control-port are required")
	}
	if *mcvVideoPT < 96 || *mcvVideoPT > 127 {
		return errors.New("cctv mcvideo: -cctv-mcvideo-video-pt must be a dynamic payload type 96..127 (RFC 3551 §6)")
	}
	audio, err := parseAudioSpec(*mcvAudio)
	if err != nil {
		return err
	}
	timers := mcvideo.Timers{T100: *mcvT100, C100: *mcvC100, T101: *mcvT101, C101: *mcvC101}
	if timers.T100 <= 0 || timers.C100 <= 0 || timers.T101 <= 0 || timers.C101 <= 0 {
		return errors.New("cctv mcvideo: -cctv-mcvideo-t100/-c100/-t101/-c101 are required (TS 24.581 §11.1.1)")
	}
	srv, err := net.ResolveUDPAddr("udp", *mcvServer)
	if err != nil {
		return fmt.Errorf("cctv mcvideo: -cctv-mcvideo-server: %w", err)
	}
	targets := map[obapp.RemoteId]string{}
	for _, pair := range strings.Split(*mcvTargets, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		eq := strings.Index(pair, "=")
		if eq <= 0 || eq == len(pair)-1 {
			return fmt.Errorf("-cctv-mcvideo-targets entry %q is not remoteId=sip:uri", pair)
		}
		targets[obapp.RemoteId(strings.TrimSpace(pair[:eq]))] = strings.TrimSpace(pair[eq+1:])
	}
	ua, err := sipua.NewUAC(sipua.Config{LocalURI: *mcvID, LocalHost: *localAppIP, LocalPort: *mcvSIPPort, IMSSipPort: srv.Port, UserAgent: "mmt-studio-cctv-mcvideo/1.0"})
	if err != nil {
		return fmt.Errorf("cctv mcvideo: sip ua: %w", err)
	}
	ctrl, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(*localAppIP), Port: *mcvControlPort})
	if err != nil {
		ua.Close()
		return fmt.Errorf("cctv mcvideo: control channel bind: %w", err)
	}
	mcv = &mcvideoClient{ua: ua, server: srv, targets: targets, audio: audio, timers: timers, calls: map[string]*mcvideoCall{}, stats: map[string]int{}, ctrlConn: ctrl, byOwnSSRC: map[uint32]*mcvideoCall{}}
	go mcv.controlLoop(rt)
	go func() { <-ctx.Done(); ua.Close(); _ = ctrl.Close() }()
	rt.Log.Printf("MCVideo client %s -> %s (%d receivers mapped; control channel %s:%d)", *mcvID, *mcvServer, len(targets), *localAppIP, *mcvControlPort)
	return nil
}

func parseAudioSpec(s string) (mcvideo.AudioCodec, error) {
	parts := strings.Fields(s)
	if len(parts) != 2 {
		return mcvideo.AudioCodec{}, errors.New("cctv mcvideo: -cctv-mcvideo-audio must be '<pt> <encoding>/<clock>'")
	}
	pt, err := strconv.Atoi(parts[0])
	if err != nil {
		return mcvideo.AudioCodec{}, fmt.Errorf("cctv mcvideo: audio payload type %q", parts[0])
	}
	enc, clock, ok := strings.Cut(parts[1], "/")
	if !ok {
		return mcvideo.AudioCodec{}, errors.New("cctv mcvideo: -cctv-mcvideo-audio encoding must be '<encoding>/<clock>'")
	}
	rate, err := strconv.Atoi(clock)
	if err != nil || rate <= 0 {
		return mcvideo.AudioCodec{}, fmt.Errorf("cctv mcvideo: audio clock rate %q", clock)
	}
	return mcvideo.AudioCodec{PayloadType: pt, Encoding: enc, ClockRate: rate}, nil
}

func (c *mcvideoClient) count(k string) {
	c.mu.Lock()
	c.stats[k]++
	c.mu.Unlock()
}

// controlLoop receives the server's transmission control messages and
// feeds the matching participant.
func (c *mcvideoClient) controlLoop(rt *frmcsapp.Runtime) {
	buf := make([]byte, 2048)
	for {
		n, _, err := c.ctrlConn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		m, err := mcvideo.Parse(buf[:n])
		if err != nil {
			c.count("control_unparsed")
			continue
		}
		// The server sends with the SSRC we assigned in the offer (our
		// mc_transmission_ssrc); look the call up by it.
		c.mu.Lock()
		call := c.byOwnSSRC[m.SSRC]
		c.mu.Unlock()
		if call == nil {
			c.count("control_unknown_session")
			continue
		}
		call.note("rx " + m.String())
		c.count("control_rx")
		call.mu.Lock()
		p := call.participant
		if p == nil {
			call.pending = append(call.pending, m)
		}
		call.mu.Unlock()
		if p != nil {
			p.Receive(m)
		}
	}
}

func (call *mcvideoCall) note(s string) {
	call.mu.Lock()
	call.events = append(call.events, s)
	if len(call.events) > 32 {
		call.events = call.events[len(call.events)-32:]
	}
	call.mu.Unlock()
}

// notifier bridges the participant's user notifications to the RTP
// publisher: media flows only while permission is held.
type notifier struct {
	c    *mcvideoClient
	call *mcvideoCall
	rt   *frmcsapp.Runtime
	src  func() (*RTPPublisher, error)
}

func (n *notifier) Granted(videoSSRC uint32, duration uint16) {
	n.call.note(fmt.Sprintf("granted ssrc=%08x duration=%ds", videoSSRC, duration))
	n.c.count("granted")
	pub, err := n.src()
	if err != nil {
		n.rt.Log.Printf("cctv mcvideo: camera=%s granted but source failed: %v", n.call.camera, err)
		return
	}
	n.call.mu.Lock()
	n.call.pub = pub
	n.call.mu.Unlock()
	pub.Start()
	n.rt.Log.Printf("cctv mcvideo: camera=%s transmission granted, RTP ssrc=%08x -> %s", n.call.camera, videoSSRC, n.call.videoDest)
}
func (n *notifier) Rejected(cause uint16, phrase string) {
	n.call.note(fmt.Sprintf("rejected cause=%d %q", cause, phrase))
	n.c.count("rejected")
}
func (n *notifier) Revoked(cause uint16) {
	n.call.note(fmt.Sprintf("revoked cause=%d", cause))
	n.c.count("revoked")
	n.call.stopMedia()
}
func (n *notifier) Ended() {
	n.call.note("ended")
	n.c.count("ended")
	n.call.stopMedia()
}
func (n *notifier) RequestTimeout() {
	n.call.note("request timeout")
	n.c.count("request_timeout")
}

func (call *mcvideoCall) stopMedia() {
	call.mu.Lock()
	pub := call.pub
	call.pub = nil
	call.mu.Unlock()
	if pub != nil {
		pub.Stop()
	}
}

// start runs the originating procedure for one camera once the FRMCS
// session is up: INVITE, wait for the final response, negotiate the
// control channel, then let transmission control gate the RTP.
func (c *mcvideoClient) start(rt *frmcsapp.Runtime, st stream, dest net.IP) error {
	target, ok := c.targets[st.Receiver]
	if !ok {
		return fmt.Errorf("no MCVideo ID mapped for receiver %s (-cctv-mcvideo-targets)", st.Receiver)
	}
	sessionType, err := sessionTypeForKind(st.Kind)
	if err != nil {
		return err
	}
	ownCtrlSSRC, err := randomSSRC()
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	offer := mcvideo.Offer{Origin: sdp.Origin{Username: mcdata.UserPart(*mcvID), SessionID: strconv.FormatInt(now, 10), SessionVer: strconv.FormatInt(now, 10), NetType: "IN", AddrType: "IP4", UnicastAddr: *localAppIP},
		IP: *localAppIP, AudioPort: *mcvAudioPort, Audio: c.audio, VideoPort: *mcvVideoPort,
		Video:       mcvideo.VideoCodec{PayloadType: *mcvVideoPT, Encoding: strings.ToUpper(*rtpCodec)},
		ControlPort: *mcvControlPort, TransmissionSSRC: ownCtrlSSRC, ImplicitRequest: true, Priority: uint8(*mcvPriority)}
	if offer.Video.Encoding == "HEVC" {
		offer.Video.Encoding = "H265"
	}
	if offer.Video.Encoding == "AVC" {
		offer.Video.Encoding = "H264"
	}
	offer.Video.Fmtp = "packetization-mode=1" // RFC 6184 §8.1 non-interleaved, the FU-A mode this publisher emits
	if offer.Video.Encoding == "H265" {
		offer.Video.Fmtp = ""
	}
	sdpBody, err := offer.Build()
	if err != nil {
		return err
	}
	info, err := (&mcvideo.Info{Params: &mcvideo.Params{SessionType: sessionType, RequestURI: mcvideo.URIContent(target), ClientID: mcvideo.StringContent(*mcvClientID)}}).Marshal()
	if err != nil {
		return err
	}
	rl, err := mcdata.MarshalResourceList(target) // §10.2.2.2.1 item 7, RFC 5366
	if err != nil {
		return err
	}
	ct, body, err := multipartBody([][2][]byte{{[]byte(mcdata.MIMEResourceL), rl}, {[]byte(mcvideo.MIMEInfo), info}, {[]byte("application/sdp"), sdpBody}})
	if err != nil {
		return err
	}
	headers := mcvideo.ClientInviteHeaders()
	headers["Answer-Mode"] = []string{mcvideo.AnswerModeAuto} // item 11b i: automatic commencement at the server
	callID, err := c.ua.Invite(sipua.InviteParams{RemoteURI: *mcvPSI, DestIP: c.server.IP, Body: body, ContentType: ct, Headers: headers, ContactParams: mcvideo.ContactFeatureParams(), NoResourcePriority: true})
	if err != nil {
		return err
	}
	call := &mcvideoCall{camera: st.Camera, callID: callID, sessionType: sessionType, target: target, videoPT: *mcvVideoPT}
	c.mu.Lock()
	c.calls[st.Camera] = call
	c.byOwnSSRC[ownCtrlSSRC] = call
	c.mu.Unlock()
	c.count("invites")
	call.note("INVITE " + sessionType + " -> " + target)
	go c.awaitAnswer(rt, call, ownCtrlSSRC)
	return nil
}

// awaitAnswer waits for the final response (Timer B) and, on 200 OK,
// wires the control channel and the participant.
func (c *mcvideoClient) awaitAnswer(rt *frmcsapp.Runtime, call *mcvideoCall, ownCtrlSSRC uint32) {
	deadline := time.Now().Add(timerB)
	for time.Now().Before(deadline) {
		status, reason, ctType, body, ok := c.ua.CallStatus(call.callID)
		if !ok {
			return
		}
		if status >= 300 {
			call.note(fmt.Sprintf("final %d %s", status, reason))
			c.count("invite_refused")
			rt.Log.Printf("cctv mcvideo: camera=%s INVITE refused %d %s", call.camera, status, reason)
			return
		}
		if status >= 200 {
			if !strings.HasPrefix(ctType, "application/sdp") {
				call.note("200 OK without SDP answer")
				c.count("answer_invalid")
				return
			}
			answer, err := mcvideo.ParseSDP([]byte(body))
			if err != nil || !answer.HasControl {
				call.note("SDP answer invalid: " + fmt.Sprint(err))
				c.count("answer_invalid")
				rt.Log.Printf("cctv mcvideo: camera=%s SDP answer: %v (control channel %v)", call.camera, err, answer != nil && answer.HasControl)
				return
			}
			call.videoDest = &net.UDPAddr{IP: net.ParseIP(answer.IP), Port: answer.VideoPort}
			call.ctrlDest = &net.UDPAddr{IP: net.ParseIP(answer.IP), Port: answer.ControlPort}
			// §14.3.9: the answerer's mc_transmission_ssrc is the SSRC we put
			// in the RTCP header of the messages we send it.
			participant, err := mcvideo.NewParticipant(c.timers, answer.TransmissionSSRC, uint8(*mcvPriority), mcvideo.IndicatorNormalCall, func(m mcvideo.Message) {
				b, err := m.MarshalBinary()
				if err != nil {
					return
				}
				call.note("tx " + m.String())
				c.count("control_tx")
				_, _ = c.ctrlConn.WriteToUDP(b, call.ctrlDest)
			}, &notifier{c: c, call: call, rt: rt, src: func() (*RTPPublisher, error) { return c.openPublisher(call) }})
			if err != nil {
				call.note("participant: " + err.Error())
				return
			}
			call.mu.Lock()
			call.participant = participant
			pending := call.pending
			call.pending = nil
			call.mu.Unlock()
			call.note(fmt.Sprintf("200 OK: video -> %s control -> %s own-ssrc=%08x granted-in-answer=%v", call.videoDest, call.ctrlDest, answer.TransmissionSSRC, answer.Granted))
			c.count("answered")
			// §6.2.4.2.2 item 2: messages received before the 200 OK are
			// stored by the participant (still in Start-stop) and acted on
			// once the call is initiated.
			for _, m := range pending {
				participant.Receive(m)
			}
			// §6.2.4.2.2: implicit request → pending; mc_granted → permission.
			participant.CallInitiated(true, answer.Granted, 0)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	call.note("no final response within Timer B")
	c.count("invite_timeout")
}

// openPublisher opens the camera source and the RTP publisher toward
// the answered video port with the granted SSRC.
func (c *mcvideoClient) openPublisher(call *mcvideoCall) (*RTPPublisher, error) {
	if *rtpSource == "" {
		return nil, errors.New("-cctv-source empty")
	}
	src, err := OpenSource(*rtpSource)
	if err != nil {
		return nil, err
	}
	codec := CodecH264
	if strings.EqualFold(*rtpCodec, "h265") || strings.EqualFold(*rtpCodec, "hevc") {
		codec = CodecH265
	}
	cfg := DefaultConfig(codec)
	cfg.MTU = *rtpMTU
	cfg.PayloadType = uint8(call.videoPT)
	ssrc, ok := call.participant.VideoSSRC()
	if !ok {
		_ = src.Close()
		return nil, errors.New("no transmission permission")
	}
	cfg.SSRC = ssrc
	// Media protection: the CCTV group's GMK from the GMS (TS 33.180
	// 7.3, CS-ID 5, MKI = GMK-ID || GUK-ID) when group keying is
	// deployed; else the mounted AES-CM material of the blind path;
	// else clear RTP, recorded in the call's events.
	switch {
	case cctvGMC != nil:
		p, mki, err := groupProtector()
		if err != nil {
			_ = src.Close()
			return nil, err
		}
		cfg.Protector = p
		call.note(fmt.Sprintf("srtp keyed by the group GMK, MKI %x", mki))
	case srtpMaterial != nil:
		if cfg.Protector, err = srtpMaterial.newProtector(); err != nil {
			_ = src.Close()
			return nil, err
		}
	default:
		call.note("clear RTP: no group keying deployed")
	}
	pub, err := NewRTPPublisherWithCodec(call.camera, src, call.videoDest.IP, call.videoDest.Port, cfg)
	if err != nil {
		_ = src.Close()
		return nil, err
	}
	return pub, nil
}

// stop ends the transmission (§6.2.4.5.3) and releases the call with a
// BYE (§10.2.4.1) once the end response arrived or T101 gave up.
func (c *mcvideoClient) stop(rt *frmcsapp.Runtime, camera string) {
	c.mu.Lock()
	call := c.calls[camera]
	delete(c.calls, camera)
	c.mu.Unlock()
	if call == nil {
		return
	}
	call.mu.Lock()
	p := call.participant
	call.mu.Unlock()
	if p != nil {
		if err := p.EndTransmission(*mcvID); err == nil {
			deadline := time.Now().Add(time.Duration(c.timers.C101+1) * c.timers.T101)
			for p.State() == mcvideo.PPendingEnd && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
		}
		p.Release()
	}
	call.stopMedia()
	if err := c.ua.Bye(call.callID); err != nil {
		rt.Log.Printf("cctv mcvideo: camera=%s BYE: %v", camera, err)
	}
	call.note("BYE")
	c.count("byes")
	c.mu.Lock()
	for ssrc, x := range c.byOwnSSRC {
		if x == call {
			delete(c.byOwnSSRC, ssrc)
		}
	}
	c.mu.Unlock()
}

func (c *mcvideoClient) snapshot() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	calls := map[string]any{}
	for cam, call := range c.calls {
		call.mu.Lock()
		e := map[string]any{"call_id": call.callID, "session_type": call.sessionType, "target": call.target, "events": append([]string(nil), call.events...)}
		if call.participant != nil {
			e["participant_state"] = string(call.participant.State())
			if ssrc, ok := call.participant.VideoSSRC(); ok {
				e["video_ssrc"] = fmt.Sprintf("%08x", ssrc)
			}
		}
		if call.pub != nil {
			e["rtp"] = call.pub.Stats()
		}
		call.mu.Unlock()
		calls[cam] = e
	}
	stats := map[string]int{}
	for k, v := range c.stats {
		stats[k] = v
	}
	out := map[string]any{"server": *mcvServer, "mcvideo_id": *mcvID, "calls": calls, "stats": stats}
	for k, v := range c.ua.Snapshot() {
		out[k] = v
	}
	return out
}

func randomSSRC() (uint32, error) {
	ssrc, _, err := randomRTPIdentifiers()
	if err != nil {
		return 0, err
	}
	if ssrc == 0 {
		ssrc = 1
	}
	return ssrc, nil
}

// multipartBody renders parts as multipart/mixed (RFC 2046 §5.1).
func multipartBody(parts [][2][]byte) (string, []byte, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.SetBoundary("mcvideo-invite"); err != nil {
		return "", nil, err
	}
	for _, p := range parts {
		pw, err := w.CreatePart(textproto.MIMEHeader{"Content-Type": {string(p[0])}})
		if err != nil {
			return "", nil, err
		}
		if _, err := pw.Write(p[1]); err != nil {
			return "", nil, err
		}
	}
	if err := w.Close(); err != nil {
		return "", nil, err
	}
	return "multipart/mixed; boundary=mcvideo-invite", buf.Bytes(), nil
}
