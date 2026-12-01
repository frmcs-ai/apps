// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import (
	"strings"
	"testing"

	"github.com/makemytechnology/mmt-mcx/sdp"
)

var testOrigin = sdp.Origin{Username: "-", SessionID: "1", SessionVer: "1", NetType: "IN", AddrType: "IP4", UnicastAddr: "192.0.2.1"}

// TestOffer_Build_MatchesRFC4103Example pins the offer against RFC
// 4103 §7.2's own worked example (2 redundant generations).
func TestOffer_Build_MatchesRFC4103Example(t *testing.T) {
	o := Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 11000, PayloadTypeT140: 98, PayloadTypeRED: 100, Generations: 2}
	body, err := o.Build()
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{
		"m=text 11000 RTP/AVP 98 100\r\n",
		"a=rtpmap:98 t140/1000\r\n",
		"a=rtpmap:100 red/1000\r\n",
		"a=fmtp:100 98/98/98\r\n",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("offer SDP missing %q; full SDP:\n%s", want, s)
		}
	}
}

// TestOffer_Build_WithoutRedundancy pins RFC 4103 §7.2's "without
// redundancy" form.
func TestOffer_Build_WithoutRedundancy(t *testing.T) {
	o := Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 11000, PayloadTypeT140: 98}
	body, err := o.Build()
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, "m=text 11000 RTP/AVP 98\r\n") || !strings.Contains(s, "a=rtpmap:98 t140/1000\r\n") {
		t.Fatalf("full SDP:\n%s", s)
	}
	if strings.Contains(s, "red") {
		t.Fatalf("offer without a red payload type must not mention red; full SDP:\n%s", s)
	}
}

// TestOfferAnswer_RoundTripWithRedundancy exercises the full
// offer → parse → answer → parse cycle with redundancy accepted.
func TestOfferAnswer_RoundTripWithRedundancy(t *testing.T) {
	o := Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 11000, PayloadTypeT140: 98, PayloadTypeRED: 100, Generations: 2}
	offerBody, err := o.Build()
	if err != nil {
		t.Fatal(err)
	}
	offer, err := ParseSDP(offerBody)
	if err != nil {
		t.Fatal(err)
	}
	if offer.T140.PayloadType != 98 || offer.RED == nil || offer.RED.PayloadType != 100 || offer.REDGenerations != 2 {
		t.Fatalf("parsed offer = %+v", offer)
	}
	a := Answer{Origin: testOrigin, IP: "192.0.2.2", Port: 12000, UseRED: true}
	answerBody, err := a.Build(offer)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := ParseSDP(answerBody)
	if err != nil {
		t.Fatal(err)
	}
	if answer.T140.PayloadType != 98 || answer.RED == nil || answer.RED.PayloadType != 100 || answer.REDGenerations != 2 {
		t.Fatalf("parsed answer = %+v", answer)
	}
	if answer.Port != 12000 || answer.IP != "192.0.2.2" {
		t.Fatalf("answer connection = %+v", answer)
	}
}

// TestOfferAnswer_AnswerMayDeclineRedundancy proves RFC 3264 §6.1's
// "subset of the offer" rule: the answer may accept text/t140 alone
// even though the offer proposed redundancy.
func TestOfferAnswer_AnswerMayDeclineRedundancy(t *testing.T) {
	o := Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 11000, PayloadTypeT140: 98, PayloadTypeRED: 100, Generations: 2}
	offerBody, _ := o.Build()
	offer, err := ParseSDP(offerBody)
	if err != nil {
		t.Fatal(err)
	}
	a := Answer{Origin: testOrigin, IP: "192.0.2.2", Port: 12000, UseRED: false}
	answerBody, err := a.Build(offer)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := ParseSDP(answerBody)
	if err != nil {
		t.Fatal(err)
	}
	if answer.RED != nil {
		t.Fatalf("answer declined redundancy but parsed one: %+v", answer)
	}
}

