// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"bytes"
	"encoding/binary"
	"time"
)

// The canonical encoding exists because the chain digest has to be
// reproducible by a reader that did not write the entry. JSON is not
// suitable for that: key order, whitespace, numeric formatting and
// the time-zone offset a time.Time was marshalled in are all free
// choices of the encoder, and any of them changing would invalidate
// every digest already written.
//
// The encoding is a flat sequence of (tag, value) pairs, each written
// as uvarint(len(tag)) || tag || uvarint(len(value)) || value. It is
// injective: length prefixes on both halves mean no two distinct
// field sequences can produce the same bytes, so an entry cannot be
// re-arranged into a different entry with the same digest.
//
// Times are encoded as seconds-since-epoch and nanoseconds taken in
// UTC, which makes the digest independent of the time.Time location
// and of the monotonic reading time.Now attaches — both of which are
// lost when an entry round-trips through the store, and neither of
// which may therefore be allowed to affect the digest.
type canon struct{ buf bytes.Buffer }

func (c *canon) writeLen(n int) {
	var scratch [binary.MaxVarintLen64]byte
	c.buf.Write(scratch[:binary.PutUvarint(scratch[:], uint64(n))])
}

func (c *canon) field(tag string, value []byte) {
	c.writeLen(len(tag))
	c.buf.WriteString(tag)
	c.writeLen(len(value))
	c.buf.Write(value)
}

func (c *canon) str(tag, v string) { c.field(tag, []byte(v)) }

func (c *canon) bin(tag string, v []byte) { c.field(tag, v) }

func (c *canon) u64(tag string, v uint64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	c.field(tag, b[:])
}

func (c *canon) i64(tag string, v int64) { c.u64(tag, uint64(v)) }

func (c *canon) ts(tag string, t time.Time) {
	u := t.UTC()
	var b [12]byte
	binary.BigEndian.PutUint64(b[:8], uint64(u.Unix()))
	binary.BigEndian.PutUint32(b[8:], uint32(u.Nanosecond()))
	c.field(tag, b[:])
}

// nested writes a sub-encoding as one length-prefixed value, so that
// structure is preserved rather than flattened into the parent where
// two different shapes could collide.
func (c *canon) nested(tag string, f func(sub *canon)) {
	sub := new(canon)
	f(sub)
	c.field(tag, sub.bytes())
}

// list writes a count followed by each element, so that removing an
// element cannot be disguised by adding another.
func (c *canon) list(tag string, n int, f func(i int, sub *canon)) {
	c.nested(tag, func(sub *canon) {
		sub.u64("count", uint64(n))
		for i := 0; i < n; i++ {
			sub.nested("item", func(elem *canon) { f(i, elem) })
		}
	})
}

func (c *canon) bytes() []byte { return c.buf.Bytes() }

// canonRecord encodes every field of a Record. Every field of the
// struct must appear here; one that does not is a field an editor
// could change without breaking the chain.
func canonRecord(r Record, c *canon) {
	c.str("class", string(r.Class))
	c.str("service", string(r.Service))
	c.str("kind", string(r.Kind))
	c.str("sessionId", r.SessionID)
	c.str("groupId", string(r.GroupID))
	c.list("participants", len(r.Participants), func(i int, sub *canon) {
		p := r.Participants[i]
		sub.str("mcServiceId", string(p.MCServiceID))
		sub.str("mcId", string(p.MCID))
		sub.str("functionalAlias", string(p.FunctionalAlias))
		sub.str("role", string(p.Role))
		sub.ts("joinedAt", p.JoinedAt)
		sub.ts("leftAt", p.LeftAt)
	})
	c.ts("startTime", r.StartTime)
	c.ts("endTime", r.EndTime)
	c.str("clockSource", string(r.ClockSource))
	c.str("controlProtocol", string(r.ControlProtocol))
	c.list("transitions", len(r.Transitions), func(i int, sub *canon) {
		t := r.Transitions[i]
		sub.ts("at", t.At)
		sub.u64("subtype", uint64(t.Subtype))
		sub.str("mcServiceId", string(t.MCServiceID))
	})
	c.str("mediaCapture", string(r.MediaCapture))
	if r.Media == nil {
		// Distinguished from a present-but-empty reference by the tag
		// itself, so a nil media reference cannot be swapped for a
		// zero-valued one.
		c.str("media", "absent")
	} else {
		c.nested("media", func(sub *canon) {
			sub.str("uri", r.Media.URI)
			sub.bin("digest", r.Media.Digest)
			sub.i64("sizeBytes", r.Media.SizeBytes)
			sub.str("protection", string(r.Media.Protection))
		})
	}
	c.str("recordedBy", r.RecordedBy)
}

// canonTombstone encodes every field of a Tombstone, for the same
// reason canonRecord does.
func canonTombstone(t Tombstone, c *canon) {
	c.u64("recordIndex", t.RecordIndex)
	c.bin("recordDigest", t.RecordDigest)
	c.str("class", string(t.Class))
	c.str("disposition", string(t.Disposition))
	c.str("policyAuthority", t.PolicyAuthority)
	c.ts("policyExpiresAt", t.PolicyExpiresAt)
	c.str("disposedBy", t.DisposedBy)
	c.str("reason", t.Reason)
}
