// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"testing"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

func TestRegistry_AddGetUpdateRemove(t *testing.T) {
	reg := NewRegistry()
	reg.Add(SessionEntry{
		SessionId:             "s-1",
		Direction:             SessionIncoming,
		State:                 SessionPending,
		RemoteId:              "sip:a@b",
		CommunicationCategory: "voice-rec",
	})
	got, ok := reg.Get("s-1")
	if !ok {
		t.Fatal("missing entry")
	}
	if got.RemoteId != "sip:a@b" {
		t.Fatalf("RemoteId: %q", got.RemoteId)
	}

	if !reg.Update("s-1", func(e *SessionEntry) { e.State = SessionActive }) {
		t.Fatal("update returned false")
	}
	got, _ = reg.Get("s-1")
	if got.State != SessionActive {
		t.Fatalf("state: %v", got.State)
	}

	_, _, active, _, _ := reg.Count()
	if active != 1 {
		t.Fatalf("active: %d", active)
	}

	reg.Remove("s-1")
	if _, ok := reg.Get("s-1"); ok {
		t.Fatal("entry not removed")
	}
}

func TestRegistry_Snapshot_TimeOrdered(t *testing.T) {
	reg := NewRegistry()
	for i, id := range []tsapp.SessionId{"s-a", "s-b", "s-c"} {
		_ = i
		reg.Add(SessionEntry{SessionId: id})
	}
	snap := reg.Snapshot()
	if len(snap) != 3 {
		t.Fatalf("snapshot length: %d", len(snap))
	}
	for i := 1; i < len(snap); i++ {
		if snap[i].OpenedAt.Before(snap[i-1].OpenedAt) {
			t.Fatal("snapshot not time-ordered")
		}
	}
}

func TestCategoryRouter_Decide(t *testing.T) {
	r := NewCategoryRouter(tsapp.V4From("10.0.0.5"), "voice-rec", "voice-group")
	if r.Decide("voice-rec") != PolicyAccept {
		t.Fatal("expected accept on voice-rec")
	}
	if r.Decide("voice-group") != PolicyAccept {
		t.Fatal("expected accept on voice-group")
	}
	if r.Decide("cctv-critical") != PolicyReject {
		t.Fatal("expected reject on cctv-critical")
	}
	if r.Decide("") != PolicyReject {
		t.Fatal("expected reject on empty category")
	}

	var nilRouter *CategoryRouter
	if nilRouter.Decide("anything") != PolicyReject {
		t.Fatal("nil router must default to reject")
	}
}

func TestCategoryRouter_Categories_Sorted(t *testing.T) {
	r := NewCategoryRouter(tsapp.V4From("1.2.3.4"), "z", "a", "m")
	got := r.Categories()
	want := []tsapp.CommunicationCategory{"a", "m", "z"}
	if len(got) != len(want) {
		t.Fatalf("len: %d", len(got))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("[%d]: got %q want %q", i, got[i], want[i])
		}
	}
}
