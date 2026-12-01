// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// entrySchema is written into every entry and covered by its
	// digest, so a log written by a future incompatible version of
	// this package cannot be read as if it were this one.
	entrySchema = "frmcs-mcrecord-chain/v1"
	// digestDomain separates this package's digests from any other
	// SHA-256 in the estate, so a digest computed elsewhere can never
	// be presented as a chain digest.
	digestDomain = "frmcs-mcrecord-entry/v1\x00"
	// genesisSeed is hashed to produce the predecessor digest of the
	// first entry. Deriving it from the schema rather than using an
	// all-zero digest means the head of one chain cannot be spliced
	// onto the front of a chain of a different schema.
	genesisSeed = "frmcs-mcrecord-genesis/v1"
	digestLen   = sha256.Size
)

// EntryKind distinguishes what an entry records.
type EntryKind string

const (
	// KindRecording is a recorded session.
	KindRecording EntryKind = "recording"
	// KindDisposition is a tombstone: a record was disposed of under
	// a retention policy. The recording entry it refers to stays in
	// the chain, because removing it would break the chain and a
	// chain with a hole in it is not a chain of custody.
	KindDisposition EntryKind = "disposition"
)

// Entry is one link of the chain.
//
// Index is stored, not merely implied by position, so that removing
// an entry is detectable even in the degenerate case where an editor
// also repaired the predecessor digests: the stored index and the
// actual position diverge from the removal point onwards.
type Entry struct {
	Schema string    `json:"schema"`
	Index  uint64    `json:"index"`
	Kind   EntryKind `json:"kind"`
	// RecordedAt is when this entry was appended to the chain. It is
	// the custody time and is distinct from the session times inside
	// the record, which are when the traffic happened.
	RecordedAt time.Time `json:"recordedAt"`
	// PrevDigest is the digest of the preceding entry, or the genesis
	// digest for index 0.
	PrevDigest []byte `json:"prevDigest"`
	// Digest is the digest of this entry including PrevDigest.
	Digest []byte `json:"digest"`
	// Record is set exactly when Kind is KindRecording.
	Record *Record `json:"record,omitempty"`
	// Tombstone is set exactly when Kind is KindDisposition.
	Tombstone *Tombstone `json:"tombstone,omitempty"`
}

// Tombstone names what was disposed of and under which policy.
//
// RecordDigest pins the disposal to one specific entry: naming the
// index alone would leave the tombstone pointing at whatever now sits
// at that index if the log were re-indexed.
type Tombstone struct {
	RecordIndex     uint64      `json:"recordIndex"`
	RecordDigest    []byte      `json:"recordDigest"`
	Class           Class       `json:"class"`
	Disposition     Disposition `json:"disposition"`
	PolicyAuthority string      `json:"policyAuthority"`
	PolicyExpiresAt time.Time   `json:"policyExpiresAt"`
	DisposedBy      string      `json:"disposedBy"`
	Reason          string      `json:"reason"`
}

// GenesisDigest returns the predecessor digest of the first entry of
// every chain this package produces.
func GenesisDigest() []byte {
	sum := sha256.Sum256([]byte(genesisSeed))
	return sum[:]
}

// entryDigest recomputes an entry's digest from its content. The
// entry's own Digest field is deliberately not an input, so that
// recomputation is independent of what was stored.
func entryDigest(e Entry) []byte {
	c := new(canon)
	c.str("schema", e.Schema)
	c.u64("index", e.Index)
	c.str("kind", string(e.Kind))
	c.ts("recordedAt", e.RecordedAt)
	c.bin("prevDigest", e.PrevDigest)
	if e.Record == nil {
		c.str("record", "absent")
	} else {
		c.nested("record", func(sub *canon) { canonRecord(*e.Record, sub) })
	}
	if e.Tombstone == nil {
		c.str("tombstone", "absent")
	} else {
		c.nested("tombstone", func(sub *canon) { canonTombstone(*e.Tombstone, sub) })
	}
	h := sha256.New()
	h.Write([]byte(digestDomain))
	h.Write(c.bytes())
	return h.Sum(nil)
}

// clone deep-copies an entry so a caller cannot reach into a chain's
// state through a returned pointer.
func (e Entry) clone() Entry {
	out := e
	out.PrevDigest = append([]byte(nil), e.PrevDigest...)
	out.Digest = append([]byte(nil), e.Digest...)
	if e.Record != nil {
		rec := e.Record.clone()
		out.Record = &rec
	}
	if e.Tombstone != nil {
		tomb := *e.Tombstone
		tomb.RecordDigest = append([]byte(nil), e.Tombstone.RecordDigest...)
		out.Tombstone = &tomb
	}
	return out
}

