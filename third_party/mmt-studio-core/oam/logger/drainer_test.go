// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// captureSink is a test sink that records every batch it receives.
type captureSink struct {
	mu      sync.Mutex
	batches int
	entries []Entry
}

func (s *captureSink) Name() string { return "test-capture" }
func (s *captureSink) Emit(batch []*Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches++
	for _, e := range batch {
		s.entries = append(s.entries, *e) // copy
	}
}
func (s *captureSink) Flush() error { return nil }
func (s *captureSink) Close() error { return nil }

// TestRingDropOldest exercises the drop-oldest overflow policy. We
// fill the ring beyond capacity, then drain. Drops() must reflect
// every overwrite; the surviving entries must be the MOST RECENT N.
func TestRingDropOldest(t *testing.T) {
	r := newRingBuf(4)
	for i := 0; i < 7; i++ {
		e := &Entry{Seq: int64(i)}
		if evicted := r.Enqueue(e); evicted != nil {
			// drop-oldest path — evicted is the entry we
			// overwrote. Confirm Seq matches expectation: when
			// inserting i=4, we evict Seq=0; i=5 evicts Seq=1;
			// i=6 evicts Seq=2.
			wantEvictedSeq := int64(i - 4)
			if evicted.Seq != wantEvictedSeq {
				t.Errorf("i=%d: evicted.Seq=%d, want %d", i, evicted.Seq, wantEvictedSeq)
			}
		}
	}
	if r.Drops() != 3 {
		t.Errorf("Drops()=%d, want 3", r.Drops())
	}
	dst := r.PopBatch(8, nil)
	if len(dst) != 4 {
		t.Fatalf("PopBatch got %d, want 4", len(dst))
	}
	wantSeqs := []int64{3, 4, 5, 6}
	for i, e := range dst {
		if e.Seq != wantSeqs[i] {
			t.Errorf("dst[%d].Seq=%d, want %d", i, e.Seq, wantSeqs[i])
		}
	}
}

// TestDrainerFlushBarrier asserts that Flush() blocks until every
// in-flight entry has been Emit'd to every registered sink. Without
// the barrier, a Flush call could return before the drainer's tick
// processes the ring.
func TestDrainerFlushBarrier(t *testing.T) {
	ring := newRingBuf(64)
	d := newDrainer(ring)
	cap := &captureSink{}
	d.registerSink(cap)
	d.start()
	t.Cleanup(func() { d.stop(time.Second) })

	for i := 0; i < 10; i++ {
		e := &Entry{Seq: int64(i + 1), Message: "x"}
		ring.Enqueue(e)
	}
	if err := d.flush(time.Second); err != nil {
		t.Fatalf("flush: %v", err)
	}
	cap.mu.Lock()
	got := len(cap.entries)
	cap.mu.Unlock()
	if got != 10 {
		t.Errorf("after Flush, captured=%d, want 10", got)
	}
}

// TestDrainerSinkPanicAutoUnregister proves a buggy Sink.Emit panic
// doesn't kill the drainer pipeline — the sink is auto-unregistered
// and the others continue.
func TestDrainerSinkPanicAutoUnregister(t *testing.T) {
	ring := newRingBuf(16)
	d := newDrainer(ring)

	good := &captureSink{}
	bad := &panicSink{}
	d.registerSink(bad)
	d.registerSink(good)
	d.start()
	t.Cleanup(func() { d.stop(time.Second) })

	ring.Enqueue(&Entry{Seq: 1, Message: "first"})
	if err := d.flush(time.Second); err != nil {
		t.Fatalf("flush 1: %v", err)
	}

	// After the panic, bad should be unregistered.
	d.mu.RLock()
	sinks := append([]Sink{}, d.sinks...)
	d.mu.RUnlock()
	for _, s := range sinks {
		if s.Name() == "panic" {
			t.Errorf("panic sink should have been auto-unregistered")
		}
	}

	ring.Enqueue(&Entry{Seq: 2, Message: "second"})
	if err := d.flush(time.Second); err != nil {
		t.Fatalf("flush 2: %v", err)
	}
	good.mu.Lock()
	defer good.mu.Unlock()
	if len(good.entries) < 1 {
		t.Errorf("good sink should have captured entries; got %d", len(good.entries))
	}
}

type panicSink struct{}

func (p *panicSink) Name() string         { return "panic" }
func (p *panicSink) Emit(_ []*Entry)      { panic("intentional test panic") }
func (p *panicSink) Flush() error         { return nil }
func (p *panicSink) Close() error         { return nil }

// TestEnqueueAssignSeqMonotonic proves that EnqueueAssign stamps Seq
// AND inserts under one critical section, so concurrent producers can
// never produce out-of-order Seq insertions. Without this, a fast
// producer that took a high seq could insert BEFORE a slower producer
// holding a lower seq — drop detection still works but the file
// reads non-chronologically.
//
// Regression for the run that showed "seqs 87 → 89 → 92 → 88 → 93"
// when 4 UEs registered in parallel.
func TestEnqueueAssignSeqMonotonic(t *testing.T) {
	r := newRingBuf(8192)
	var seqCtr atomic.Int64

	const producers = 8
	const perProducer = 500
	var wg sync.WaitGroup
	wg.Add(producers)
	for p := 0; p < producers; p++ {
		go func() {
			defer wg.Done()
			for i := 0; i < perProducer; i++ {
				e := &Entry{Message: "x"}
				if evicted := r.EnqueueAssign(e, &seqCtr); evicted != nil {
					t.Errorf("unexpected eviction; ring should be sized to fit")
				}
			}
		}()
	}
	wg.Wait()

	dst := r.PopBatch(producers*perProducer, nil)
	if len(dst) != producers*perProducer {
		t.Fatalf("PopBatch got %d, want %d", len(dst), producers*perProducer)
	}
	for i := 1; i < len(dst); i++ {
		if dst[i].Seq <= dst[i-1].Seq {
			t.Fatalf("non-monotone insertion at i=%d: dst[%d].Seq=%d, dst[%d].Seq=%d",
				i, i-1, dst[i-1].Seq, i, dst[i].Seq)
		}
	}
}

// TestDropsCounterReachesPublic confirms the public Drops() reflects
// drop-oldest counts when the ring overflows.
func TestDropsCounterReachesPublic(t *testing.T) {
	// Force a tiny ring by reaching into the package-level state.
	// The default ring is 4096 — too big for a unit test to overflow.
	prev := logRing
	logRing = newRingBuf(4)
	t.Cleanup(func() { logRing = prev })

	for i := 0; i < 8; i++ {
		_ = logRing.Enqueue(&Entry{Seq: int64(i)})
	}
	if got := Drops(); got != 4 {
		t.Errorf("Drops()=%d, want 4 (8 inserts into a cap-4 ring)", got)
	}
}
