// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdp

import (
	"bytes"
	"strings"
	"testing"
)

// Canonical MCPTT-flavoured offer (audio Opus + PCMA + DTMF) used by
// several tests. Mirrors a 3GPP TS 24.379 §A.1 illustrative offer.
const mcpttOffer = `v=0
o=- 1234567890 1 IN IP4 198.51.100.10
s=MCPTT call
c=IN IP4 198.51.100.10
t=0 0
m=audio 49170 RTP/AVP 96 8 101
a=rtpmap:96 opus/48000/2
a=fmtp:96 useinbandfec=1
a=rtpmap:8 PCMA/8000
a=rtpmap:101 telephone-event/8000
a=fmtp:101 0-15
a=sendrecv
a=ptime:20
`

func TestParseMinimal(t *testing.T) {
	in := "v=0\r\no=alice 1 1 IN IP4 10.0.0.1\r\ns=-\r\nc=IN IP4 10.0.0.1\r\nt=0 0\r\nm=audio 49170 RTP/AVP 0\r\n"
	s, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if s.Version != 0 {
		t.Errorf("version = %d", s.Version)
	}
	if s.Origin.Username != "alice" {
		t.Errorf("origin user = %q", s.Origin.Username)
	}
	if s.Connection == nil || s.Connection.Address != "10.0.0.1" {
		t.Errorf("session c= wrong: %+v", s.Connection)
	}
	if len(s.Media) != 1 || s.Media[0].Type != "audio" || s.Media[0].Port != 49170 {
		t.Errorf("media: %+v", s.Media)
	}
}

func TestParseMcpttOffer(t *testing.T) {
	s, err := Parse([]byte(mcpttOffer))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Media) != 1 {
		t.Fatalf("media count: %d", len(s.Media))
	}
	m := s.Media[0]
	if m.Type != "audio" || m.Port != 49170 || m.Proto != "RTP/AVP" {
		t.Errorf("m= mismatch: %+v", m)
	}
	if got := m.Direction(); got != "sendrecv" {
		t.Errorf("direction = %q", got)
	}
	rmps := m.Rtpmaps()
	if len(rmps) != 3 {
		t.Fatalf("rtpmaps: %+v", rmps)
	}
	if rmps[0].Encoding != "opus" || rmps[0].ClockRate != 48000 || rmps[0].Channels != 2 {
		t.Errorf("opus rtpmap: %+v", rmps[0])
	}
	if rmps[1].PayloadType != 8 || rmps[1].Encoding != "PCMA" {
		t.Errorf("pcma rtpmap: %+v", rmps[1])
	}
	fmtps := m.Fmtps()
	if len(fmtps) != 2 {
		t.Fatalf("fmtps: %+v", fmtps)
	}
	if fmtps[0].Params != "useinbandfec=1" {
		t.Errorf("fmtp 96: %q", fmtps[0].Params)
	}
}

