// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"sort"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcpttfloor"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// Priority orders off-network floor requests. Values are this package's
// own thresholds (see doc.go — TS 24.380 clause 10's own priority scale
// could not be read); what matters for TS 24.380's arbitration behaviour
// is the ordering, which these constants keep strict: an emergency
// request always outranks imminent-peril, which always outranks normal.
type Priority uint8

const (
	PriorityNormal        Priority = 0
	PriorityImminentPeril Priority = 200
	PriorityEmergency     Priority = 255
)

// String names the priority for logs and events.
func (p Priority) String() string {
	switch {
	case p >= PriorityEmergency:
		return "emergency"
	case p >= PriorityImminentPeril:
		return "imminent-peril"
	default:
		return "normal"
	}
}

// floorState is the arbitrator's view of the floor (TS 24.380 clause 10:
// arbitrated between peers, no server). Held only by whichever peer is
// currently the call controller for this call — see doc.go for why this
// package designates the controller as the arbitrator.
type floorState struct {
	holder      mcxid.MCServiceID
	priority    Priority
	holderSince time.Time
	queue       []queuedRequest
}

type queuedRequest struct {
	who      mcxid.MCServiceID
	priority Priority
	at       time.Time
}

func newFloorState() *floorState { return &floorState{} }

func (f *floorState) idle() bool { return f.holder == "" }

// enqueue inserts a request, keeping the queue ordered by priority
// (highest first) then arrival order — TS 24.380 clause 10's queueing
// behaviour, applied without a verified priority scale (see doc.go).
func (f *floorState) enqueue(req queuedRequest) {
	// Replace an existing queued request from the same peer instead of
	// duplicating it (a client is not made to wait twice for one press).
	for i, q := range f.queue {
		if q.who == req.who {
			f.queue[i] = req
			f.resort()
			return
		}
	}
	f.queue = append(f.queue, req)
	f.resort()
}

func (f *floorState) resort() {
	sort.SliceStable(f.queue, func(i, j int) bool { return f.queue[i].priority > f.queue[j].priority })
}

func (f *floorState) dequeueFor(who mcxid.MCServiceID) {
	for i, q := range f.queue {
		if q.who == who {
			f.queue = append(f.queue[:i], f.queue[i+1:]...)
			return
		}
	}
}

func (f *floorState) popHighest() (queuedRequest, bool) {
	if len(f.queue) == 0 {
		return queuedRequest{}, false
	}
	req := f.queue[0]
	f.queue = f.queue[1:]
	return req, true
}

// Outbound is one frame the arbitrator (or a requesting participant)
// must place on the bearer as a result of a floor-control event.
type Outbound struct {
	Subtype  mcpttfloor.Subtype
	To       mcxid.MCServiceID // the peer this message is principally addressed to (FieldUserID); still broadcast on the bearer, everyone observes it
	Priority Priority
	Position uint8  // queue position, set only on FloorQueuePositionInfo (TS 24.380 FieldQueueInfo)
	Cause    string // set on FloorDeny / FloorRevoke
}

// grant produces the frames for handing the floor to who at the given
// priority: a Granted addressed to the new holder plus a Taken broadcast
// so every other participant updates its shadow floor state.
func grant(who mcxid.MCServiceID, prio Priority, now time.Time) []Outbound {
	return []Outbound{
		{Subtype: mcpttfloor.FloorGranted, To: who, Priority: prio},
		{Subtype: mcpttfloor.FloorTaken, To: who, Priority: prio},
	}
}

// HandleRequest arbitrates one inbound FloorRequest from who at
// priority, TS 24.380 clause 10's arbitration behaviour as this package
// understands it (see doc.go): idle floor grants immediately; a request
// at or below the current holder's priority is queued; a request that
// strictly outranks the current holder pre-empts it — the holder is
// revoked and the new, higher-priority request is granted instead. This
// is the mechanism an emergency request uses to take the floor from a
// routine talker.
func (f *floorState) HandleRequest(who mcxid.MCServiceID, prio Priority, now time.Time) []Outbound {
	if f.idle() {
		f.holder, f.priority, f.holderSince = who, prio, now
		f.dequeueFor(who)
		return grant(who, prio, now)
	}
	if who == f.holder {
		// Same talker re-requesting (e.g. continuing after a near-expiry
		// keepalive) just refreshes the hold.
		f.holderSince = now
		return grant(who, prio, now)
	}
	if prio > f.priority {
		preempted := f.holder
		f.dequeueFor(who)
		f.holder, f.priority, f.holderSince = who, prio, now
		out := []Outbound{{Subtype: mcpttfloor.FloorRevoke, To: preempted, Priority: prio, Cause: "pre-empted by higher-priority request"}}
		return append(out, grant(who, prio, now)...)
	}
	f.enqueue(queuedRequest{who: who, priority: prio, at: now})
	pos := 0
	for i, q := range f.queue {
		if q.who == who {
			pos = i + 1
			break
		}
	}
	return []Outbound{{Subtype: mcpttfloor.FloorDeny, To: who, Priority: prio, Cause: "queued"}, {Subtype: mcpttfloor.FloorQueuePositionInfo, To: who, Priority: prio, Position: uint8(pos)}}
}

// HandleRelease processes who giving up the floor: the highest-priority
// queued request (if any) is granted next; otherwise the floor goes
// idle.
func (f *floorState) HandleRelease(who mcxid.MCServiceID, now time.Time) []Outbound {
	if f.holder != who {
		return nil
	}
	f.holder, f.priority = "", 0
	if next, ok := f.popHighest(); ok {
		f.holder, f.priority, f.holderSince = next.who, next.priority, now
		return grant(next.who, next.priority, now)
	}
	return []Outbound{{Subtype: mcpttfloor.FloorIdle}}
}

// ReclaimIfExpired forces the floor idle when the current holder has
// held it past maxHold — the off-network equivalent of the on-network
// maximum-floor-duration timer (see doc.go: named descriptively, not
// with a TS 24.380 clause 10 timer identifier this package could not
// verify).
func (f *floorState) ReclaimIfExpired(now time.Time, maxHold time.Duration) []Outbound {
	if f.idle() || maxHold <= 0 || now.Sub(f.holderSince) < maxHold {
		return nil
	}
	expired := f.holder
	return append([]Outbound{{Subtype: mcpttfloor.FloorRevoke, To: expired, Cause: "maximum floor hold duration exceeded"}}, f.HandleRelease(expired, now)...)
}
