// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"context"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// testTimings are deliberately fast (millisecond-scale) so the
// integration tests below run quickly without a fake clock: every
// scenario waits on real timers, just short ones.
type testTimings struct {
	announce, controllerTimeout, floorMaxHold time.Duration
}

func fastTimings() testTimings {
	return testTimings{announce: 20 * time.Millisecond, controllerTimeout: 90 * time.Millisecond, floorMaxHold: time.Second}
}

// waitForEvent polls c's Events() channel until one matching kind
// arrives or timeout elapses.
func waitForEvent(t *testing.T, c *Client, kind EventKind, timeout time.Duration) Event {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-c.Events():
			if ev.Kind == kind {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event %s on client", kind)
		}
	}
}

// sharedPort returns one fixed multicast port shared by every client in
// a test scenario (all peers of one call must be on the same
// group:port); newTestClient still gives each test its own multicast
// group address via testMulticastAddr, so scenarios never collide.
func sharedPort() int {
	_, port := testMulticastAddr()
	return port
}

// TestTwoPeersFormCallAndExchangeFloor: peer A originates the call, B
// joins, discovers it, requests the floor, is granted it, releases it,
// and A (the controller) requests and is granted the floor in turn.
func TestTwoPeersFormCallAndExchangeFloor(t *testing.T) {
	tm := fastTimings()
	port := sharedPort()
	// Both clients must share one bearer group/port to be "on the same
	// direct link" — build them explicitly rather than via
	// newTestClient's own random group.
	group, _ := testMulticastAddr()
	bearerA, err := NewUDPMulticast(group, port, nil)
	if err != nil {
		t.Fatal(err)
	}
	bearerB, err := NewUDPMulticast(group, port, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := func(self mcxid.MCServiceID, bearer Bearer) Config {
		return Config{Self: self, Group: "sip:tg-offnet@mc.example", Bearer: bearer, AnnounceInterval: tm.announce, ControllerTimeout: tm.controllerTimeout, FloorMaxHold: tm.floorMaxHold}
	}
	a, err := NewClient(cfg("sip:a@mc.example", bearerA))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := NewClient(cfg("sip:b@mc.example", bearerB))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	callID, err := a.StartCall(false, false)
	if err != nil {
		t.Fatalf("A.StartCall: %v", err)
	}
	if err := b.Join(); err != nil {
		t.Fatalf("B.Join: %v", err)
	}

	disc := waitForEvent(t, b, EventCallDiscovered, 2*time.Second)
	if disc.CallID != callID || disc.Who != "sip:a@mc.example" {
		t.Fatalf("B discovered %+v, want call %s controlled by A", disc, callID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.RequestFloor(ctx, PriorityNormal); err != nil {
		t.Fatalf("B.RequestFloor: %v", err)
	}
	grant := waitForEvent(t, b, EventFloorGranted, 2*time.Second)
	if grant.Who != "sip:b@mc.example" {
		t.Fatalf("floor granted to %s, want B", grant.Who)
	}
	if holder, _ := a.FloorHolder(); holder != "sip:b@mc.example" {
		t.Fatalf("controller's shadow floor state = %s, want B", holder)
	}

	if err := b.ReleaseFloor(ctx); err != nil {
		t.Fatalf("B.ReleaseFloor: %v", err)
	}
	waitForEvent(t, b, EventFloorIdle, 2*time.Second)

	// The controller (A) can also take the floor on its own call.
	if err := a.RequestFloor(ctx, PriorityNormal); err != nil {
		t.Fatalf("A.RequestFloor: %v", err)
	}
	grant = waitForEvent(t, b, EventFloorGranted, 2*time.Second)
	if grant.Who != "sip:a@mc.example" {
		t.Fatalf("floor granted to %s, want A", grant.Who)
	}
}

// TestLateJoinerDiscoversViaReannouncement: a client that starts
// listening only after the call's first announcement has already gone
// out must still discover it, from a later periodic re-announcement.
func TestLateJoinerDiscoversViaReannouncement(t *testing.T) {
	tm := fastTimings()
	port := sharedPort()
	group, _ := testMulticastAddr()
	bearerA, err := NewUDPMulticast(group, port, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewClient(Config{Self: "sip:a@mc.example", Group: "sip:tg-offnet@mc.example", Bearer: bearerA, AnnounceInterval: tm.announce, ControllerTimeout: tm.controllerTimeout, FloorMaxHold: tm.floorMaxHold})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	callID, err := a.StartCall(false, false)
	if err != nil {
		t.Fatal(err)
	}

	// Let the first announcement (and then some) go out before the late
	// joiner even starts listening.
	time.Sleep(5 * tm.announce)

	bearerC, err := NewUDPMulticast(group, port, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(Config{Self: "sip:c-late@mc.example", Group: "sip:tg-offnet@mc.example", Bearer: bearerC, AnnounceInterval: tm.announce, ControllerTimeout: tm.controllerTimeout, FloorMaxHold: tm.floorMaxHold})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Join(); err != nil {
		t.Fatal(err)
	}

	disc := waitForEvent(t, c, EventCallDiscovered, 2*time.Second)
	if disc.CallID != callID || disc.Who != "sip:a@mc.example" {
		t.Fatalf("late joiner discovered %+v, want call %s controlled by A", disc, callID)
	}
}

// TestEmergencyPreemptsRoutineTalker: B holds the floor at normal
// priority; C raises an emergency alert and must pre-empt B.
func TestEmergencyPreemptsRoutineTalker(t *testing.T) {
	tm := fastTimings()
	port := sharedPort()
	group, _ := testMulticastAddr()
	newBearer := func(t *testing.T) Bearer {
		bearer, err := NewUDPMulticast(group, port, nil)
		if err != nil {
			t.Fatal(err)
		}
		return bearer
	}
	cfg := func(self mcxid.MCServiceID) Config {
		return Config{Self: self, Group: "sip:tg-offnet@mc.example", Bearer: newBearer(t), AnnounceInterval: tm.announce, ControllerTimeout: tm.controllerTimeout, FloorMaxHold: tm.floorMaxHold}
	}
	a, _ := NewClient(cfg("sip:a-controller@mc.example"))
	defer a.Close()
	b, _ := NewClient(cfg("sip:b-routine@mc.example"))
	defer b.Close()
	c, _ := NewClient(cfg("sip:c-emergency@mc.example"))
	defer c.Close()

	if _, err := a.StartCall(false, false); err != nil {
		t.Fatal(err)
	}
	if err := b.Join(); err != nil {
		t.Fatal(err)
	}
	if err := c.Join(); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, b, EventCallDiscovered, 2*time.Second)
	waitForEvent(t, c, EventCallDiscovered, 2*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.RequestFloor(ctx, PriorityNormal); err != nil {
		t.Fatal(err)
	}
	grant := waitForEvent(t, c, EventFloorGranted, 2*time.Second)
	if grant.Who != "sip:b-routine@mc.example" {
		t.Fatalf("routine grant went to %s, want B", grant.Who)
	}

	if err := c.EmergencyAlert(ctx, false); err != nil {
		t.Fatalf("C.EmergencyAlert: %v", err)
	}
	revoked := waitForEvent(t, b, EventFloorRevoked, 2*time.Second)
	if revoked.Who != "sip:b-routine@mc.example" {
		t.Fatalf("revoked = %+v, want B", revoked)
	}
	grant = waitForEvent(t, b, EventFloorGranted, 2*time.Second)
	if grant.Who != "sip:c-emergency@mc.example" || grant.Priority != PriorityEmergency {
		t.Fatalf("pre-emption grant = %+v, want emergency to C", grant)
	}
	if holder, prio := a.FloorHolder(); holder != "sip:c-emergency@mc.example" || prio != PriorityEmergency {
		t.Fatalf("controller shadow state = %s/%s, want C at emergency priority", holder, prio)
	}
}

// TestControllerHandoverSurvivesControllerLeaving: the controller A
// simply goes silent (Close, not a graceful Leave — modelling a radio
// that dropped out of range). The lower-ID surviving peer must take
// over the call-control role, and the call continues (a floor request
// against the new controller still works).
func TestControllerHandoverSurvivesControllerLeaving(t *testing.T) {
	tm := fastTimings()
	port := sharedPort()
	group, _ := testMulticastAddr()
	newBearer := func(t *testing.T) Bearer {
		bearer, err := NewUDPMulticast(group, port, nil)
		if err != nil {
			t.Fatal(err)
		}
		return bearer
	}
	cfg := func(self mcxid.MCServiceID) Config {
		return Config{Self: self, Group: "sip:tg-offnet@mc.example", Bearer: newBearer(t), AnnounceInterval: tm.announce, ControllerTimeout: tm.controllerTimeout, FloorMaxHold: tm.floorMaxHold}
	}
	a, _ := NewClient(cfg("sip:z-controller@mc.example")) // deliberately NOT the lowest ID
	b, _ := NewClient(cfg("sip:m-middle@mc.example"))
	c, _ := NewClient(cfg("sip:a-lowest@mc.example"))
	defer b.Close()
	defer c.Close()

	if _, err := a.StartCall(false, false); err != nil {
		t.Fatal(err)
	}
	if err := b.Join(); err != nil {
		t.Fatal(err)
	}
	if err := c.Join(); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, b, EventCallDiscovered, 2*time.Second)
	waitForEvent(t, c, EventCallDiscovered, 2*time.Second)

	// Let the peers see a couple of rounds of each other's traffic
	// (announcements) so their peer-liveness maps agree before A drops.
	time.Sleep(3 * tm.announce)

	if err := a.Close(); err != nil { // silent departure: no MsgGroupCallEnd
		t.Fatalf("A.Close: %v", err)
	}

	changedB := waitForEvent(t, b, EventControllerChanged, 3*time.Second)
	changedC := waitForEvent(t, c, EventControllerChanged, 3*time.Second)
	if changedB.Who != "sip:a-lowest@mc.example" || changedC.Who != "sip:a-lowest@mc.example" {
		t.Fatalf("new controller = (%s, %s), want the lowest-ID surviving peer sip:a-lowest@mc.example", changedB.Who, changedC.Who)
	}
	if !c.IsController() {
		t.Fatal("sip:a-lowest@mc.example must have taken over the call-control role")
	}
	if b.IsController() {
		t.Fatal("sip:m-middle@mc.example must not have taken over (it is not the lowest surviving ID)")
	}

	// The call survives: a floor request against the new controller
	// still completes.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.RequestFloor(ctx, PriorityNormal); err != nil {
		t.Fatalf("RequestFloor after handover: %v", err)
	}
	grant := waitForEvent(t, b, EventFloorGranted, 2*time.Second)
	if grant.Who != "sip:m-middle@mc.example" {
		t.Fatalf("post-handover grant = %+v, want B", grant)
	}
}