func TestParseMissingMandatory(t *testing.T) {
	cases := []struct{ name, in string }{
		{"missing v", "o=- 1 1 IN IP4 1.2.3.4\r\ns=-\r\nt=0 0\r\n"},
		{"missing s", "v=0\r\no=- 1 1 IN IP4 1.2.3.4\r\nt=0 0\r\n"},
		{"missing t", "v=0\r\no=- 1 1 IN IP4 1.2.3.4\r\ns=-\r\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Parse([]byte(c.in)); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestRoundTrip(t *testing.T) {
	s, err := Parse([]byte(mcpttOffer))
	if err != nil {
		t.Fatal(err)
	}
	out := Marshal(s)
	// Re-parse the output: must be valid and contain the same essentials.
	s2, err := Parse(out)
	if err != nil {
		t.Fatalf("re-parse: %v\nout=%s", err, out)
	}
	if len(s2.Media) != 1 || s2.Media[0].Port != 49170 {
		t.Errorf("round-trip lost media: %+v", s2.Media)
	}
	if len(s2.Media[0].Rtpmaps()) != 3 {
		t.Errorf("round-trip lost rtpmaps: %+v", s2.Media[0].Attributes)
	}
	if !bytes.Contains(out, []byte("a=fmtp:96 useinbandfec=1")) {
		t.Errorf("missing fmtp in output:\n%s", out)
	}
}

func TestAnswerPicksOpus(t *testing.T) {
	offer, err := Parse([]byte(mcpttOffer))
	if err != nil {
		t.Fatal(err)
	}
	ans := AnswerFromOffer(offer, PickPTByCodec("opus"))
	if len(ans.Media) != 1 {
		t.Fatalf("media: %+v", ans.Media)
	}
	m := ans.Media[0]
	if len(m.Formats) != 1 || m.Formats[0] != "96" {
		t.Errorf("answer formats: %+v", m.Formats)
	}
	// Only opus rtpmap should survive.
	rmps := m.Rtpmaps()
	if len(rmps) != 1 || rmps[0].Encoding != "opus" {
		t.Errorf("answer rtpmaps: %+v", rmps)
	}
	// Direction should mirror sendrecv → sendrecv.
	if m.Direction() != "sendrecv" {
		t.Errorf("direction = %q", m.Direction())
	}
	// SessionVer bumped.
	if ans.Origin.SessionVer == offer.Origin.SessionVer {
		t.Errorf("SessionVer not bumped: %q", ans.Origin.SessionVer)
	}
}

func TestAnswerRejectsWhenNoCodecMatch(t *testing.T) {
	offer, err := Parse([]byte(mcpttOffer))
	if err != nil {
		t.Fatal(err)
	}
	ans := AnswerFromOffer(offer, PickPTByCodec("H264"))
	if ans.Media[0].Port != 0 {
		t.Errorf("rejected media should have port 0, got %d", ans.Media[0].Port)
	}
}

func TestAnswerInvertsDirection(t *testing.T) {
	in := strings.Replace(mcpttOffer, "a=sendrecv", "a=sendonly", 1)
	offer, _ := Parse([]byte(in))
	ans := AnswerFromOffer(offer, PickPTByCodec("opus"))
	if got := ans.Media[0].Direction(); got != "recvonly" {
		t.Errorf("direction = %q, want recvonly", got)
	}
}

func TestParseMultipleMedia(t *testing.T) {
	in := `v=0
o=- 1 1 IN IP4 1.2.3.4
s=-
c=IN IP4 1.2.3.4
t=0 0
m=audio 49170 RTP/AVP 0
a=rtpmap:0 PCMU/8000
m=video 51372 RTP/AVP 97
a=rtpmap:97 H264/90000
a=fmtp:97 profile-level-id=42c01e
`
	s, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Media) != 2 {
		t.Fatalf("media count: %d", len(s.Media))
	}
	if s.Media[1].Type != "video" || s.Media[1].Port != 51372 {
		t.Errorf("video media: %+v", s.Media[1])
	}
	vrmps := s.Media[1].Rtpmaps()
	if len(vrmps) != 1 || vrmps[0].Encoding != "H264" || vrmps[0].ClockRate != 90000 {
		t.Errorf("h264 rtpmap: %+v", vrmps)
	}
}

func TestPortCount(t *testing.T) {
	in := "v=0\r\no=- 1 1 IN IP4 1.2.3.4\r\ns=-\r\nt=0 0\r\nm=video 49170/2 RTP/AVP 97\r\n"
	s, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if s.Media[0].Port != 49170 || s.Media[0].PortCount != 2 {
		t.Errorf("port/count: %+v", s.Media[0])
	}
	out := Marshal(s)
	if !bytes.Contains(out, []byte("m=video 49170/2 RTP/AVP 97")) {
		t.Errorf("emitted port/count: %s", out)
	}
}

func TestUnknownLinesTolerated(t *testing.T) {
	in := "v=0\r\no=- 1 1 IN IP4 1.2.3.4\r\ns=-\r\nx=ignored\r\nt=0 0\r\nq=also-ignored\r\n"
	if _, err := Parse([]byte(in)); err != nil {
		t.Fatal(err)
	}
}

func TestAttributeFlagVsKv(t *testing.T) {
	in := "v=0\r\no=- 1 1 IN IP4 1.2.3.4\r\ns=-\r\nt=0 0\r\na=rtcp-mux\r\na=tool:gst\r\n"
	s, _ := Parse([]byte(in))
	if len(s.Attributes) != 2 {
		t.Fatalf("attrs: %+v", s.Attributes)
	}
	if s.Attributes[0].Key != "rtcp-mux" || s.Attributes[0].Value != "" {
		t.Errorf("flag attr: %+v", s.Attributes[0])
	}
	if s.Attributes[1].Key != "tool" || s.Attributes[1].Value != "gst" {
		t.Errorf("kv attr: %+v", s.Attributes[1])
	}
}
