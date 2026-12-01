// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcvideo

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/sdp"
)

type events struct {
	mu   sync.Mutex
	log  []string
	sent []Message
}

func (e *events) add(s string) { e.mu.Lock(); e.log = append(e.log, s); e.mu.Unlock() }
func (e *events) Granted(ssrc uint32, d uint16) {
	e.add("granted")
}
func (e *events) Rejected(c uint16, phrase string) { e.add("rejected") }
func (e *events) Revoked(c uint16)                 { e.add("revoked") }
func (e *events) Ended()                           { e.add("ended") }
func (e *events) RequestTimeout()                  { e.add("timeout") }
func (e *events) send(m Message)                   { e.mu.Lock(); e.sent = append(e.sent, m); e.mu.Unlock() }
func (e *events) last() Message {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sent[len(e.sent)-1]
}
func (e *events) count() int { e.mu.Lock(); defer e.mu.Unlock(); return len(e.sent) }
func (e *events) events() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Join(e.log, ",")
}

var timers = Timers{T100: 30 * time.Millisecond, C100: 3, T101: 30 * time.Millisecond, C101: 2}

// wire connects a participant and a server association through the
// codec so every message crosses MarshalBinary/Parse.
func wire(t *testing.T, policy ServerPolicy) (*Participant, *ServerAssociation, *events, *events) {
	t.Helper()
	ce, se := &events{}, &events{}
	var p *Participant
	var s *ServerAssociation
	var err error
	s, err = NewServerAssociation(0x5EDCBA98, "sip:cab-0042@frmcs", 0x0BADF00D, policy, func(m Message) {
		se.send(m)
		b, _ := m.MarshalBinary()
		pm, _ := Parse(b)
		p.Receive(pm)
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err = NewParticipant(timers, 0x0C1E5A5A, 4, IndicatorNormalCall, func(m Message) {
		ce.send(m)
		b, _ := m.MarshalBinary()
		sm, _ := Parse(b)
		s.Receive(sm, false)
	}, ce)
	if err != nil {
		t.Fatal(err)
	}
	return p, s, ce, se
}

// TestImplicitRequest_GrantedByMessage — the INVITE carried
// mc_implicit_request, the 200 OK did not carry mc_granted: the server
// sends Transmission Granted (§6.3.5.2.2 item 3a), the participant
// stores the video SSRC and enters 'U: has permission to transmit'
// (§6.2.4.4.6), then ends the transmission with the end request /
// response exchange (§6.2.4.5.3, §6.3.5.5.3a).
func TestImplicitRequest_GrantedByMessage(t *testing.T) {
	p, s, ce, se := wire(t, ServerPolicy{Duration: 60, MaxPriority: 10, AckRequired: true})
	p.CallInitiated(true, false, 0)
	if p.State() != PPendingRequest {
		t.Fatalf("state %s", p.State())
	}
	s.SessionInitiated(true, false, false)
	if !s.Permitted() || p.State() != PHasPermission {
		t.Fatalf("server %s participant %s", s.State(), p.State())
	}
	if ssrc, ok := p.VideoSSRC(); !ok || ssrc != 0x0BADF00D {
		t.Fatalf("video ssrc %x %v", ssrc, ok)
	}
	// The Granted asked for an ack: the participant answered with a Transmission control ack.
	if ce.count() != 1 || ce.last().Subtype != TransmissionControlAck || ce.last().Name != NameBoth {
		t.Fatalf("expected one ack, sent %+v", ce.sent)
	}
	if err := p.EndTransmission("sip:cab-0042@frmcs"); err != nil {
		t.Fatal(err)
	}
	if p.State() != PNoPermission || s.State() != SNotPermittedIdle {
		t.Fatalf("after end: participant %s server %s", p.State(), s.State())
	}
	if !strings.Contains(ce.events(), "granted") || !strings.HasSuffix(ce.events(), "ended") {
		t.Fatalf("events %s", ce.events())
	}
	if se.last().Subtype != TransmissionIdle {
		t.Fatalf("server's last message %s", se.last())
	}
}

// TestImplicitRequest_GrantedInAnswer — mc_granted in the SDP answer
// (§14.3.4): no Transmission Granted message crosses the wire.
func TestImplicitRequest_GrantedInAnswer(t *testing.T) {
	p, s, _, se := wire(t, ServerPolicy{MaxPriority: 10})
	p.CallInitiated(true, true, 0x0BADF00D)
	s.SessionInitiated(true, true, false)
	if p.State() != PHasPermission || !s.Permitted() || se.count() != 0 {
		t.Fatalf("participant %s server %s sent %d", p.State(), s.State(), se.count())
	}
}

// TestExplicitRequest_RejectedThenGranted — terminating side starts
// without permission (§6.2.4.2.3); a Transmission Request while another
// client transmits is rejected with cause #1 (§6.3.5.4.4); a later
// request is granted with the priority capped at the negotiated maximum.
func TestExplicitRequest_RejectedThenGranted(t *testing.T) {
	ce, se := &events{}, &events{}
	var p *Participant
	var s *ServerAssociation
	others := true
	s, _ = NewServerAssociation(1, "sip:occ@frmcs", 77, ServerPolicy{MaxPriority: 3}, func(m Message) {
		se.send(m)
		p.Receive(m)
	}, nil, nil)
	p, _ = NewParticipant(timers, 2, 9, IndicatorNormalCall, func(m Message) { ce.send(m); s.Receive(m, others) }, ce)
	p.CallEstablishedTerminating()
	s.SessionInitiated(false, false, true)
	if s.State() != SNotPermittedTaken || p.State() != PNoPermission {
		t.Fatalf("server %s participant %s", s.State(), p.State())
	}
	if err := p.RequestTransmission(); err != nil {
		t.Fatal(err)
	}
	c, _, _ := se.last().RejectCause()
	if se.last().Subtype != TransmissionRejected || c != RejectTransmissionLimitReached || p.State() != PNoPermission {
		t.Fatalf("reject: %s cause %d participant %s", se.last(), c, p.State())
	}
	others = false
	if err := p.RequestTransmission(); err != nil {
		t.Fatal(err)
	}
	if se.last().Subtype != TransmissionGranted || !s.Permitted() || p.State() != PHasPermission {
		t.Fatalf("grant: %s server %s participant %s", se.last(), s.State(), p.State())
	}
	if prio, _ := se.last().Priority(); prio != 3 {
		t.Fatalf("granted priority %d, want the negotiated maximum 3", prio)
	}
}

// TestT100_RetransmitThenTimeout — with no server answer, T100 resends
// the Transmission Request C100 times and then reports a timeout
// (§6.2.4.4.3, §6.2.4.4.4).
func TestT100_RetransmitThenTimeout(t *testing.T) {
	ce := &events{}
	p, _ := NewParticipant(timers, 2, 1, IndicatorNormalCall, func(m Message) { ce.send(m) }, ce)
	p.CallEstablishedTerminating()
	if err := p.RequestTransmission(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for p.State() != PNoPermission && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if p.State() != PNoPermission || ce.count() != timers.C100 || !strings.HasSuffix(ce.events(), "timeout") {
		t.Fatalf("state %s sent %d events %s", p.State(), ce.count(), ce.events())
	}
}

// TestRevokeAndUnpermittedMedia — a server revoke makes the participant
// send a Transmission end request (§6.2.4.5.5 item 4a); RTP from a
// client without permission draws a Transmission Revoked cause #3
// (§6.3.5.3.8).
func TestRevokeAndUnpermittedMedia(t *testing.T) {
	p, s, ce, se := wire(t, ServerPolicy{MaxPriority: 10})
	p.CallInitiated(true, false, 0)
	s.SessionInitiated(true, false, false)
	if err := s.Revoke(RevokeTerminateRTPStream); err != nil {
		t.Fatal(err)
	}
	// The peer is synchronous here, so the end request is answered at
	// once: the participant is back in 'U: has no permission to
	// transmit' with the user told of the revoke before the end.
	if !strings.HasSuffix(ce.events(), "revoked,ended") || ce.last().Subtype != TransmissionEndRequest || p.State() != PNoPermission || s.State() != SNotPermittedIdle {
		t.Fatalf("events %s last %s participant %s server %s", ce.events(), ce.last(), p.State(), s.State())
	}
	// A fresh association that never granted anything sees media.
	s2, _ := NewServerAssociation(1, "sip:x@frmcs", 5, ServerPolicy{}, se.send, nil, nil)
	s2.SessionInitiated(false, false, false)
	if !s2.MediaFromUnpermitted() || se.last().Subtype != TransmissionRevoked || s2.State() != SNotPermittedButSend {
		t.Fatalf("unpermitted media: %s %s", se.last(), s2.State())
	}
	if c, _, _ := se.last().RejectCause(); c != RevokeNoPermission {
		t.Fatalf("cause %d", c)
	}
	if _, err := NewParticipant(Timers{}, 1, 1, 0, func(Message) {}, ce); err == nil {
		t.Fatal("missing timers must be refused")
	}
}

// TestSDP_OfferAnswer pins the §6.2.1 / §6.2.2 layout and the
// TS 24.581 §4.3 control channel line and fmtp round trip.
func TestSDP_OfferAnswer(t *testing.T) {
	o := Offer{Origin: sdp.Origin{Username: "cctv", SessionID: "1", SessionVer: "1", NetType: "IN", AddrType: "IP4", UnicastAddr: "10.0.0.5"}, IP: "10.0.0.5",
		AudioPort: 40000, Audio: AudioCodec{PayloadType: 97, Encoding: "AMR-WB", ClockRate: 16000, Fmtp: "octet-align=1"},
		VideoPort: 40002, Video: VideoCodec{PayloadType: 98, Encoding: "H264", Fmtp: "packetization-mode=1"},
		ControlPort: 40004, TransmissionSSRC: 12345678, ImplicitRequest: true, GrantedAcceptable: true, Priority: 5}
	b, err := o.Build()
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{"m=audio 40000 RTP/AVP 97", "i=" + AudioComponentTitle, "m=video 40002 RTP/AVP 98", "a=rtpmap:98 H264/90000", "i=" + VideoComponentTitle,
		"m=application 40004 udp MCVideo", "a=fmtp:MCVideo mc_implicit_request;mc_granted;mc_priority=5;mc_transmission_ssrc=12345678"} {
		if !strings.Contains(text, want) {
			t.Fatalf("offer lacks %q:\n%s", want, text)
		}
	}
	po, err := ParseSDP(b)
	if err != nil {
		t.Fatal(err)
	}
	if !po.HasControl || !po.ImplicitRequest || !po.GrantedAcceptable || po.TransmissionSSRC != 12345678 || po.Priority != 5 || po.Video.Encoding != "H264" || po.VideoFmtp != "packetization-mode=1" || po.IP != "10.0.0.5" {
		t.Fatalf("parsed offer %+v", po)
	}
	ans := Answer{Origin: o.Origin, IP: "10.0.0.9", AudioPort: 50000, VideoPort: 50002, ControlPort: 50004, TransmissionSSRC: 87654321, Grant: true, Priority: 3}
	ab, err := ans.Build(po)
	if err != nil {
		t.Fatal(err)
	}
	pa, err := ParseSDP(ab)
	if err != nil {
		t.Fatal(err)
	}
	if !pa.Granted || !pa.ImplicitRequest || pa.TransmissionSSRC != 87654321 || pa.Priority != 3 || pa.VideoPort != 50002 || pa.Video.PayloadType != 98 {
		t.Fatalf("parsed answer %+v", pa)
	}
	// Refusals: grant without mc_granted in the offer; control channel without SSRC; unknown codec.
	o2 := o
	o2.GrantedAcceptable = false
	b2, _ := o2.Build()
	po2, _ := ParseSDP(b2)
	if _, err := ans.Build(po2); err == nil {
		t.Fatal("mc_granted without offer permission must be refused")
	}
	if _, err := ParseSDP([]byte(strings.Replace(text, "mc_transmission_ssrc=12345678", "mc_queueing", 1))); err == nil {
		t.Fatal("control channel without mc_transmission_ssrc must be refused")
	}
	o3 := o
	o3.Video.Encoding = "VP8"
	if _, err := o3.Build(); err == nil {
		t.Fatal("non-H264/H265 video must be refused")
	}
}
