// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import (
	cryptorand "crypto/rand"
	"encoding/binary"
	"fmt"
	"sync"
	"time"
	"unicode/utf8"
)

// TransmissionInterval is the buffering time RFC 4103 §5.1 recommends
// "when the application or end-to-end network conditions are not
// known to require another value". A caller drives Sender.Tick from
// its own timer no more often than this, so a burst of keystrokes is
// coalesced into one RTP packet instead of one packet per character.
const TransmissionInterval = 300 * time.Millisecond

// ClockRate is the RTP clock frequency RFC 4103 §3.5 fixes for
// text/t140: "A clock frequency of 1000 Hz MUST be used." One RTP
// timestamp tick is one millisecond of wall-clock time.
const ClockRate = 1000

// rtpHeaderLen is the fixed RTP header (RFC 3550 §5.1); Sender never
// adds CSRCs or a header extension, so its packets are always exactly
// this many octets of header.
const rtpHeaderLen = 12

// SenderConfig carries the values RFC 4103 negotiation fixes for one
// direction of one RTT stream. Nothing here is defaulted: an
// unnegotiated payload type or redundancy level is a caller error to
// be surfaced, never a guess this package would have to make on the
// caller's behalf.
type SenderConfig struct {
	// PayloadTypeT140 is the negotiated dynamic PT for text/t140 (RFC
	// 3551 §6: 96..127).
	PayloadTypeT140 uint8
	// PayloadTypeRED is the negotiated dynamic PT for the RFC 2198 red
	// wrapper. 0 sends every packet as plain text/t140 with no
	// redundancy at all (RFC 4103 §7.2's "without redundancy" form is
	// legal SDP, but it throws away the entire reason RTT survives a
	// lossy link — a caller must set this deliberately, not by
	// omission).
	PayloadTypeRED uint8
	// Generations is how many previous primary blocks accompany the
	// new one as RFC 2198 redundancy. RFC 4103 §4: "the original text
	// and two redundant generations SHOULD be transmitted if the
	// application or end-to-end conditions do not call for other
	// levels" — 2 is the spec's recommended value, not a default this
	// package silently applies; the caller states it.
	Generations int
	// SSRC, when non-zero, is used instead of a random one — e.g. an
	// SSRC assigned by a floor/transmission-control server.
	SSRC uint32
	// MaxPacketBytes bounds the RTP packet (header + payload) Tick may
	// build. A packet that would exceed it is refused with an error,
	// never silently truncated: dropping characters from an
	// accessibility and emergency-calling channel is exactly the
	// failure mode redundancy exists to prevent, and truncation would
	// reintroduce it at the sender instead of the network.
	MaxPacketBytes int
	// Now is the clock; nil means time.Now. The RTP timestamp tracks
	// elapsed wall-clock time at the 1000 Hz rate §3.5 fixes, so it
	// keeps advancing correctly across an idle gap in which Tick sends
	// nothing.
	Now func() time.Time
}

func (c *SenderConfig) validate() error {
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
		if c.Generations < 1 {
			return fmt.Errorf("rtt: a red payload type is configured but Generations is %d; RFC 4103 §4 redundancy needs at least 1 generation, or configure no red payload type at all", c.Generations)
		}
	} else if c.Generations != 0 {
		return fmt.Errorf("rtt: Generations is %d but no red payload type is configured; redundancy needs the RFC 2198 red payload type negotiated in SDP", c.Generations)
	}
	if c.MaxPacketBytes <= rtpHeaderLen {
		return fmt.Errorf("rtt: MaxPacketBytes %d leaves no room for a T.140 payload beyond the %d-octet RTP header", c.MaxPacketBytes, rtpHeaderLen)
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return nil
}

// historyBlock is one previously transmitted primary block, kept only
// long enough to be offered as redundancy in later packets.
type historyBlock struct {
	ts   uint32
	data []byte
}

// Sender buffers characters typed by the local user — real-time text
// is conventionally sent character by character, not line by line —
// and, once per Tick, emits one RFC 4103 RTP packet carrying whatever
// is pending as the primary T140block plus up to Generations previous
// primaries as RFC 2198 redundancy.
//
// Sender opens no socket: Tick returns the packet's wire octets and
// the caller sends them, matching this package's transport-agnostic
// scope (see doc.go).
type Sender struct {
	cfg SenderConfig

	mu          sync.Mutex
	pending     []byte
	history     []historyBlock // most recent first, length <= cfg.Generations
	seq         uint16
	ssrc        uint32
	start       time.Time
	sentAny     bool
	idlePending bool // set by a Tick that found nothing to send; the *next* real send then carries Marker=1 (§3.5)
	stats       map[string]int
}

// NewSender validates cfg and builds a Sender with a random initial
// sequence number and, unless cfg.SSRC is set, a random SSRC (RFC 3550
// §8: chosen randomly, never zero).
func NewSender(cfg SenderConfig) (*Sender, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	ssrc, seq, err := randomIdentifiers()
	if err != nil {
		return nil, err
	}
	if cfg.SSRC != 0 {
		ssrc = cfg.SSRC
	}
	return &Sender{cfg: cfg, seq: seq, ssrc: ssrc, start: cfg.Now(), idlePending: true, stats: map[string]int{}}, nil
}