// TestAnswer_UseREDWithoutOfferedRED proves the answer cannot invent
// redundancy the offer never proposed.
func TestAnswer_UseREDWithoutOfferedRED(t *testing.T) {
	o := Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 11000, PayloadTypeT140: 98}
	offerBody, _ := o.Build()
	offer, err := ParseSDP(offerBody)
	if err != nil {
		t.Fatal(err)
	}
	a := Answer{Origin: testOrigin, IP: "192.0.2.2", Port: 12000, UseRED: true}
	if _, err := a.Build(offer); err == nil || !strings.Contains(err.Error(), "did not offer red") {
		t.Fatalf("err = %v, want a did-not-offer-red error", err)
	}
}

// TestParseSDP_RejectsMismatchedFmtp proves a red fmtp naming a
// different payload type than the negotiated text/t140 is refused.
func TestParseSDP_RejectsMismatchedFmtp(t *testing.T) {
	body := "v=0\r\n" +
		"o=- 1 1 IN IP4 192.0.2.1\r\n" +
		"s=-\r\n" +
		"c=IN IP4 192.0.2.1\r\n" +
		"t=0 0\r\n" +
		"m=text 11000 RTP/AVP 98 100\r\n" +
		"a=rtpmap:98 t140/1000\r\n" +
		"a=rtpmap:100 red/1000\r\n" +
		"a=fmtp:100 98/99/98\r\n" // 99 does not match the t140 PT
	if _, err := ParseSDP([]byte(body)); err == nil || !strings.Contains(err.Error(), "must list the negotiated") {
		t.Fatalf("err = %v, want a mismatched-fmtp error", err)
	}
}

// TestParseSDP_RejectsRedWithoutFmtp proves a red rtpmap with no fmtp
// at all is refused rather than treated as zero redundancy.
func TestParseSDP_RejectsRedWithoutFmtp(t *testing.T) {
	body := "v=0\r\n" +
		"o=- 1 1 IN IP4 192.0.2.1\r\n" +
		"s=-\r\n" +
		"c=IN IP4 192.0.2.1\r\n" +
		"t=0 0\r\n" +
		"m=text 11000 RTP/AVP 98 100\r\n" +
		"a=rtpmap:98 t140/1000\r\n" +
		"a=rtpmap:100 red/1000\r\n"
	if _, err := ParseSDP([]byte(body)); err == nil || !strings.Contains(err.Error(), "no a=fmtp") {
		t.Fatalf("err = %v, want a no-fmtp error", err)
	}
}

// TestParseSDP_RejectsMissingTextSection proves an SDP with no m=text
// section is refused.
func TestParseSDP_RejectsMissingTextSection(t *testing.T) {
	body := "v=0\r\n" +
		"o=- 1 1 IN IP4 192.0.2.1\r\n" +
		"s=-\r\n" +
		"c=IN IP4 192.0.2.1\r\n" +
		"t=0 0\r\n" +
		"m=audio 20000 RTP/AVP 0\r\n" +
		"a=rtpmap:0 PCMU/8000\r\n"
	if _, err := ParseSDP([]byte(body)); err == nil || !strings.Contains(err.Error(), "no m=text") {
		t.Fatalf("err = %v, want a no-m=text error", err)
	}
}

// TestOffer_Build_Validation proves every misconfiguration is refused
// explicitly.
func TestOffer_Build_Validation(t *testing.T) {
	cases := []struct {
		name string
		o    Offer
		want string
	}{
		{"missing IP", Offer{Origin: testOrigin, Port: 1, PayloadTypeT140: 98}, "IP and a port"},
		{"t140 not dynamic", Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 1, PayloadTypeT140: 10}, "not dynamic"},
		{"red not dynamic", Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 1, PayloadTypeT140: 98, PayloadTypeRED: 10, Generations: 1}, "not dynamic"},
		{"red equals t140", Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 1, PayloadTypeT140: 98, PayloadTypeRED: 98, Generations: 1}, "must differ"},
		{"generations without red", Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 1, PayloadTypeT140: 98, Generations: 2}, "no red payload type is offered"},
		{"red without generations", Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 1, PayloadTypeT140: 98, PayloadTypeRED: 100, Generations: 0}, "at least 1 redundant generation"},
		{"bad direction", Offer{Origin: testOrigin, IP: "192.0.2.1", Port: 1, PayloadTypeT140: 98, Direction: "bogus"}, "sendonly/recvonly/inactive"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := c.o.Build(); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want containing %q", err, c.want)
			}
		})
	}
}
