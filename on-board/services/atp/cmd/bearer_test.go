// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"testing"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset026"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
)

func TestBearerRegistryDecodesSubset026MovementAuthority(t *testing.T) {
	r := newBearerRegistry()
	r.Track("s-1", "sip:rbc@example.test")
	ma, err := subset026.NewMinimalPacket(subset026.TrackToTrain, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := (subset026.Message{ID: 3, TTrain: 20, MAck: true, NIDLRBG: 0x1234, Packets: []subset026.Packet{ma}}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	pdu := subset037.PDU{Header: subset037.Header{Type: subset037.PDUData, SeqNo: 7}, Payload: payload}
	if _, err := r.OnRx("s-1", pdu.Encode()); err != nil {
		t.Fatal(err)
	}
	s := r.Snapshot()
	peer := s["rbc_sessions"].([]map[string]any)[0]
	if peer["last_nid_message"] != uint8(3) || peer["payload_errors"] != 0 {
		t.Fatalf("Subset-026 state: %+v", peer)
	}
	etcs := r.ETCS().Snapshot()
	if etcs["radio_messages"] != uint64(1) {
		t.Fatalf("ETCS radio semantics were not applied: %#v", etcs)
	}
	reference := etcs["reference_state"].(*subset026.ReferenceEngine)
	if reference.MovementAuthority == nil {
		t.Fatal("movement authority did not reach the ETCS reference state")
	}
}

func TestBearerRegistryRejectsWrongSubset026Direction(t *testing.T) {
	r := newBearerRegistry()
	r.Track("s-1", "sip:rbc@example.test")
	payload, err := (subset026.Message{ID: 155, TTrain: 20, NIDEngine: 42}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	pdu := subset037.PDU{Header: subset037.Header{Type: subset037.PDUData}, Payload: payload}
	if _, err := r.OnRx("s-1", pdu.Encode()); err == nil {
		t.Fatal("RBC-to-EVC bearer accepted a train-to-track message")
	}
}
