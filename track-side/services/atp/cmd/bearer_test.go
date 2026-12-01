// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"testing"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset026"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset098"
)

func TestBearerRegistry_EVC(t *testing.T) {
	r := newBearerRegistry()
	r.Track("s-1", PeerEVC)

	pos, err := subset026.NewMinimalPacket(subset026.TrainToTrack, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	etcs, err := (subset026.Message{ID: 136, TTrain: 10, NIDEngine: 42, Packets: []subset026.Packet{pos}}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	pdu := subset037.PDU{
		Header:  subset037.Header{Type: subset037.PDUData, SeqNo: 42},
		Payload: etcs,
	}
	payload, err := r.OnRx("s-1", pdu.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != string(etcs) {
		t.Fatalf("payload: %x", payload)
	}
	snap := r.Snapshot()
	if snap["evc_peers"].(int) != 1 || snap["rbc_peers"].(int) != 0 {
		t.Fatalf("counts: %+v", snap)
	}
	peer := snap["peers"].([]map[string]any)[0]
	if peer["last_nid_message"] != uint8(136) || peer["payload_errors"] != 0 {
		t.Fatalf("Subset-026 state: %+v", peer)
	}
}

func TestBearerRegistry_RBC_SequenceGuard(t *testing.T) {
	r := newBearerRegistry()
	r.Track("s-2", PeerRBC)

	// First frame accepted.
	m1 := subset098.Message{
		Header:  subset098.Header{MsgType: subset098.MsgApplicationTTS, SeqNo: 10},
		Payload: []byte("first"),
	}
	if _, err := r.OnRx("s-2", m1.Encode()); err != nil {
		t.Fatalf("first frame: %v", err)
	}

	// Duplicate rejected by sequence guard.
	if _, err := r.OnRx("s-2", m1.Encode()); err == nil {
		t.Fatal("duplicate sequence should be rejected")
	}

	// Out-of-order backward jump rejected.
	m2 := subset098.Message{
		Header:  subset098.Header{MsgType: subset098.MsgApplicationTTS, SeqNo: 5},
		Payload: []byte("stale"),
	}
	if _, err := r.OnRx("s-2", m2.Encode()); err == nil {
		t.Fatal("backward seq should be rejected")
	}
}

func TestBearerRegistry_UnknownSession(t *testing.T) {
	r := newBearerRegistry()
	if _, err := r.OnRx("ghost", []byte{1, 2, 3}); err == nil {
		t.Fatal("unknown session should error")
	}
}

func TestBearerRegistry_Remove(t *testing.T) {
	r := newBearerRegistry()
	r.Track("s-3", PeerEVC)
	r.Remove("s-3")
	pdu := subset037.PDU{Header: subset037.Header{Type: subset037.PDUData}}
	if _, err := r.OnRx("s-3", pdu.Encode()); err == nil {
		t.Fatal("frame after Remove should error")
	}
}

func TestPeerKindForCategory(t *testing.T) {
	cases := []struct {
		in   string
		want PeerKind
	}{
		{"atp-etcs", PeerEVC},
		{"atp-handover", PeerEVC},
		{"rbc-rbc", PeerRBC},
		{"rbc-handover", PeerRBC},
		{"anything-else", PeerEVC},
	}
	for _, tc := range cases {
		if got := peerKindForCategory(tc.in); got != tc.want {
			t.Errorf("%s: got %s want %s", tc.in, got, tc.want)
		}
	}
}
