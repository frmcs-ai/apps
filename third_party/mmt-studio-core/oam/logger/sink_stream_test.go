// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"sync/atomic"
	"testing"
	"time"
)

// TestStreamSubscribeBroadcast covers the happy path: subscribe,
// log a few lines, receive each on the subscription channel.
func TestStreamSubscribeBroadcast(t *testing.T) {
	ClearBuffer()
	sub := SubscribeStream()
	defer sub.Close()

	log := Get("test.stream")
	go func() {
		// Tiny delay so the goroutine yields and the test reader
		// gets to await before logs fire — not strictly needed (the
		// channel is buffered) but makes the test's intent clear.
		time.Sleep(2 * time.Millisecond)
		for i := 0; i < 4; i++ {
			log.Info("entry", "i", i)
		}
	}()

	var got int32
	timeout := time.After(2 * time.Second)
loop:
	for atomic.LoadInt32(&got) < 4 {
		select {
		case e, ok := <-sub.C:
			if !ok {
				break loop
			}
			if e.Level != "INFO" || e.Module != "mmt-core.test.stream" {
				t.Errorf("entry shape wrong: %+v", e)
			}
			atomic.AddInt32(&got, 1)
		case <-timeout:
			t.Fatalf("timed out after %d entries", got)
		}
	}
	if got != 4 {
		t.Errorf("got %d entries, want 4", got)
	}
}

// TestStreamDropOnFullSubscriber proves a slow subscriber (channel
// not drained) doesn't backpressure the drainer — its Dropped()
// counter bumps and the broadcast continues.
func TestStreamDropOnFullSubscriber(t *testing.T) {
	ss := newStreamSink()
	sub := ss.subscribe()
	defer sub.Close()

	// Push streamChanCap+50 entries. Channel only buffers
	// streamChanCap, so 50 must drop.
	const extra = 50
	batch := make([]*Entry, streamChanCap+extra)
	for i := range batch {
		batch[i] = &Entry{Seq: int64(i + 1)}
	}
	ss.Emit(batch)

	if got := sub.Dropped(); got != extra {
		t.Errorf("Dropped()=%d, want %d", got, extra)
	}
	// Channel itself should hold streamChanCap entries.
	if n := len(sub.C); n != streamChanCap {
		t.Errorf("channel len=%d, want %d", n, streamChanCap)
	}
}
