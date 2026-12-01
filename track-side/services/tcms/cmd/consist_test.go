// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"testing"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset147"
)

func TestConsist_TrackParsesURI(t *testing.T) {
	r := newConsistRegistry()
	r.Track("s-1", "tcms.telemetry@car01.consist1.ICE417")
	snap := r.Snapshot()
	peers := snap["peers"].([]map[string]any)
	if len(peers) != 1 {
		t.Fatalf("peers: %+v", peers)
	}
	if peers[0]["vehicle"].(string) != "car01" {
		t.Fatalf("vehicle: %v", peers[0]["vehicle"])
	}
	if peers[0]["consist"].(string) != "consist1" {
		t.Fatalf("consist: %v", peers[0]["consist"])
	}
	if peers[0]["train"].(string) != "ICE417" {
		t.Fatalf("train: %v", peers[0]["train"])
	}
}

func TestConsist_TrackNonURIRemote(t *testing.T) {
	// Remotes that aren't subset147 URIs should still track with
	// empty address fields.
	r := newConsistRegistry()
	r.Track("s-1", "just-a-plain-remote-id")
	snap := r.Snapshot()
	if snap["trains"].(int) != 1 {
		t.Fatalf("trains: %+v", snap)
	}
}

func TestConsist_OnRxUpdatesCounters(t *testing.T) {
	r := newConsistRegistry()
	r.Track("s-1", "tcms.t@v.c.ICE1")

	tel := subset147.PDTelegram{
		Header:  subset147.PDHeader{ComID: 0xBEEF, SeqNo: 99},
		Payload: []byte("train-speed=180"),
	}
	payload, err := r.OnRx("s-1", tel.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != "train-speed=180" {
		t.Fatalf("payload: %q", payload)
	}
	snap := r.Snapshot()
	peers := snap["peers"].([]map[string]any)
	if peers[0]["last_com_id"].(uint32) != 0xBEEF || peers[0]["last_seq"].(uint32) != 99 {
		t.Fatalf("counters: %+v", peers[0])
	}
}

func TestConsist_UnknownSession(t *testing.T) {
	r := newConsistRegistry()
	if _, err := r.OnRx("ghost", []byte{}); err == nil {
		t.Fatal("unknown session should error")
	}
}