// randomIdentifiers draws a non-zero SSRC and an initial sequence
// number from the CSPRNG (RFC 3550 §5.1, §8).
func randomIdentifiers() (uint32, uint16, error) {
	var b [6]byte
	for {
		if _, err := cryptorand.Read(b[:]); err != nil {
			return 0, 0, fmt.Errorf("rtt: random SSRC/sequence: %w", err)
		}
		ssrc := binary.BigEndian.Uint32(b[:4])
		if ssrc != 0 {
			return ssrc, binary.BigEndian.Uint16(b[4:]), nil
		}
	}
}

// SSRC is the stream's synchronisation source.
func (s *Sender) SSRC() uint32 { return s.ssrc }

// TypeText appends locally typed text to the buffer the next Tick
// flushes. text must be valid UTF-8 (ITU-T T.140 clause 8, RFC 3629):
// an invalid byte is refused here, at the point the caller can still
// say what went wrong, rather than sent downstream for a receiver to
// guess at repairing.
func (s *Sender) TypeText(text string) error {
	if !utf8.ValidString(text) {
		return fmt.Errorf("rtt: typed text is not valid UTF-8 (ITU-T T.140 clause 8, RFC 3629)")
	}
	if text == "" {
		return nil
	}
	s.mu.Lock()
	s.pending = append(s.pending, text...)
	s.mu.Unlock()
	return nil
}

// Pending reports how many octets are buffered awaiting the next Tick.
func (s *Sender) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

// Tick builds and returns the next RTP packet. The caller must call
// Tick roughly every TransmissionInterval regardless of whether
// TypeText was called in between: a call that finds nothing pending
// costs nothing but correctly records the idle period, so the next
// real packet gets Marker=1 ("the first packet after an idle period",
// RFC 4103 §3.5) — RFC 4103 does not require a packet on every
// interval, only that new text go out promptly, so an idle period
// sends no packets at all rather than an empty one.
func (s *Sender) Tick() (packet []byte, sent bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) == 0 {
		s.idlePending = true
		return nil, false, nil
	}
	// primary is not cleared from s.pending yet, and none of seq,
	// history or the idle/marker state is mutated yet either: every
	// error return below must leave the Sender exactly as it was, so
	// the caller can fix the problem (widen MaxPacketBytes, send more
	// often) and retry Tick without having lost what was typed.
	primary := s.pending
	ts := uint32(s.cfg.Now().Sub(s.start) / time.Millisecond) // ClockRate ticks == milliseconds (§3.5)

	payload := primary
	pt := s.cfg.PayloadTypeT140
	if s.cfg.PayloadTypeRED != 0 {
		blocks := make([]Block, 0, len(s.history)+1)
		for i := len(s.history) - 1; i >= 0; i-- { // oldest first (RFC 2198 §3 header order)
			h := s.history[i]
			blocks = append(blocks, Block{PayloadType: s.cfg.PayloadTypeT140, TimestampOffset: ts - h.ts, Data: h.data})
		}
		blocks = append(blocks, Block{PayloadType: s.cfg.PayloadTypeT140, Data: primary})
		enc, err := EncodeRED(blocks)
		if err != nil {
			return nil, false, err
		}
		payload = enc
		pt = s.cfg.PayloadTypeRED
	}
	if rtpHeaderLen+len(payload) > s.cfg.MaxPacketBytes {
		return nil, false, fmt.Errorf("rtt: packet of %d octets exceeds MaxPacketBytes %d; typed text must be sent, not truncated — reduce Generations, shorten the typed burst, or raise MaxPacketBytes",
			rtpHeaderLen+len(payload), s.cfg.MaxPacketBytes)
	}

	// Every check has passed: commit the state that makes this packet
	// irreversible (the text leaves the pending buffer for good).
	s.pending = nil
	marker := s.idlePending || !s.sentAny
	s.idlePending = false
	s.sentAny = true
	s.seq++
	seq := s.seq

	pkt := make([]byte, rtpHeaderLen+len(payload))
	pkt[0] = 0x80 // V=2, P=0, X=0, CC=0 (RFC 3550 §5.1)
	if marker {
		pkt[1] = 0x80 | pt
	} else {
		pkt[1] = pt
	}
	binary.BigEndian.PutUint16(pkt[2:4], seq)
	binary.BigEndian.PutUint32(pkt[4:8], ts)
	binary.BigEndian.PutUint32(pkt[8:12], s.ssrc)
	copy(pkt[12:], payload)

	if s.cfg.Generations > 0 {
		s.history = append([]historyBlock{{ts: ts, data: primary}}, s.history...)
		if len(s.history) > s.cfg.Generations {
			s.history = s.history[:s.cfg.Generations]
		}
	}
	s.stats["packets_sent"]++
	s.stats["primary_bytes_sent"] += len(primary)
	return pkt, true, nil
}

// Stats is an operator snapshot.
func (s *Sender) Stats() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]any{"ssrc": s.ssrc, "seq": s.seq, "pending_bytes": len(s.pending), "history_generations": len(s.history)}
	for k, v := range s.stats {
		out[k] = v
	}
	return out
}
