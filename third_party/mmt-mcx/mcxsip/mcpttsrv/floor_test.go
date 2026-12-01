// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"testing"
	"time"
)

func testFloor() *FloorController {
	return &FloorController{calls: map[string]*callFloor{}}
}

func TestFloor_FirstRequest(t *testing.T) {
	f := testFloor()
	f.AddParticipant("c1", "sip:a@x", priorityNormal)
	if !f.RequestFloor("c1", "sip:a@x") {
		t.Fatal("first request should be granted on idle floor")
	}
	c := f.calls["c1"]
	if c.state != generalFloorTaken || c.members["sip:a@x"].State != participantPermitted {
		t.Fatalf("states: general=%q participant=%q", c.state, c.members["sip:a@x"].State)
	}
}

func TestFloor_SamePriorityQueues(t *testing.T) {
	f := testFloor()
	f.AddParticipant("c1", "sip:a@x", priorityNormal)
	f.AddParticipant("c1", "sip:b@x", priorityNormal)
	if !f.RequestFloor("c1", "sip:a@x") {
		t.Fatal("a should be granted")
	}
	if f.RequestFloor("c1", "sip:b@x") {
		t.Fatal("b at same priority should queue, not grant")
	}
	if got := f.QueuePosition("c1", "sip:b@x"); got != 1 {
		t.Fatalf("queue position=%d, want 1", got)
	}
	if f.calls["c1"].members["sip:b@x"].State != participantQueued {
		t.Fatal("b should be in U: queued")
	}
}

func TestFloor_EmergencyUsesPendingRevoke(t *testing.T) {
	f := testFloor()
	now := time.Unix(100, 0)
	f.AddParticipant("c1", "sip:a@x", priorityNormal)
	f.AddParticipant("c1", "sip:b@x", priorityEmergency)
	if got := f.RequestFloorAt("c1", "sip:a@x", priorityNormal, now); got.Decision != floorGranted {
		t.Fatalf("initial=%+v", got)
	}
	got := f.RequestFloorAt("c1", "sip:b@x", priorityEmergency, now)
	if got.Decision != floorPreempting || got.Revoke != "sip:a@x" {
		t.Fatalf("preemption=%+v", got)
	}
	c := f.calls["c1"]
	if c.holder != "sip:a@x" || c.state != generalPendingRevoke {
		t.Fatalf("holder/state during grace: %q/%q", c.holder, c.state)
	}
	events := f.Tick(now.Add(c.config.RevokeGrace + time.Millisecond))
	if len(events) != 1 || events[0].NewHolder != "sip:b@x" {
		t.Fatalf("T3 events=%+v", events)
	}
	if c.holder != "sip:b@x" || c.members["sip:b@x"].State != participantPermitted {
		t.Fatalf("post-T3 holder/state: %q/%q", c.holder, c.members["sip:b@x"].State)
	}
}

func TestFloor_ImminentDoesNotPreemptEmergency(t *testing.T) {
	f := testFloor()
	f.AddParticipant("c1", "sip:e@x", priorityEmergency)
	f.AddParticipant("c1", "sip:i@x", priorityImminent)
	_ = f.RequestFloor("c1", "sip:e@x")
	got := f.RequestFloorAt("c1", "sip:i@x", priorityImminent, time.Now())
	if got.Decision != floorQueued {
		t.Fatalf("imminent against emergency=%+v, want queued", got)
	}
}

func TestFloor_ReleasePromotesQueue(t *testing.T) {
	f := testFloor()
	f.AddParticipant("c1", "sip:a@x", priorityNormal)
	f.AddParticipant("c1", "sip:b@x", priorityImminent)
	f.AddParticipant("c1", "sip:c@x", priorityNormal)
	_ = f.RequestFloor("c1", "sip:a@x")
	_ = f.RequestFloor("c1", "sip:b@x")
	_ = f.RequestFloor("c1", "sip:c@x")

	if newHolder := f.ReleaseFloor("c1", "sip:a@x"); newHolder != "sip:b@x" {
		t.Fatalf("release a: got %q, want sip:b@x", newHolder)
	}
	if newHolder := f.ReleaseFloor("c1", "sip:b@x"); newHolder != "sip:c@x" {
		t.Fatalf("release b: got %q, want sip:c@x", newHolder)
	}
}

func TestFloor_QueuedReleaseCancelsRequest(t *testing.T) {
	f := testFloor()
	f.AddParticipant("c1", "sip:a@x", priorityNormal)
	f.AddParticipant("c1", "sip:b@x", priorityNormal)
	_ = f.RequestFloor("c1", "sip:a@x")
	_ = f.RequestFloor("c1", "sip:b@x")
	if newHolder := f.ReleaseFloor("c1", "sip:b@x"); newHolder != "" {
		t.Fatalf("queued release promoted %q", newHolder)
	}
	if pos := f.QueuePosition("c1", "sip:b@x"); pos != 0 {
		t.Fatalf("queue position after cancel=%d", pos)
	}
}

func TestFloor_ReceiveOnlyDenied(t *testing.T) {
	f := testFloor()
	f.AddParticipantWithPolicy("c1", "sip:rx@x", priorityNormal, true, true)
	got := f.RequestFloorAt("c1", "sip:rx@x", priorityNormal, time.Now())
	if got.Decision != floorDenied || got.RejectCause != rejectReceiveOnly {
		t.Fatalf("got %+v", got)
	}
}

func TestFloor_MediaDrivesT1AndT2(t *testing.T) {
	f := testFloor()
	now := time.Unix(100, 0)
	f.AddParticipant("c1", "sip:a@x", priorityNormal)
	_ = f.RequestFloorAt("c1", "sip:a@x", priorityNormal, now)
	if !f.ReceiveMedia("c1", "sip:a@x", now) {
		t.Fatal("permitted RTP should be forwarded")
	}
	p := f.calls["c1"].members["sip:a@x"]
	if p.T1.IsZero() || p.T2.IsZero() || !p.T20.IsZero() {
		t.Fatalf("timer state T1=%v T2=%v T20=%v", p.T1, p.T2, p.T20)
	}
	events := f.Tick(now.Add(f.calls["c1"].config.EndMedia + time.Millisecond))
	if len(events) != 1 || events[0].Type != "T1" {
		t.Fatalf("events=%+v", events)
	}
	if f.calls["c1"].state != generalFloorIdle {
		t.Fatalf("state=%q, want idle", f.calls["c1"].state)
	}
}

func TestFloor_RemoveCall(t *testing.T) {
	f := testFloor()
	f.AddParticipant("c1", "sip:a@x", priorityNormal)
	_ = f.RequestFloor("c1", "sip:a@x")
	f.BeginRelease("c1")
	if f.calls["c1"].state != generalReleasing {
		t.Fatal("release step 1 did not enter G: Releasing")
	}
	f.RemoveCall("c1")
	if _, ok := f.calls["c1"]; ok {
		t.Fatal("call state must be gone after release step 2")
	}
}

func TestFloor_Snapshot(t *testing.T) {
	f := testFloor()
	f.AddParticipant("c1", "sip:a@x", priorityNormal)
	_ = f.RequestFloor("c1", "sip:a@x")
	s := f.Snapshot()
	ac, ok := s["active_calls"].([]map[string]any)
	if !ok || len(ac) != 1 {
		t.Fatalf("active_calls shape wrong: %+v", s)
	}
	if ac[0]["holder"] != "sip:a@x" || ac[0]["general_state"] != generalFloorTaken {
		t.Fatalf("snapshot: %+v", ac[0])
	}
}
