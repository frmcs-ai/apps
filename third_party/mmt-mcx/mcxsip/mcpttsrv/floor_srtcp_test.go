// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcpttfloor"
	"github.com/makemytechnology/mmt-mcx/srtp"
)

// testSRTCPPair builds the two directional SRTCP contexts a real
// private call derives from a shared PCK (TS 33.180 clause 7.4.1/7.6):
// independently keyed enough to exercise the wiring end to end without
// a full MIKEY-SAKKE handshake, which mikey's own tests already cover.
func testSRTCPPair(t *testing.T) (clientToServer, serverToClient *srtp.SRTCPGCM) {
	t.Helper()
	mk1, ms1 := make([]byte, 16), make([]byte, 12)
	mk2, ms2 := make([]byte, 16), make([]byte, 12)
	for i := range mk1 {
		mk1[i] = byte(i + 1)
	}
	for i := range ms1 {
		ms1[i] = byte(i + 100)
	}
	for i := range mk2 {
		mk2[i] = byte(i + 50)
	}
	for i := range ms2 {
		ms2[i] = byte(i + 150)
	}
	mki := []byte{0x10, 0, 0, 1} // PCK-ID: both CS-ID 0 and CS-ID 1 share one MKI
	c2s, err := srtp.NewSRTCPGCM(mk1, ms1, mki)
	if err != nil {
		t.Fatal(err)
	}
	s2c, err := srtp.NewSRTCPGCM(mk2, ms2, mki)
	if err != nil {
		t.Fatal(err)
	}
	return c2s, s2c
}

// withE2ERef installs e2eRef for the duration of the test and restores
// whatever was there before — the other tests in this package assume
// e2eRef is nil (the "off" policy) and must not observe this test's
// value.
func withE2ERef(t *testing.T, ref *e2eTerminator) {
	t.Helper()
	orig := e2eRef
	e2eRef = ref
	t.Cleanup(func() { e2eRef = orig })
}

// TestFloorRTCPServer_SRTCPProtectsAndRoundTrips proves floor control
// is actually protected end to end through the real server when the
// call is end-to-end keyed: the wire bytes never carry the plaintext
// alias, an unprotected send would not parse, and both legs of the
// live exchange (request in, grant out) decrypt correctly under
// ParseSecure.
func TestFloorRTCPServer_SRTCPProtectsAndRoundTrips(t *testing.T) {
	const callID = "call-secure-1"
	const participant = "sip:driver@rail.example"
	c2s, s2c := testSRTCPPair(t)
	tk := &termKeys{callID: callID, initiator: participant, rxRTCP: c2s, txRTCP: s2c}
	withE2ERef(t, &e2eTerminator{
		log:   log.New(io.Discard, "", 0),
		byMKI: map[string]*termKeys{"10000001": tk}, byCall: map[string][]string{callID: {"10000001"}},
		groupCall: map[string]string{}, groupTXRTCP: map[string]*srtp.SRTCPGCM{},
	})

	ctl := testFloor()
	ctl.AddParticipant(callID, participant, priorityNormal)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, err := startFloorRTCPServer(ctx, log.New(io.Discard, "", 0), "127.0.0.1", 0, ctl)
	if err != nil {
		t.Fatal(err)
	}
	client, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	rxSSRC := server.Register(callID, participant, net.ParseIP("127.0.0.1"), client.LocalAddr().(*net.UDPAddr).Port, 12345678, 87654321, true)

	secretAlias := "sip:covert-source@rail.example"
	req, err := (mcpttfloor.Message{
		Subtype: mcpttfloor.FloorRequest, SSRC: rxSSRC,
		Fields: []mcpttfloor.Field{mcpttfloor.FloorPriorityField(priorityNormal), mcpttfloor.StringField(mcpttfloor.FieldFunctionalAlias, secretAlias)},
	}).MarshalSecure(c2s)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(req, []byte(secretAlias)) {
		t.Fatal("the outbound wire bytes must not carry the plaintext alias")
	}

	if _, err := client.WriteToUDP(req, server.conn.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1500)
	n, _, err := client.ReadFromUDP(buf)
	if err != nil {
		t.Fatal(err)
	}
	// The response must not parse as a valid unprotected message —
	// the server's floor grant travels protected too.
	if plain, err := mcpttfloor.Parse(buf[:n]); err == nil && plain.Subtype == mcpttfloor.FloorGranted {
		t.Fatal("the server's floor grant must not be readable in the clear")
	}
	got, err := mcpttfloor.ParseSecure(buf[:n], s2c)
	if err != nil {
		t.Fatalf("legitimate SRTCP response failed to authenticate: %v", err)
	}
	if got.Subtype != mcpttfloor.FloorGranted || got.SSRC != 12345678 {
		t.Fatalf("response=%+v", got)
	}
	if !ctl.ReceiveMedia(callID, participant, time.Now()) {
		t.Fatal("RTP from granted participant must be admitted")
	}
}

