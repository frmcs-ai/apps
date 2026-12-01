// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttfloor

import (
	"bytes"
	"testing"

	"github.com/makemytechnology/mmt-mcx/srtp"
)

func testSRTCPContext(t *testing.T) *srtp.SRTCPGCM {
	t.Helper()
	mk := make([]byte, 16)
	ms := make([]byte, 12)
	for i := range mk {
		mk[i] = byte(i + 1)
	}
	for i := range ms {
		ms[i] = byte(i + 100)
	}
	ctx, err := srtp.NewSRTCPGCM(mk, ms, []byte{0x10, 0, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	return ctx
}

// TestMarshalSecure_NotReadableInTheClear proves the sensitive part of
// a floor-control message — here, the functional alias identifying who
// is being granted the floor — never appears in the wire bytes, and
// that the protected packet does not parse as a valid plaintext
// message either.
func TestMarshalSecure_NotReadableInTheClear(t *testing.T) {
	ctx := testSRTCPContext(t)
	secretAlias := "sip:top-secret-talker@rail.example"
	msg := Message{
		Subtype: FloorRequest, SSRC: 0xaabbccdd,
		Fields: []Field{FloorPriorityField(224), StringField(FieldFunctionalAlias, secretAlias)},
	}
	wire, err := msg.MarshalSecure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(wire, []byte(secretAlias)) {
		t.Fatal("SRTCP-protected packet leaks the plaintext functional alias")
	}
	if bytes.Contains(wire, []byte{224, 0}) {
		// FloorPriorityField's exact byte encoding must not survive
		// into the ciphertext either.
		t.Fatal("SRTCP-protected packet leaks the plaintext priority encoding")
	}
	// The header (RTCP framing + "MCPT") legitimately stays in the
	// clear, same as an RTP header under SRTP.
	if string(wire[8:12]) != "MCPT" {
		t.Fatal("the demultiplexing header must remain in the clear")
	}
	if plain, err := Parse(wire); err == nil && plain.Priority() == 224 {
		t.Fatal("a protected packet must not parse as a valid unprotected floor message with the original content")
	}
}

// TestMarshalSecure_ParseSecure_RoundTrip proves the legitimate path
// works: what MarshalSecure produces, ParseSecure recovers exactly.
func TestMarshalSecure_ParseSecure_RoundTrip(t *testing.T) {
	ctx := testSRTCPContext(t)
	msg := Message{
		Subtype: FloorGranted, AckRequired: true, SSRC: 42,
		Fields: []Field{DurationField(30), GrantedAudioSSRCField(0x1234), FloorPriorityField(200)},
	}
	wire, err := msg.MarshalSecure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseSecure(wire, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subtype != FloorGranted || !got.AckRequired || got.SSRC != 42 || got.Priority() != 200 {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}

// TestParseSecure_RejectsUnprotectedMessage proves that a plaintext
// (non-secure) message sent on a channel expecting SRTCP does not
// authenticate.
func TestParseSecure_RejectsUnprotectedMessage(t *testing.T) {
	ctx := testSRTCPContext(t)
	plain, err := (Message{Subtype: FloorRequest, SSRC: 1, Fields: []Field{FloorPriorityField(1)}}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseSecure(plain, ctx); err == nil {
		t.Fatal("ParseSecure must reject an unprotected packet")
	}
}

// TestParseSecure_RejectsTamperedMessage flips one octet of the
// ciphertext and checks it is rejected — the AEAD authentication must
// fail, not just fail to decode sensibly.
func TestParseSecure_RejectsTamperedMessage(t *testing.T) {
	ctx := testSRTCPContext(t)
	wire, err := (Message{Subtype: FloorRequest, SSRC: 1, Fields: []Field{FloorPriorityField(1)}}).MarshalSecure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) <= headerLen {
		t.Fatal("test packet too short to tamper past its header")
	}
	tampered := append([]byte(nil), wire...)
	tampered[headerLen] ^= 0xff
	if _, err := ParseSecure(tampered, ctx); err == nil {
		t.Fatal("ParseSecure must reject a tampered packet")
	}
}

// TestMarshalSecure_RefusesNilContext and
// TestParseSecure_RefusesNilContext pin the house rule: no key means
// refuse, never a silent fallback to the cleartext wire format.
func TestMarshalSecure_RefusesNilContext(t *testing.T) {
	if _, err := (Message{Subtype: FloorRequest, SSRC: 1}).MarshalSecure(nil); err != ErrNoSecurityContext {
		t.Fatalf("err=%v, want ErrNoSecurityContext", err)
	}
}

func TestParseSecure_RefusesNilContext(t *testing.T) {
	if _, err := ParseSecure([]byte{0x80, 204, 0, 2, 0, 0, 0, 1, 'M', 'C', 'P', 'T'}, nil); err != ErrNoSecurityContext {
		t.Fatalf("err=%v, want ErrNoSecurityContext", err)
	}
}

// TestParseSecure_RejectsReplay exercises the SRTCP index replay
// guard through the mcpttfloor wrapper.
func TestParseSecure_RejectsReplay(t *testing.T) {
	ctx := testSRTCPContext(t)
	wire, err := (Message{Subtype: FloorRequest, SSRC: 7, Fields: []Field{FloorPriorityField(1)}}).MarshalSecure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseSecure(wire, ctx); err != nil {
		t.Fatalf("first delivery must be accepted: %v", err)
	}
	if _, err := ParseSecure(wire, ctx); err == nil {
		t.Fatal("a replayed SRTCP packet must be rejected")
	}
}

func TestPeekSSRC(t *testing.T) {
	ctx := testSRTCPContext(t)
	wire, err := (Message{Subtype: FloorRequest, SSRC: 0xdeadbeef}).MarshalSecure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ssrc, ok := PeekSSRC(wire)
	if !ok || ssrc != 0xdeadbeef {
		t.Fatalf("PeekSSRC=%08x,%v", ssrc, ok)
	}
	if _, ok := PeekSSRC([]byte("too short")); ok {
		t.Fatal("PeekSSRC must reject a short/malformed packet")
	}
}
