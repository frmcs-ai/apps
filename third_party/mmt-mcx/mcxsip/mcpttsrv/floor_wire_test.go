// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"context"
	"io"
	"log"
	"net"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcpttfloor"
)

func TestFloorRTCPServerLiveRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctl := testFloor()
	ctl.AddParticipant("call-1", "sip:driver@rail.example", priorityNormal)
	server, err := startFloorRTCPServer(ctx, log.New(io.Discard, "", 0), "127.0.0.1", 0, ctl)
	if err != nil {
		t.Fatal(err)
	}
	client, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	rxSSRC := server.Register(
		"call-1", "sip:driver@rail.example", net.ParseIP("127.0.0.1"),
		client.LocalAddr().(*net.UDPAddr).Port, 12345678, 87654321, true,
	)
	req, err := (mcpttfloor.Message{
		Subtype: mcpttfloor.FloorRequest,
		SSRC:    rxSSRC,
		Fields:  []mcpttfloor.Field{mcpttfloor.FloorPriorityField(priorityNormal)},
	}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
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
	got, err := mcpttfloor.Parse(buf[:n])
	if err != nil {
		t.Fatal(err)
	}
	if got.Subtype != mcpttfloor.FloorGranted || got.SSRC != 12345678 {
		t.Fatalf("response=%+v", got)
	}
	if !ctl.ReceiveMedia("call-1", "sip:driver@rail.example", time.Now()) {
		t.Fatal("RTP from granted participant must be admitted")
	}
}

func TestFloorRTCPServerAudioOnlyCompatibilityAndBoundEnforcement(t *testing.T) {
	ctl := testFloor()
	server := &floorRTCPServer{
		ctl: ctl, byRXSSRC: make(map[uint32]*floorBinding),
		byAudio: make(map[uint32]*floorBinding),
		byCall:  make(map[string]map[string]*floorBinding),
	}
	now := time.Now()
	if !server.ObserveRTP(111, now) {
		t.Fatal("audio-only session without floor media bindings must remain admissible")
	}
	ctl.AddParticipant("call-1", "sip:driver@rail.example", priorityNormal)
	server.Register("call-1", "sip:driver@rail.example", net.ParseIP("127.0.0.1"), 9001, 222, 333, true)
	if server.ObserveRTP(111, now) {
		t.Fatal("unknown SSRC must fail closed after floor media is negotiated")
	}
	if server.ObserveRTP(333, now) {
		t.Fatal("known SSRC must not send before floor grant")
	}
	if got := ctl.RequestFloorAt("call-1", "sip:driver@rail.example", priorityNormal, now); got.Decision != floorGranted {
		t.Fatalf("grant decision=%s", got.Decision)
	}
	if !server.ObserveRTP(333, now) {
		t.Fatal("known SSRC with floor grant must be admitted")
	}
}