// TestFloorRTCPServer_RejectsUnprotectedAndTamperedWhenKeyed proves
// the server never silently falls back to the clear: a plain RTCP APP
// packet, and a bit-flipped SRTCP packet, are both refused on a call
// that carries end-to-end security.
func TestFloorRTCPServer_RejectsUnprotectedAndTamperedWhenKeyed(t *testing.T) {
	const callID = "call-secure-2"
	const participant = "sip:driver@rail.example"
	c2s, _ := testSRTCPPair(t)
	tk := &termKeys{callID: callID, initiator: participant, rxRTCP: c2s}
	withE2ERef(t, &e2eTerminator{
		log:   log.New(io.Discard, "", 0),
		byMKI: map[string]*termKeys{"10000001": tk}, byCall: map[string][]string{callID: {"10000001"}},
		groupCall: map[string]string{}, groupTXRTCP: map[string]*srtp.SRTCPGCM{},
	})

	ctl := testFloor()
	ctl.AddParticipant(callID, participant, priorityNormal)
	server := &floorRTCPServer{
		ctl: ctl, logger: log.New(io.Discard, "", 0),
		byRXSSRC: map[uint32]*floorBinding{}, byAudio: map[uint32]*floorBinding{}, byCall: map[string]map[string]*floorBinding{},
	}
	server.Register(callID, participant, net.ParseIP("127.0.0.1"), 9002, 42, 43, true)

	plainMsg, err := (mcpttfloor.Message{Subtype: mcpttfloor.FloorRequest, SSRC: 42}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.parseInbound(plainMsg); err == nil {
		t.Fatal("an unprotected floor packet must be refused when the call is end-to-end keyed")
	}

	secure, err := (mcpttfloor.Message{
		Subtype: mcpttfloor.FloorRequest, SSRC: 42, Fields: []mcpttfloor.Field{mcpttfloor.FloorPriorityField(priorityNormal)},
	}).MarshalSecure(c2s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.parseInbound(secure); err != nil {
		t.Fatalf("a legitimate SRTCP packet must be accepted: %v", err)
	}
	tampered := append([]byte(nil), secure...)
	tampered[12] ^= 0xff // flip a byte inside the ciphertext, past the 12-octet header
	if _, err := server.parseInbound(tampered); err == nil {
		t.Fatal("a tampered SRTCP floor packet must be rejected")
	}
}

// TestFloorRTCPServer_RefusesToSendWithoutContext proves the send side
// also fails closed: a call marked as e2e-keyed but with no SRTCP
// context available is never silently sent in the clear.
func TestFloorRTCPServer_RefusesToSendWithoutContext(t *testing.T) {
	const callID = "call-no-context"
	const participant = "sip:driver@rail.example"
	withE2ERef(t, &e2eTerminator{
		log:   log.New(io.Discard, "", 0),
		byMKI: map[string]*termKeys{}, byCall: map[string][]string{},
		groupCall: map[string]string{}, groupTXRTCP: map[string]*srtp.SRTCPGCM{},
	})

	ctl := testFloor()
	ctl.AddParticipant(callID, participant, priorityNormal)
	server := &floorRTCPServer{
		ctl: ctl, logger: log.New(io.Discard, "", 0),
		byRXSSRC: map[uint32]*floorBinding{}, byAudio: map[uint32]*floorBinding{}, byCall: map[string]map[string]*floorBinding{},
	}
	server.Register(callID, participant, net.ParseIP("127.0.0.1"), 9003, 1, 2, true)
	b := server.binding(callID, participant)
	if _, err := server.marshalOutbound(b, mcpttfloor.Message{Subtype: mcpttfloor.FloorGranted, SSRC: b.TransmitSSRC}); err == nil {
		t.Fatal("marshalOutbound must refuse to send in the clear when e2e security is required and no context is available")
	}
}
