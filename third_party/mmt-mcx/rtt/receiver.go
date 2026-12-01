// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import (
	"encoding/binary"
	"fmt"
	"sync"
)

// maxTrackedLossRun bounds how many individual sequence numbers
// recoverGap will walk one by one. It is a defensive limit, not a
// value either RFC specifies: a gap this large from a well-behaved
// sender (which never skips a sequence number without also sending a
// packet) means the stream restarted or the sequence space was
// corrupted, not that a few RTT packets were dropped, so it is
// reported as a single consolidated loss rather than walked one
// T140block at a time.
const maxTrackedLossRun = 4096

// ReceiverConfig carries the negotiated payload types. PayloadTypeRED
// 0 means the negotiated stream carries no redundancy (RFC 4103 §7.2's
// "without redundancy" form): Receive then treats every packet as a
// bare text/t140 primary, and no loss recovery is possible — only
// detection.
type ReceiverConfig struct {
	PayloadTypeT140 uint8
	PayloadTypeRED  uint8
}

func (c ReceiverConfig) validate() error {
	if c.PayloadTypeT140 < 96 || c.PayloadTypeT140 > 127 {
		return fmt.Errorf("rtt: text/t140 payload type %d is not dynamic (RFC 3551 §6: 96..127)", c.PayloadTypeT140)
	}
	if c.PayloadTypeRED != 0 {
		if c.PayloadTypeRED < 96 || c.PayloadTypeRED > 127 {
			return fmt.Errorf("rtt: red payload type %d is not dynamic (RFC 3551 §6: 96..127)", c.PayloadTypeRED)
		}
		if c.PayloadTypeRED == c.PayloadTypeT140 {
			return fmt.Errorf("rtt: red and text/t140 payload types must differ")
		}
	}
	return nil
}

// LossEvent reports one contiguous run of RTP sequence numbers whose
// T140block could not be recovered from redundancy. RFC 4103 §5.3
// requires marking each with a missing-text marker rather than
// silently closing the gap; LossEvent is this package's record of
// having done so.
type LossEvent struct {
	FirstSeq, LastSeq uint16
	Count             int
}

// Result is what one Receive call contributed: the text newly
// assembled by it — including any inserted missing-text markers, in
// stream order — and every loss it found.
type Result struct {
	Text string
	Loss []LossEvent
}

// Receiver reassembles the T.140 character stream from a sequence of
// received RTP packets, in RTP sequence-number order: it recovers any
// block a later packet's RFC 2198 redundancy still covers, and reports
// — rather than hides — a genuine, unrecoverable loss by inserting the
// ITU-T T.140 Addendum 1 missing-text marker (RFC 4103 §5.3).
//
// Assumption: packets may be lost but are not assumed to be reordered.
// A packet whose sequence number is not the next expected one and not
// ahead of it is treated as a duplicate or a very late arrival and is
// ignored for reassembly — its own text was already delivered, or
// already declared lost, when the sequence number ahead of it arrived.
// This matches how a single RTP session behaves absent a reordering
// jitter buffer, which is out of this package's transport-agnostic
// scope.
type Receiver struct {
	cfg ReceiverConfig

	mu     sync.Mutex
	dec    Decoder
	buf    Buffer
	have   bool
	expect uint16
	stats  map[string]int
}

// NewReceiver validates cfg and builds a Receiver with an empty buffer.
func NewReceiver(cfg ReceiverConfig) (*Receiver, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &Receiver{cfg: cfg, stats: map[string]int{}}, nil
}

// Text returns everything assembled so far.
func (r *Receiver) Text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

