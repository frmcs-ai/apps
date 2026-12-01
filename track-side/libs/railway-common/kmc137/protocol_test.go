// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmc137

import (
	"context"
	"net"
	"testing"
	"time"
)

func testIDs(t *testing.T) (EntityID, EntityID, EntityID) {
	t.Helper()
	home, err := ParseEntityID("01000001")
	if err != nil {
		t.Fatal(err)
	}
	entity, err := ParseEntityID("0200002a")
	if err != nil {
		t.Fatal(err)
	}
	peer, err := ParseEntityID("03000007")
	if err != nil {
		t.Fatal(err)
	}
	return home, entity, peer
}

func TestExerciseKMACEntity(t *testing.T) {
	home, entity, peer := testIDs(t)
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	store := NewStore()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entityErr := make(chan error, 1)
	go func() { entityErr <- ServeEntity(ctx, right, entity, home, store) }()

	entry := KeyEntry{ID: KeyID{Issuer: home, Serial: 42}, Recipient: entity,
		Peers: []EntityID{peer}, Validity: [8]byte{0x00, 0x01, 0x01, 0x26, 0xff, 0xff, 0xff, 0xff}}
	for i := range entry.KMAC {
		entry.KMAC[i] = byte(i + 1)
	}
	updatedValidity := [8]byte{0x00, 0x01, 0x01, 0x26, 0x00, 0x01, 0x01, 0x27}
	result, err := ExerciseKMACEntity(ctx, left, home, entity, entry,
		updatedValidity, []EntityID{peer, entity})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-entityErr; err != nil {
		t.Fatal(err)
	}
	if len(result.AddResults) != 1 || len(result.ValidityResults) != 1 ||
		len(result.EntityResults) != 1 || len(result.DeleteResults) != 1 {
		t.Fatalf("missing per-request results: %+v", result)
	}
	if result.ChecksumBefore == result.ChecksumAfter {
		t.Fatal("populated and empty database checksums must differ")
	}
	stats := store.Stats()
	if stats["keys"] != 0 || stats["added"] != uint64(1) ||
		stats["updated"] != uint64(2) || stats["deleted"] != uint64(1) ||
		stats["checksums"] != uint64(2) {
		t.Fatalf("unexpected store stats: %#v", stats)
	}
}

func TestMessageLengthBound(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	done := make(chan error, 1)
	go func() {
		done <- writeMessage(left, Message{Header: Header{Version: InterfaceVersion},
			Body: make([]byte, MaxMessageSize)})
	}()
	if err := <-done; err == nil {
		t.Fatal("oversize message must be rejected before transmission")
	}
}

func TestParseEntityIDRejectsWrongWidth(t *testing.T) {
	if _, err := ParseEntityID("0102"); err == nil {
		t.Fatal("short ETCS-ID-EXP must be rejected")
	}
}

func TestPerRequestResultsPreserveCommandOrder(t *testing.T) {
	home, entity, peer := testIDs(t)
	store := NewStore()
	present := KeyID{Issuer: home, Serial: 1}
	missing := KeyID{Issuer: home, Serial: 2}
	entry := KeyEntry{ID: present, Recipient: entity, Peers: []EntityID{peer}}
	if got := store.add([]KeyEntry{entry}, entity); len(got) != 1 || got[0] != ResultOK {
		t.Fatalf("add result = %#v", got)
	}
	validity := [8]byte{0x00, 0x01, 0x01, 0x26, 0xff, 0xff, 0xff, 0xff}
	got := store.updateValidities([]validityUpdate{
		{ID: missing, Validity: validity},
		{ID: present, Validity: validity},
	})
	if len(got) != 2 || got[0] != ResultUnknownKey || got[1] != ResultOK {
		t.Fatalf("ordered results = %#v", got)
	}
}
