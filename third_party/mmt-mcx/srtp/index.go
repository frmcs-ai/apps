// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package srtp

// IndexTracker maintains the SRTP rollover counter (ROC) and highest
// received sequence number s_l of one SSRC so that the 48-bit packet
// index i = 2^16 · ROC + SEQ can be estimated for each incoming packet
// exactly as IETF RFC 3711 §3.3.1 prescribes, and advanced only after
// the packet has been authenticated.
//
// The sender side needs the ROC too: Advance on each transmitted
// sequence number keeps ROC in step with the 16-bit SEQ wrapping
// (RFC 3711 §3.3).
type IndexTracker struct {
	roc     uint32
	sL      uint16
	started bool
}

// Estimate returns the ROC estimate v for a packet carrying seq
// (RFC 3711 §3.3.1): with the highest received sequence number s_l,
//
//	if s_l < 32768: v = ROC-1 if seq − s_l > 32768, else ROC
//	else:           v = ROC+1 if s_l − 32768 > seq, else ROC
//
// The first packet of a stream initialises s_l and yields ROC = 0.
func (t *IndexTracker) Estimate(seq uint16) (roc uint32) {
	if !t.started {
		return 0
	}
	if t.sL < 32768 {
		if int(seq)-int(t.sL) > 32768 {
			return t.roc - 1
		}
		return t.roc
	}
	if int(t.sL)-32768 > int(seq) {
		return t.roc + 1
	}
	return t.roc
}

// Commit updates ROC and s_l after a packet with seq authenticated
// under the estimate v (RFC 3711 §3.3.1): if v == ROC and seq > s_l,
// s_l = seq; if v == ROC+1, s_l = seq and ROC = v. A packet older than
// s_l under the same ROC changes nothing.
func (t *IndexTracker) Commit(seq uint16, v uint32) {
	if !t.started {
		t.started, t.sL, t.roc = true, seq, 0
		return
	}
	switch {
	case v == t.roc:
		if seq > t.sL {
			t.sL = seq
		}
	case v == t.roc+1:
		t.sL = seq
		t.roc = v
	}
}

// Advance is the transmitter's counterpart: called with each sequence
// number sent, it increments ROC when SEQ wraps from 65535 to 0
// (RFC 3711 §3.3) and returns the ROC to use for that packet.
func (t *IndexTracker) Advance(seq uint16) (roc uint32) {
	if !t.started {
		t.started, t.sL, t.roc = true, seq, 0
		return 0
	}
	if seq < t.sL && t.sL-seq > 32768 {
		t.roc++
	}
	t.sL = seq
	return t.roc
}

// ROC returns the current rollover counter.
func (t *IndexTracker) ROC() uint32 { return t.roc }