// VerifyEntries re-walks a chain and reports the index of the FIRST
// entry that does not verify, together with an error naming what is
// wrong with it. It returns -1 and a nil error when the whole chain
// verifies, including for an empty chain.
//
// The returned index is a position in the supplied slice, not the
// Index field of the offending entry: when an entry has been removed,
// the two no longer agree, and the position is what a reader needs in
// order to look at the right line of the log.
//
// Truncation of the tail is NOT detected: entries removed from the
// end leave a shorter chain in which every remaining link is intact.
// Detecting that requires comparing Head against a digest witnessed
// outside this log, which is a deployment responsibility this package
// does not discharge.
func VerifyEntries(entries []Entry) (int, error) {
	prev := GenesisDigest()
	for i, e := range entries {
		if err := verifyEntryAt(i, e, prev); err != nil {
			return i, err
		}
		prev = e.Digest
	}
	return -1, nil
}

func verifyEntryAt(pos int, e Entry, prev []byte) error {
	if e.Schema != entrySchema {
		return fmt.Errorf("mcrecord: entry %d has schema %q, expected %q", pos, e.Schema, entrySchema)
	}
	if e.Index != uint64(pos) {
		return fmt.Errorf("mcrecord: entry at position %d carries index %d; an entry has been removed or re-ordered", pos, e.Index)
	}
	if len(e.PrevDigest) != digestLen {
		return fmt.Errorf("mcrecord: entry %d predecessor digest is %d bytes, expected %d", pos, len(e.PrevDigest), digestLen)
	}
	if !bytes.Equal(e.PrevDigest, prev) {
		return fmt.Errorf("mcrecord: entry %d does not chain to its predecessor: predecessor digest %x, recorded %x", pos, prev, e.PrevDigest)
	}
	switch e.Kind {
	case KindRecording:
		if e.Record == nil {
			return fmt.Errorf("mcrecord: entry %d is a recording but carries no record", pos)
		}
		if e.Tombstone != nil {
			return fmt.Errorf("mcrecord: entry %d is a recording but also carries a tombstone", pos)
		}
	case KindDisposition:
		if e.Tombstone == nil {
			return fmt.Errorf("mcrecord: entry %d is a disposition but carries no tombstone", pos)
		}
		if e.Record != nil {
			return fmt.Errorf("mcrecord: entry %d is a disposition but also carries a record", pos)
		}
	default:
		return fmt.Errorf("mcrecord: entry %d has unknown kind %q", pos, string(e.Kind))
	}
	want := entryDigest(e)
	if !bytes.Equal(e.Digest, want) {
		return fmt.Errorf("mcrecord: entry %d digest %x does not match its content, which hashes to %x", pos, e.Digest, want)
	}
	return nil
}

// Chain is an in-memory append-only hash chain of entries, bound to
// the retention policy set that governs what may be appended to it.
//
// A Chain holds no storage of its own; a caller that wants the chain
// to survive the process writes each returned Entry to a Store.
type Chain struct {
	mu       sync.Mutex
	policies *PolicySet
	entries  []Entry
}

// NewChain returns an empty chain governed by the supplied policy
// set. The policy set is required: a record whose class has no
// retention policy could never be disposed of, so this package
// refuses to accept it rather than accumulating records nobody can
// lawfully keep or destroy.
func NewChain(policies *PolicySet) (*Chain, error) {
	if policies == nil {
		return nil, fmt.Errorf("mcrecord: a retention policy set is required to open a chain")
	}
	return &Chain{policies: policies}, nil
}

// LoadChain adopts existing entries after verifying them, and reports
// the position of the first break if there is one.
func LoadChain(policies *PolicySet, entries []Entry) (*Chain, error) {
	c, err := NewChain(policies)
	if err != nil {
		return nil, err
	}
	if idx, err := VerifyEntries(entries); err != nil {
		return nil, fmt.Errorf("mcrecord: chain of custody broken at entry %d: %w", idx, err)
	}
	c.entries = make([]Entry, 0, len(entries))
	for _, e := range entries {
		c.entries = append(c.entries, e.clone())
	}
	return c, nil
}

// Len reports how many entries the chain holds.
func (c *Chain) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Head returns the digest of the last entry, or the genesis digest
// for an empty chain. This is the value that must be witnessed
// outside the custodian's control for the chain to be worth anything
// against the custodian itself; see the package comment.
func (c *Chain) Head() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.head()
}

