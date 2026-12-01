// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package srtp

import "testing"

// TestIndexTracker_Receiver walks the RFC 3711 §3.3.1 estimation
// through a wrap of the 16-bit sequence number, including a late
// packet from the previous ROC and a reordered packet.
func TestIndexTracker_Receiver(t *testing.T) {
	var tr IndexTracker
	feed := func(seq uint16, want uint32) {
		t.Helper()
		if v := tr.Estimate(seq); v != want {
			t.Fatalf("seq %d: estimate %d, want %d (roc=%d s_l=%d)", seq, v, want, tr.roc, tr.sL)
		}
		tr.Commit(seq, tr.Estimate(seq))
	}
	feed(65000, 0)
	feed(65500, 0)
	feed(65535, 0)
	feed(0, 1) // wrap
	feed(5, 1)
	feed(65534, 0) // late packet from before the wrap
	if tr.ROC() != 1 || tr.sL != 5 {
		t.Fatalf("roc/s_l after late packet = %d/%d, want 1/5", tr.ROC(), tr.sL)
	}
	feed(3, 1) // reordered within the current ROC: s_l unchanged
	if tr.sL != 5 {
		t.Fatalf("s_l = %d, want 5", tr.sL)
	}
	// A forward jump of more than 32768 within one ROC would be read
	// as a packet from the previous ROC (RFC 3711 §3.3.1), so advance
	// in two steps before the next wrap.
	feed(20000, 1)
	feed(40000, 1)
	feed(2, 2) // second wrap
	if tr.ROC() != 2 {
		t.Fatalf("roc = %d, want 2", tr.ROC())
	}
}

// TestIndexTracker_Sender pins the transmitter's ROC increment on the
// 65535 → 0 wrap (RFC 3711 §3.3).
func TestIndexTracker_Sender(t *testing.T) {
	var tr IndexTracker
	seq := uint16(65530)
	for i := 0; i < 10; i++ {
		roc := tr.Advance(seq)
		want := uint32(0)
		if seq < 65530 {
			want = 1
		}
		if roc != want {
			t.Fatalf("seq %d: roc %d, want %d", seq, roc, want)
		}
		seq++
	}
}
