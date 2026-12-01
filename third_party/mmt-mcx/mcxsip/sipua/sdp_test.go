// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sipua

import (
	"net"
	"strings"
	"testing"

	"github.com/makemytechnology/mmt-mcx/sdp"
)

// TestBuildInvite_SDPOffer — a MediaPort>0 INVITE carries a parseable
// AMR-WB SDP offer with the caller's media IP/port; MediaPort 0 keeps
// the bodyless delayed-offer INVITE.
func TestBuildInvite_SDPOffer(t *testing.T) {
	cfg := Config{
		LocalURI:  "sip:rec-onboard-01@frmcs.example.com",
		LocalHost: "10.45.0.9", LocalPort: 5060,
		UserAgent: "test",
	}

	// With media: SDP offer present.
	req := buildInvite(cfg, "cid-1", "tag-1", InviteParams{
		RemoteURI: "sip:vas@trackside", DestIP: net.ParseIP("10.0.0.1"),
		Priority: PriorityEmergency, MediaPort: 40000,
	})
	if req.GetHeader("Content-Type") != "application/sdp" {
		t.Fatalf("Content-Type = %q, want application/sdp", req.GetHeader("Content-Type"))
	}
	s, err := sdp.Parse([]byte(req.Body))
	if err != nil {
		t.Fatalf("offer does not parse: %v\n%s", err, req.Body)
	}
	if len(s.Media) != 1 || s.Media[0].Type != "audio" || s.Media[0].Port != 40000 {
		t.Fatalf("media = %+v, want one audio stream on port 40000", s.Media)
	}
	if s.Connection == nil || s.Connection.Address != "10.45.0.9" {
		t.Fatalf("connection = %+v, want c=IN IP4 10.45.0.9", s.Connection)
	}
	var amrwb bool
	for _, rm := range s.Media[0].Rtpmaps() {
		if strings.EqualFold(rm.Encoding, "AMR-WB") && rm.ClockRate == 16000 {
			amrwb = true
		}
	}
	if !amrwb {
		t.Fatalf("offer must advertise AMR-WB/16000 (TS 26.171): %s", req.Body)
	}
	if got := req.GetHeader("Content-Length"); got == "0" || got == "" {
		t.Fatalf("Content-Length = %q, want the offer length", got)
	}

	// Without media: bodyless, Content-Length 0.
	req = buildInvite(cfg, "cid-2", "tag-2", InviteParams{
		RemoteURI: "sip:vas@trackside", DestIP: net.ParseIP("10.0.0.1"),
		Priority: PriorityEmergency,
	})
	if req.Body != "" || req.GetHeader("Content-Length") != "0" {
		t.Fatalf("no-media INVITE must be bodyless, got body %q len %q",
			req.Body, req.GetHeader("Content-Length"))
	}
}

func TestParseAudioAnswer(t *testing.T) {
	offer, err := sdp.Parse(buildAudioOffer("driver", net.ParseIP("10.1.2.3"), 40002, nil))
	if err != nil {
		t.Fatalf("parse offer: %v", err)
	}
	answer := sdp.AnswerFromOffer(offer, sdp.PickPTByCodec("AMR-WB"))
	answer.Connection = &sdp.Connection{NetType: "IN", AddrType: "IP4", Address: "10.9.8.7"}
	answer.Media[0].Connection = nil
	answer.Media[0].Port = 41000

	ip, port, codec := parseAudioAnswer("application/sdp; charset=utf-8", string(sdp.Marshal(answer)))
	if ip != "10.9.8.7" || port != 41000 || codec != "AMR-WB" {
		t.Fatalf("answer = %s:%d %q, want 10.9.8.7:41000 AMR-WB", ip, port, codec)
	}
	if ip, port, codec := parseAudioAnswer("application/json", "{}"); ip != "" || port != 0 || codec != "" {
		t.Fatalf("non-SDP answer unexpectedly parsed: %s:%d %q", ip, port, codec)
	}
}
