// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"testing"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
)

func TestATOBearer_Roundtrip(t *testing.T) {
	r := newBearerRegistry()
	r.Track("s-1")

	pdu := subset037.PDU{
		Header:  subset037.Header{Type: subset037.PDUData, SeqNo: 7},
		Payload: []byte("journey profile"),
	}
	payload, err := r.OnRx("s-1", pdu.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != "journey profile" {
		t.Fatalf("payload: %q", payload)
	}
	snap := r.Snapshot()
	if snap["trains"].(int) != 1 {
		t.Fatalf("trains: %+v", snap)
	}
}

func TestATOBearer_UnknownSession(t *testing.T) {
	r := newBearerRegistry()
	if _, err := r.OnRx("ghost", []byte{}); err == nil {
		t.Fatal("unknown session should error")
	}
}

func TestATOBearer_Remove(t *testing.T) {
	r := newBearerRegistry()
	r.Track("s-1")
	r.Remove("s-1")
	pdu := subset037.PDU{Header: subset037.Header{Type: subset037.PDUKeepAlive}}
	if _, err := r.OnRx("s-1", pdu.Encode()); err == nil {
		t.Fatal("frame after Remove should error")
	}
}

func TestATOBearer_MultipleFrames(t *testing.T) {
	r := newBearerRegistry()
	r.Track("s-1")
	for seq := uint32(1); seq <= 5; seq++ {
		pdu := subset037.PDU{Header: subset037.Header{Type: subset037.PDUData, SeqNo: seq}}
		if _, err := r.OnRx("s-1", pdu.Encode()); err != nil {
			t.Fatalf("frame %d: %v", seq, err)
		}
	}
	snap := r.Snapshot()
	peers := snap["train_peers"].([]map[string]any)
	if len(peers) != 1 || peers[0]["frames_rx"].(int) != 5 || peers[0]["last_seq"].(uint32) != 5 {
		t.Fatalf("counters: %+v", peers)
	}
}
