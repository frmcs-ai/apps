// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcpttfloor"
)

func subtypes(outs []Outbound) []mcpttfloor.Subtype {
	out := make([]mcpttfloor.Subtype, len(outs))
	for i, o := range outs {
		out[i] = o.Subtype
	}
	return out
}

func TestFloorStateGrantsIdleFloorImmediately(t *testing.T) {
	f := newFloorState()
	now := time.Now()
	outs := f.HandleRequest("sip:a@mc.example", PriorityNormal, now)
	if len(outs) != 2 || outs[0].Subtype != mcpttfloor.FloorGranted || outs[0].To != "sip:a@mc.example" {
		t.Fatalf("HandleRequest(idle) = %+v", outs)
	}
	if f.holder != "sip:a@mc.example" {
		t.Fatalf("holder = %s", f.holder)
	}
}

func TestFloorStateQueuesLowerPriorityWhileBusy(t *testing.T) {
	f := newFloorState()
	now := time.Now()
	f.HandleRequest("sip:a@mc.example", PriorityNormal, now)
	outs := f.HandleRequest("sip:b@mc.example", PriorityNormal, now)
	if len(outs) != 2 || outs[0].Subtype != mcpttfloor.FloorDeny || outs[1].Subtype != mcpttfloor.FloorQueuePositionInfo {
		t.Fatalf("HandleRequest(busy, same priority) = %+v", outs)
	}
	if f.holder != "sip:a@mc.example" {
		t.Fatalf("holder changed to %s, want unchanged", f.holder)
	}
	if len(f.queue) != 1 || f.queue[0].who != "sip:b@mc.example" {
		t.Fatalf("queue = %+v", f.queue)
	}
}

// TestFloorStateEmergencyPreemptsRoutineTalker is the arbitration-level
// proof behind the client-level scenario of the same name: a
// higher-priority request revokes the current holder and is granted
// immediately, never queued.
func TestFloorStateEmergencyPreemptsRoutineTalker(t *testing.T) {
	f := newFloorState()
	now := time.Now()
	f.HandleRequest("sip:routine@mc.example", PriorityNormal, now)
	outs := f.HandleRequest("sip:emergency@mc.example", PriorityEmergency, now)
	got := subtypes(outs)
	want := []mcpttfloor.Subtype{mcpttfloor.FloorRevoke, mcpttfloor.FloorGranted, mcpttfloor.FloorTaken}
	if len(got) != len(want) {
		t.Fatalf("subtypes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("subtypes = %v, want %v", got, want)
		}
	}
	if outs[0].To != "sip:routine@mc.example" {
		t.Fatalf("revoke target = %s, want the preempted routine talker", outs[0].To)
	}
	if outs[1].To != "sip:emergency@mc.example" {
		t.Fatalf("grant target = %s, want the emergency requester", outs[1].To)
	}
	if f.holder != "sip:emergency@mc.example" || f.priority != PriorityEmergency {
		t.Fatalf("holder=%s priority=%s, want the emergency requester", f.holder, f.priority)
	}
}

func TestFloorStateImminentPerilOutranksNormalButNotEmergency(t *testing.T) {
	f := newFloorState()
	now := time.Now()
	f.HandleRequest("sip:routine@mc.example", PriorityNormal, now)
	outs := f.HandleRequest("sip:peril@mc.example", PriorityImminentPeril, now)
	if outs[0].Subtype != mcpttfloor.FloorRevoke || f.holder != "sip:peril@mc.example" {
		t.Fatalf("imminent-peril must preempt normal: holder=%s outs=%v", f.holder, outs)
	}
	outs = f.HandleRequest("sip:emergency@mc.example", PriorityEmergency, now)
	if outs[0].Subtype != mcpttfloor.FloorRevoke || f.holder != "sip:emergency@mc.example" {
		t.Fatalf("emergency must preempt imminent-peril: holder=%s outs=%v", f.holder, outs)
	}
}

