// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"strings"
	"testing"

	"github.com/makemytechnology/mmt-mcx/sdp"
)

const testOffer = "v=0\r\n" +
	"o=driver4711 0 0 IN IP4 10.45.0.9\r\n" +
	"s=FRMCS MCPTT\r\n" +
	"c=IN IP4 10.45.0.9\r\n" +
	"t=0 0\r\n" +
	"m=audio 40000 RTP/AVP 97 100\r\n" +
	"a=rtpmap:97 AMR-WB/16000\r\n" +
	"a=fmtp:97 octet-align=1\r\n" +
	"a=rtpmap:100 telephone-event/16000\r\n" +
	"a=sendrecv\r\n"

const testFloorOffer = testOffer +
	"m=application 20032 udp MCPTT\r\n" +
	"a=fmtp:MCPTT mc_queueing;mc_priority=5;mc_granted;mc_floor_ssrc=12345678\r\n"

func TestParseOffer(t *testing.T) {
	m, ok := parseOffer("application/sdp", testOffer)
	if !ok || m.ip != "10.45.0.9" || m.rtpPort != 40000 {
		t.Fatalf("parseOffer = %+v ok=%v, want ip 10.45.0.9 port 40000", m, ok)
	}
	if _, ok := parseOffer("application/sdp", ""); ok {
		t.Fatal("bodyless INVITE must yield no offer")
	}
	if _, ok := parseOffer("text/plain", testOffer); ok {
		t.Fatal("non-SDP Content-Type must yield no offer")
	}
	noAudio := "v=0\r\no=x 0 0 IN IP4 10.0.0.1\r\ns=-\r\nc=IN IP4 10.0.0.1\r\nt=0 0\r\n" +
		"m=video 50000 RTP/AVP 96\r\n"
	if _, ok := parseOffer("application/sdp", noAudio); ok {
		t.Fatal("video-only offer must yield no supported endpoint")
	}
}

func TestBuildAnswer(t *testing.T) {
	ans := buildAnswer(testOffer, "172.30.0.5", 41000)
	if ans == "" {
		t.Fatal("expected an SDP answer for an AMR-WB offer")
	}
	session, err := sdp.Parse([]byte(ans))
	if err != nil {
		t.Fatalf("answer does not parse: %v\n%s", err, ans)
	}
	if session.Connection == nil || session.Connection.Address != "172.30.0.5" {
		t.Fatalf("answer c= = %+v", session.Connection)
	}
	if len(session.Media) != 1 || session.Media[0].Port != 41000 {
		t.Fatalf("answer media = %+v", session.Media)
	}
	if len(session.Media[0].Formats) != 1 || session.Media[0].Formats[0] != "97" {
		t.Fatalf("answer formats = %v", session.Media[0].Formats)
	}
	var amrwb bool
	for _, rm := range session.Media[0].Rtpmaps() {
		if strings.EqualFold(rm.Encoding, "AMR-WB") {
			amrwb = true
		}
	}
	if !amrwb {
		t.Fatalf("answer must keep AMR-WB: %s", ans)
	}

	opusOnly := "v=0\r\no=x 0 0 IN IP4 10.0.0.1\r\ns=-\r\nc=IN IP4 10.0.0.1\r\nt=0 0\r\n" +
		"m=audio 40000 RTP/AVP 111\r\na=rtpmap:111 opus/48000/2\r\n"
	if got := buildAnswer(opusOnly, "172.30.0.5", 41000); got != "" {
		t.Fatalf("opus-only offer must yield no answer, got %q", got)
	}
}

func TestFloorControlNegotiation(t *testing.T) {
	m, ok := parseOffer("application/sdp", testFloorOffer)
	if !ok {
		t.Fatal("combined audio/floor offer was not accepted")
	}
	if m.floorIP != "10.45.0.9" || m.floorPort != 20032 || m.floorSSRC != 12345678 ||
		!m.floorQueueing || m.floorPriority != 5 {
		t.Fatalf("floor offer = %+v", m)
	}
	ans := buildAnswerWithFloor(testFloorOffer, "172.30.0.5", 41000, 41001, 87654321)
	session, err := sdp.Parse([]byte(ans))
	if err != nil {
		t.Fatalf("answer does not parse: %v\n%s", err, ans)
	}
	if len(session.Media) != 2 {
		t.Fatalf("media count=%d, want 2", len(session.Media))
	}
	floorMedia := session.Media[1]
	if floorMedia.Type != "application" || floorMedia.Port != 41001 ||
		!strings.EqualFold(floorMedia.Proto, "udp") || !containsFold(floorMedia.Formats, "MCPTT") {
		t.Fatalf("floor answer media=%+v", floorMedia)
	}
	found := false
	for _, attr := range floorMedia.Attributes {
		if attr.Key == "fmtp" && strings.Contains(attr.Value, "mc_floor_ssrc=87654321") &&
			strings.Contains(attr.Value, "mc_queueing") {
			found = true
		}
	}
	if !found {
		t.Fatalf("floor fmtp missing from answer: %s", ans)
	}
}
