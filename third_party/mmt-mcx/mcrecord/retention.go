// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Class is the agency's own name for a category of record — for
// example "emergency-call", "routine-group-call", "surveillance".
// This package does not enumerate the classes: retention schedules
// are set by statute and by agency policy, both of which differ per
// jurisdiction, and a fixed list here would be wrong everywhere.
type Class string

// Disposition is what happens to a record's media when its retention
// period expires.
type Disposition string

const (
	// DispositionDestroy means the referenced media object is to be
	// destroyed. This package does not destroy it; see Chain.Dispose.
	DispositionDestroy Disposition = "destroy"
	// DispositionTransfer means the record is to be transferred to an
	// archive of record. This package does not perform the transfer.
	DispositionTransfer Disposition = "transfer"
	// DispositionReview means a human must decide. Recording it as a
	// disposition says the record entered review; this package does
	// not model the outcome of that review, so a reviewed record is
	// simply no longer reported as due.
	DispositionReview Disposition = "review"
)

func (d Disposition) Validate() error {
	switch d {
	case DispositionDestroy, DispositionTransfer, DispositionReview:
		return nil
	case "":
		return fmt.Errorf("mcrecord: disposition is required (one of %q, %q, %q)",
			DispositionDestroy, DispositionTransfer, DispositionReview)
	default:
		return fmt.Errorf("mcrecord: unknown disposition %q", string(d))
	}
}

// Policy is the retention rule for one class of record.
type Policy struct {
	// Class is the class this policy governs.
	Class Class
	// Retention is measured from the end of the recorded session, not
	// from the time the record was taken into custody: a record
	// written late must not thereby be kept longer than the schedule
	// allows. It must be positive; an indefinite retention would have
	// to be expressed as a policy of its own and this package does
	// not model one.
	Retention time.Duration
	// Disposition is what happens at expiry.
	Disposition Disposition
	// Authority is the statute, regulation or agency instrument that
	// sets this period. It is required because a disposition that
	// cannot name its authority cannot be defended afterwards. This
	// is records-management practice; no 3GPP clause requires it.
	Authority string
}

func (p Policy) Validate() error {
	if strings.TrimSpace(string(p.Class)) == "" {
		return fmt.Errorf("mcrecord: retention policy class is required")
	}
	if p.Retention <= 0 {
		return fmt.Errorf("mcrecord: retention period for class %q must be positive, got %s", string(p.Class), p.Retention)
	}
	if err := p.Disposition.Validate(); err != nil {
		return fmt.Errorf("mcrecord: retention policy for class %q: %w", string(p.Class), err)
	}
	if strings.TrimSpace(p.Authority) == "" {
		return fmt.Errorf("mcrecord: retention policy for class %q must name the authority that sets the period", string(p.Class))
	}
	return nil
}

// ExpiryOf reports the instant at which a record governed by this
// policy becomes due for disposition.
func (p Policy) ExpiryOf(r Record) time.Time {
	return r.EndTime.UTC().Add(p.Retention)
}

// PolicySet is the set of retention policies in force, keyed by
// class. It is closed: there is no default policy and no fallback
// class, so a record whose class is not in the set is refused rather
// than retained under a guess.
type PolicySet struct {
	byClass map[Class]Policy
}

// NewPolicySet validates every policy and refuses duplicates. An
// empty set is refused: a chain with no policies could accept no
// records, and silently allowing one would only defer the error.
func NewPolicySet(policies ...Policy) (*PolicySet, error) {
	if len(policies) == 0 {
		return nil, fmt.Errorf("mcrecord: at least one retention policy is required")
	}
	set := &PolicySet{byClass: make(map[Class]Policy, len(policies))}
	for _, p := range policies {
		if err := p.Validate(); err != nil {
			return nil, err
		}
		if _, dup := set.byClass[p.Class]; dup {
			return nil, fmt.Errorf("mcrecord: duplicate retention policy for class %q", string(p.Class))
		}
		set.byClass[p.Class] = p
	}
	return set, nil
}

// For returns the policy for a class, or an error naming the class
// that has none.
func (s *PolicySet) For(class Class) (Policy, error) {
	if s == nil {
		return Policy{}, fmt.Errorf("mcrecord: no retention policy set is configured")
	}
	p, ok := s.byClass[class]
	if !ok {
		return Policy{}, fmt.Errorf("mcrecord: no retention policy for class %q", string(class))
	}
	return p, nil
}

// Classes returns the governed classes in sorted order.
func (s *PolicySet) Classes() []Class {
	if s == nil {
		return nil
	}
	out := make([]Class, 0, len(s.byClass))
	for c := range s.byClass {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// DueRecord is one record that has reached its disposition date.
type DueRecord struct {
	// Index is the position in the chain of the recording entry.
	Index uint64
	// Class and Policy are the class of the record and the policy
	// that made it due, carried so a caller does not have to look
	// them up again to act on it.
	Class  Class
	Policy Policy
	// ExpiresAt is the instant at which it became due.
	ExpiresAt time.Time
}

// Due reports which recordings are due for disposition at the given
// instant, in chain order.
//
// A record is due when the instant is not before its expiry: the
// expiry instant itself is due, not the first instant after it. That
// boundary convention is stated here because a retention schedule
// expressed in years is meaningless at nanosecond resolution unless
// someone picks a side, and either choice has to be written down for
// two implementations to agree. It follows ordinary records-schedule
// practice — the period elapses, then the record is due — and no
// 3GPP clause governs it.
//
// Records already disposed of are not reported again.
func (c *Chain) Due(at time.Time) ([]DueRecord, error) {
	if at.IsZero() {
		return nil, fmt.Errorf("mcrecord: the instant to evaluate retention at is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []DueRecord
	for _, e := range c.entries {
		if e.Kind != KindRecording || e.Record == nil {
			continue
		}
		if _, disposed := c.dispositionOf(e.Index); disposed {
			continue
		}
		policy, err := c.policies.For(e.Record.Class)
		if err != nil {
			// A class can lose its policy only if the policy set was
			// rebuilt without it. Report it rather than skipping the
			// record, because a record nobody has a schedule for is
			// exactly the thing an operator must be told about.
			return nil, fmt.Errorf("mcrecord: entry %d: %w", e.Index, err)
		}
		expires := policy.ExpiryOf(*e.Record)
		if at.UTC().Before(expires) {
			continue
		}
		out = append(out, DueRecord{Index: e.Index, Class: e.Record.Class, Policy: policy, ExpiresAt: expires})
	}
	return out, nil
}
