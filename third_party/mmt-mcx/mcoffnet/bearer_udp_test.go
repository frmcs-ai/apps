// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// testMulticastAddr returns a fresh administratively-scoped multicast
// group and port for each caller, so bench-transport tests never
// collide with each other or with a stale socket from a previous run.
var testGroupCounter int32

func testMulticastAddr() (string, int) {
	n := atomic.AddInt32(&testGroupCounter, 1)
	return "239.192.77.1", 40000 + int(n)
}

func TestUDPMulticastRejectsNonMulticastAddress(t *testing.T) {
	if _, err := NewUDPMulticast("10.0.0.1", 12345, nil); err == nil {
		t.Fatal("a unicast address must be refused")
	}
	if _, err := NewUDPMulticast("not-an-ip", 12345, nil); err == nil {
		t.Fatal("a malformed address must be refused")
	}
	if _, err := NewUDPMulticast("239.192.0.1", 0, nil); err == nil {
		t.Fatal("port 0 must be refused")
	}
}

// TestUDPMulticastTwoPeersExchangeFrames proves the bench transport
// itself: two independently constructed UDPMulticast bearers on the
// same group and port send and receive each other's frames.
func TestUDPMulticastTwoPeersExchangeFrames(t *testing.T) {
	group, port := testMulticastAddr()
	a, err := NewUDPMulticast(group, port, nil)
	if err != nil {
		t.Fatalf("peer A join: %v", err)
	}
	defer a.Close()
	b, err := NewUDPMulticast(group, port, nil)
	if err != nil {
		t.Fatalf("peer B join: %v", err)
	}
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go func() {
		time.Sleep(100 * time.Millisecond)
		if err := a.Send(ctx, []byte("hello-from-A")); err != nil {
			t.Errorf("A.Send: %v", err)
		}
	}()

	frame, err := b.Recv(ctx)
	if err != nil {
		t.Fatalf("B.Recv: %v", err)
	}
	if string(frame) != "hello-from-A" {
		t.Fatalf("B received %q, want %q", frame, "hello-from-A")
	}

	statusA := a.Status()
	if statusA["deployed"] != true {
		t.Fatalf("Status()[deployed] = %v, want true", statusA["deployed"])
	}
}

func TestUDPMulticastRecvHonoursContextCancellation(t *testing.T) {
	group, port := testMulticastAddr()
	a, err := NewUDPMulticast(group, port, nil)
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := a.Recv(ctx); err == nil {
		t.Fatal("Recv with nothing sent must return an error once ctx is done")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Recv took %v to honour a 200ms context deadline", elapsed)
	}
}