// Receive processes one received RTP packet: it decodes the RFC 2198
// payload (or the bare text/t140 payload when no redundancy was
// negotiated), recovers any gap the packet's redundancy covers,
// applies T.140 control-code semantics, and reports any loss it
// could not recover.
func (r *Receiver) Receive(packet []byte) (Result, error) {
	seq, pt, payload, err := parseRTP(packet)
	if err != nil {
		return Result{}, err
	}
	var blocks []Block
	switch {
	case pt == r.cfg.PayloadTypeT140:
		blocks = []Block{{PayloadType: pt, Data: payload}}
	case r.cfg.PayloadTypeRED != 0 && pt == r.cfg.PayloadTypeRED:
		if blocks, err = DecodeRED(payload); err != nil {
			return Result{}, err
		}
	default:
		return Result{}, fmt.Errorf("rtt: RTP payload type %d matches neither the negotiated text/t140 (%d) nor red (%d)", pt, r.cfg.PayloadTypeT140, r.cfg.PayloadTypeRED)
	}
	if len(blocks) == 0 {
		return Result{}, fmt.Errorf("rtt: RTP packet carries no T140block")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	res := Result{}
	if !r.have {
		r.have, r.expect = true, seq
	}
	switch {
	case seq == r.expect:
		if err := r.apply(blocks[len(blocks)-1].Data, &res); err != nil {
			return res, err
		}
		r.expect++
	case seqGreater(seq, r.expect):
		if err := r.recoverGap(seq, blocks[:len(blocks)-1], &res); err != nil {
			return res, err
		}
		if err := r.apply(blocks[len(blocks)-1].Data, &res); err != nil {
			return res, err
		}
		r.expect = seq + 1
	default:
		r.stats["duplicate_or_late"]++
	}
	return res, nil
}

// apply feeds one T140block's octets through the streaming UTF-8
// decoder and onto the assembled buffer, best-effort: any runes
// decoded before an invalid byte are still applied before the error
// is returned, so one malformed block does not also lose the valid
// characters that preceded it within the same block.
func (r *Receiver) apply(data []byte, res *Result) error {
	runes, err := r.dec.Feed(data)
	if len(runes) > 0 {
		r.buf.Apply(runes)
		res.Text += string(runes)
	}
	return err
}

// recoverGap handles every sequence number strictly between the last
// one delivered and seq (the packet that just arrived): for each, it
// uses redundant — the arrived packet's redundant blocks, oldest
// first, ages len(redundant)..1 relative to seq — when the block's age
// is within what redundancy carried, and otherwise records it as an
// unrecoverable loss (RFC 4103 §5.3) and discards any dangling partial
// UTF-8 sequence the lost block would have completed.
func (r *Receiver) recoverGap(seq uint16, redundant []Block, res *Result) error {
	gap := int(seq - r.expect) // seqGreater(seq, r.expect) already established this is a small forward distance
	if gap > maxTrackedLossRun {
		r.dec.Discard()
		r.buf.InsertMissingTextMarker()
		res.Text += string(MissingTextMarker)
		res.Loss = append(res.Loss, LossEvent{FirstSeq: r.expect, LastSeq: seq - 1, Count: gap})
		r.stats["unrecoverable_blocks"] += gap
		r.stats["loss_runs_consolidated"]++
		return nil
	}
	n := len(redundant)
	var lossStart uint16
	inLoss := false
	flush := func(last uint16) {
		if inLoss {
			res.Loss = append(res.Loss, LossEvent{FirstSeq: lossStart, LastSeq: last, Count: int(last-lossStart) + 1})
			inLoss = false
		}
	}
	for c := r.expect; c != seq; c++ {
		age := int(seq - c)
		if age >= 1 && age <= n {
			flush(c - 1)
			r.stats["recovered_blocks"]++
			if err := r.apply(redundant[n-age].Data, res); err != nil {
				return err
			}
			continue
		}
		r.dec.Discard()
		r.buf.InsertMissingTextMarker()
		res.Text += string(MissingTextMarker)
		r.stats["unrecoverable_blocks"]++
		if !inLoss {
			inLoss, lossStart = true, c
		}
	}
	flush(seq - 1)
	return nil
}

// Stats is an operator snapshot.
func (r *Receiver) Stats() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]any{"expect_seq": r.expect, "assembled_runes": r.buf.Len()}
	for k, v := range r.stats {
		out[k] = v
	}
	return out
}

// seqGreater reports whether a is later than b in RTP sequence-number
// space, tolerant of the 16-bit wraparound (RFC 3550 §5.1).
func seqGreater(a, b uint16) bool { return int16(a-b) > 0 }

// parseRTP parses the fixed RTP header (RFC 3550 §5.1) and, when
// present, skips the CSRC list and the header extension, returning the
// sequence number, payload type and the payload bytes.
func parseRTP(packet []byte) (seq uint16, pt uint8, payload []byte, err error) {
	if len(packet) < rtpHeaderLen || packet[0]>>6 != 2 {
		return 0, 0, nil, fmt.Errorf("rtt: not a valid RTP v2 packet (RFC 3550 §5.1)")
	}
	cc := int(packet[0] & 0x0f)
	hdrLen := rtpHeaderLen + 4*cc
	if len(packet) < hdrLen {
		return 0, 0, nil, fmt.Errorf("rtt: RTP packet truncated in the CSRC list (RFC 3550 §5.1)")
	}
	if packet[0]&0x10 != 0 { // extension bit
		if len(packet) < hdrLen+4 {
			return 0, 0, nil, fmt.Errorf("rtt: RTP packet truncated in the extension header (RFC 3550 §5.1)")
		}
		words := int(binary.BigEndian.Uint16(packet[hdrLen+2 : hdrLen+4]))
		hdrLen += 4 + 4*words
		if len(packet) < hdrLen {
			return 0, 0, nil, fmt.Errorf("rtt: RTP packet truncated in the extension (RFC 3550 §5.1)")
		}
	}
	return binary.BigEndian.Uint16(packet[2:4]), packet[1] & 0x7F, packet[hdrLen:], nil
}