func (c *Chain) head() []byte {
	if len(c.entries) == 0 {
		return GenesisDigest()
	}
	return append([]byte(nil), c.entries[len(c.entries)-1].Digest...)
}

// Entries returns a deep copy of the chain.
func (c *Chain) Entries() []Entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Entry, 0, len(c.entries))
	for _, e := range c.entries {
		out = append(out, e.clone())
	}
	return out
}

// Verify re-walks the chain, reporting the position of the first
// break as VerifyEntries does.
func (c *Chain) Verify() (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return VerifyEntries(c.entries)
}

// Append validates the record, checks that its class has a retention
// policy, and appends it. recordedAt is the custody time and is
// required; it must not precede the end of the session it records,
// because a record cannot have been taken into custody before the
// thing it describes had finished.
func (c *Chain) Append(rec Record, recordedAt time.Time) (Entry, error) {
	if recordedAt.IsZero() {
		return Entry{}, fmt.Errorf("mcrecord: custody time (recordedAt) is required")
	}
	if err := rec.Validate(); err != nil {
		return Entry{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.policies.For(rec.Class); err != nil {
		return Entry{}, err
	}
	if recordedAt.Before(rec.EndTime) {
		return Entry{}, fmt.Errorf("mcrecord: custody time %s precedes the end of the session it records, %s",
			recordedAt.UTC().Format(time.RFC3339Nano), rec.EndTime.UTC().Format(time.RFC3339Nano))
	}
	return c.appendLocked(KindRecording, recordedAt, &rec, nil), nil
}

// Dispose appends a tombstone for the recording at recordIndex under
// its class's retention policy.
//
// It does not destroy anything. The media object the record points at
// lives outside this package; destroying it is the job of whatever
// holds it, and the tombstone is the custody evidence that the
// destruction was decided and by whom.
func (c *Chain) Dispose(recordIndex uint64, at time.Time, disposedBy, reason string) (Entry, error) {
	if at.IsZero() {
		return Entry{}, fmt.Errorf("mcrecord: disposition time is required")
	}
	if strings.TrimSpace(disposedBy) == "" {
		return Entry{}, fmt.Errorf("mcrecord: disposedBy (who carried out the disposition) is required")
	}
	if strings.TrimSpace(reason) == "" {
		return Entry{}, fmt.Errorf("mcrecord: disposition reason is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if recordIndex >= uint64(len(c.entries)) {
		return Entry{}, fmt.Errorf("mcrecord: no entry at index %d; the chain holds %d entries", recordIndex, len(c.entries))
	}
	target := c.entries[recordIndex]
	if target.Kind != KindRecording {
		return Entry{}, fmt.Errorf("mcrecord: entry %d is a %q, not a recording, so it cannot be disposed of", recordIndex, string(target.Kind))
	}
	if idx, ok := c.dispositionOf(recordIndex); ok {
		return Entry{}, fmt.Errorf("mcrecord: entry %d was already disposed of by entry %d", recordIndex, idx)
	}
	policy, err := c.policies.For(target.Record.Class)
	if err != nil {
		return Entry{}, err
	}
	tomb := Tombstone{
		RecordIndex:     recordIndex,
		RecordDigest:    append([]byte(nil), target.Digest...),
		Class:           target.Record.Class,
		Disposition:     policy.Disposition,
		PolicyAuthority: policy.Authority,
		PolicyExpiresAt: policy.ExpiryOf(*target.Record),
		DisposedBy:      disposedBy,
		Reason:          reason,
	}
	return c.appendLocked(KindDisposition, at, nil, &tomb), nil
}

// dispositionOf reports the entry that disposed of recordIndex, if
// any.
func (c *Chain) dispositionOf(recordIndex uint64) (uint64, bool) {
	for _, e := range c.entries {
		if e.Kind == KindDisposition && e.Tombstone != nil && e.Tombstone.RecordIndex == recordIndex {
			return e.Index, true
		}
	}
	return 0, false
}

func (c *Chain) appendLocked(kind EntryKind, at time.Time, rec *Record, tomb *Tombstone) Entry {
	entry := Entry{
		Schema:     entrySchema,
		Index:      uint64(len(c.entries)),
		Kind:       kind,
		RecordedAt: at.UTC(),
		PrevDigest: c.head(),
	}
	if rec != nil {
		stored := rec.clone()
		entry.Record = &stored
	}
	if tomb != nil {
		stored := *tomb
		entry.Tombstone = &stored
	}
	entry.Digest = entryDigest(entry)
	c.entries = append(c.entries, entry)
	return entry.clone()
}