func TestFloorStateReleaseGrantsHighestQueuedNext(t *testing.T) {
	f := newFloorState()
	now := time.Now()
	// The holder is at emergency priority so neither queued request can
	// pre-empt it — this test is about queue ordering, not pre-emption
	// (that is TestFloorStateEmergencyPreemptsRoutineTalker's job).
	f.HandleRequest("sip:a@mc.example", PriorityEmergency, now)
	f.HandleRequest("sip:b@mc.example", PriorityNormal, now)
	f.HandleRequest("sip:c@mc.example", PriorityImminentPeril, now)
	if len(f.queue) != 2 || f.queue[0].who != "sip:c@mc.example" {
		t.Fatalf("queue not priority-ordered: %+v", f.queue)
	}
	outs := f.HandleRelease("sip:a@mc.example", now)
	if len(outs) != 2 || outs[0].Subtype != mcpttfloor.FloorGranted || outs[0].To != "sip:c@mc.example" {
		t.Fatalf("HandleRelease = %+v, want grant to the highest-priority queued requester", outs)
	}
	if f.holder != "sip:c@mc.example" {
		t.Fatalf("holder = %s", f.holder)
	}
	if len(f.queue) != 1 || f.queue[0].who != "sip:b@mc.example" {
		t.Fatalf("queue after release = %+v", f.queue)
	}
}

func TestFloorStateReleaseByNonHolderIsIgnored(t *testing.T) {
	f := newFloorState()
	now := time.Now()
	f.HandleRequest("sip:a@mc.example", PriorityNormal, now)
	if outs := f.HandleRelease("sip:someone-else@mc.example", now); outs != nil {
		t.Fatalf("release by non-holder must be a no-op, got %+v", outs)
	}
	if f.holder != "sip:a@mc.example" {
		t.Fatal("holder must be unaffected")
	}
}

func TestFloorStateReleaseWithEmptyQueueGoesIdle(t *testing.T) {
	f := newFloorState()
	now := time.Now()
	f.HandleRequest("sip:a@mc.example", PriorityNormal, now)
	outs := f.HandleRelease("sip:a@mc.example", now)
	if len(outs) != 1 || outs[0].Subtype != mcpttfloor.FloorIdle {
		t.Fatalf("HandleRelease(no queue) = %+v", outs)
	}
	if !f.idle() {
		t.Fatal("floor must be idle")
	}
}

func TestFloorStateReclaimIfExpired(t *testing.T) {
	f := newFloorState()
	start := time.Now()
	f.HandleRequest("sip:a@mc.example", PriorityNormal, start)
	if outs := f.ReclaimIfExpired(start.Add(1*time.Second), 5*time.Second); outs != nil {
		t.Fatalf("must not reclaim before max hold: %+v", outs)
	}
	outs := f.ReclaimIfExpired(start.Add(6*time.Second), 5*time.Second)
	if len(outs) < 2 || outs[0].Subtype != mcpttfloor.FloorRevoke || outs[0].To != "sip:a@mc.example" {
		t.Fatalf("ReclaimIfExpired = %+v", outs)
	}
	if !f.idle() {
		t.Fatal("floor must be idle after an unqueued reclaim")
	}
}

func TestFloorStateEnqueueReplacesSameRequester(t *testing.T) {
	f := newFloorState()
	now := time.Now()
	// The holder is at emergency priority so sip:b's re-request below
	// (imminent-peril) stays queued instead of pre-empting.
	f.HandleRequest("sip:a@mc.example", PriorityEmergency, now)
	f.HandleRequest("sip:b@mc.example", PriorityNormal, now)
	// sip:b re-requests at a higher priority: the queue must not grow,
	// and its position must be reordered.
	f.HandleRequest("sip:b@mc.example", PriorityImminentPeril, now)
	if len(f.queue) != 1 {
		t.Fatalf("queue = %+v, want one entry for sip:b (replaced, not duplicated)", f.queue)
	}
	if f.queue[0].priority != PriorityImminentPeril {
		t.Fatalf("queue[0].priority = %s, want re-requested priority", f.queue[0].priority)
	}
}

func TestPriorityStrictOrdering(t *testing.T) {
	if !(PriorityEmergency > PriorityImminentPeril && PriorityImminentPeril > PriorityNormal) {
		t.Fatalf("priority ordering broken: normal=%d peril=%d emergency=%d", PriorityNormal, PriorityImminentPeril, PriorityEmergency)
	}
}
