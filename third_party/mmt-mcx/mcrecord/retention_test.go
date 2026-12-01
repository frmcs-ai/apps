// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestPolicySet(t *testing.T) {
	cases := []struct {
		name     string
		policies []Policy
		wantErr  string
	}{
		{
			name:    "empty set refused",
			wantErr: "at least one retention policy is required",
		},
		{
			name:     "class not named",
			policies: []Policy{{Retention: time.Hour, Disposition: DispositionDestroy, Authority: "RS-1"}},
			wantErr:  "policy class is required",
		},
		{
			name:     "zero retention refused",
			policies: []Policy{{Class: classRoutine, Disposition: DispositionDestroy, Authority: "RS-1"}},
			wantErr:  "must be positive",
		},
		{
			name:     "negative retention refused",
			policies: []Policy{{Class: classRoutine, Retention: -time.Hour, Disposition: DispositionDestroy, Authority: "RS-1"}},
			wantErr:  "must be positive",
		},
		{
			name:     "disposition not stated",
			policies: []Policy{{Class: classRoutine, Retention: time.Hour, Authority: "RS-1"}},
			wantErr:  "disposition is required",
		},
		{
			name:     "unknown disposition",
			policies: []Policy{{Class: classRoutine, Retention: time.Hour, Disposition: "shred-maybe", Authority: "RS-1"}},
			wantErr:  `unknown disposition "shred-maybe"`,
		},
		{
			name:     "authority not named",
			policies: []Policy{{Class: classRoutine, Retention: time.Hour, Disposition: DispositionDestroy}},
			wantErr:  "must name the authority",
		},
		{
			name: "duplicate class",
			policies: []Policy{
				{Class: classRoutine, Retention: time.Hour, Disposition: DispositionDestroy, Authority: "RS-1"},
				{Class: classRoutine, Retention: 2 * time.Hour, Disposition: DispositionDestroy, Authority: "RS-2"},
			},
			wantErr: "duplicate retention policy",
		},
		{
			name: "valid",
			policies: []Policy{
				{Class: classRoutine, Retention: time.Hour, Disposition: DispositionDestroy, Authority: "RS-1"},
			},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			set, err := NewPolicySet(tc.policies...)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("NewPolicySet() = %v, want nil", err)
				}
				if got := set.Classes(); len(got) != len(tc.policies) {
					t.Fatalf("Classes() = %v, want %d entries", got, len(tc.policies))
				}
				return
			}
			if err == nil {
				t.Fatalf("NewPolicySet() = nil, want an error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("NewPolicySet() = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestPolicySetForNamesTheMissingClass(t *testing.T) {
	set := testPolicies(t)
	if _, err := set.For("covert-surveillance"); err == nil {
		t.Fatal("For() returned a policy for an unregistered class; there must be no default")
	} else if !strings.Contains(err.Error(), `no retention policy for class "covert-surveillance"`) {
		t.Fatalf("For() = %q, want it to name the missing class", err.Error())
	}
	var nilSet *PolicySet
	if _, err := nilSet.For(classRoutine); err == nil {
		t.Fatal("For() on a nil set returned a policy")
	}
}

// dueChain holds three records: two routine (30-day retention) and
// one emergency (90-day retention), each one hour long.
func dueChain(t *testing.T) (*Chain, []time.Time) {
	t.Helper()
	chain, err := NewChain(testPolicies(t))
	if err != nil {
		t.Fatalf("NewChain: %v", err)
	}
	classes := []Class{classRoutine, classEmergency, classRoutine}
	ends := make([]time.Time, 0, len(classes))
	for i, class := range classes {
		start := testBase.Add(time.Duration(i) * 24 * time.Hour)
		rec := validRecord(class, start, time.Hour)
		rec.SessionID = "call-" + string(rune('a'+i)) + "@ps.example.org"
		if _, err := chain.Append(rec, start.Add(2*time.Hour)); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
		ends = append(ends, rec.EndTime)
	}
	return chain, ends
}

func TestDueAtBoundary(t *testing.T) {
	chain, ends := dueChain(t)
	// Expiry is measured from the end of the session, so each record
	// has its own boundary instant.
	routine := 30 * 24 * time.Hour
	emergency := 90 * 24 * time.Hour
	expiry0 := ends[0].Add(routine)
	expiry1 := ends[1].Add(emergency)
	expiry2 := ends[2].Add(routine)

	cases := []struct {
		name string
		at   time.Time
		want []uint64
	}{
		{name: "before anything expires", at: testBase, want: nil},
		{name: "one nanosecond before the first expiry", at: expiry0.Add(-time.Nanosecond), want: nil},
		{name: "at the first expiry instant", at: expiry0, want: []uint64{0}},
		{name: "one nanosecond after the first expiry", at: expiry0.Add(time.Nanosecond), want: []uint64{0}},
		{name: "one nanosecond before the second routine expiry", at: expiry2.Add(-time.Nanosecond), want: []uint64{0}},
		{name: "at the second routine expiry instant", at: expiry2, want: []uint64{0, 2}},
		{name: "one nanosecond before the emergency expiry", at: expiry1.Add(-time.Nanosecond), want: []uint64{0, 2}},
		{name: "at the emergency expiry instant", at: expiry1, want: []uint64{0, 1, 2}},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			due, err := chain.Due(tc.at)
			if err != nil {
				t.Fatalf("Due(): %v", err)
			}
			if len(due) != len(tc.want) {
				t.Fatalf("Due(%s) returned %d records %v, want %v", tc.at.Format(time.RFC3339Nano), len(due), indices(due), tc.want)
			}
			for i, want := range tc.want {
				if due[i].Index != want {
					t.Fatalf("Due() = %v, want %v", indices(due), tc.want)
				}
			}
			for _, d := range due {
				if d.Policy.Class != d.Class {
					t.Fatalf("due record %d carries policy for class %q but is of class %q", d.Index, d.Policy.Class, d.Class)
				}
				if tc.at.Before(d.ExpiresAt) {
					t.Fatalf("due record %d expires at %s, after the evaluation instant %s", d.Index, d.ExpiresAt, tc.at)
				}
			}
		})
	}
}

func TestDueRequiresAnInstant(t *testing.T) {
	chain, _ := dueChain(t)
	if _, err := chain.Due(time.Time{}); err == nil {
		t.Fatal("Due(zero) = nil error, want a refusal naming the missing instant")
	} else if !strings.Contains(err.Error(), "instant to evaluate retention at is required") {
		t.Fatalf("Due(zero) = %q, want it to name the missing instant", err.Error())
	}
}

func TestDisposeLeavesVerifiableTombstone(t *testing.T) {
	chain, ends := dueChain(t)
	expiry0 := ends[0].Add(30 * 24 * time.Hour)

	entry, err := chain.Dispose(0, expiry0.Add(time.Hour), "records-officer/kd-4", "retention period elapsed under RS-1 item 9")
	if err != nil {
		t.Fatalf("Dispose(): %v", err)
	}
	if entry.Kind != KindDisposition {
		t.Fatalf("Dispose() produced a %q entry, want %q", entry.Kind, KindDisposition)
	}
	if entry.Index != 3 {
		t.Fatalf("Dispose() produced entry index %d, want 3 (appended after the three recordings)", entry.Index)
	}
	if entry.Record != nil {
		t.Fatal("a disposition entry must not carry a record")
	}

	tomb := entry.Tombstone
	if tomb == nil {
		t.Fatal("Dispose() produced no tombstone")
	}
	original := chain.Entries()[0]
	switch {
	case tomb.RecordIndex != 0:
		t.Fatalf("tombstone names record %d, want 0", tomb.RecordIndex)
	case !bytes.Equal(tomb.RecordDigest, original.Digest):
		t.Fatalf("tombstone digest %x does not name the disposed entry %x", tomb.RecordDigest, original.Digest)
	case tomb.Class != classRoutine:
		t.Fatalf("tombstone class = %q, want %q", tomb.Class, classRoutine)
	case tomb.Disposition != DispositionDestroy:
		t.Fatalf("tombstone disposition = %q, want %q", tomb.Disposition, DispositionDestroy)
	case tomb.PolicyAuthority != "agency records schedule RS-1 item 9":
		t.Fatalf("tombstone authority = %q, want the policy's authority", tomb.PolicyAuthority)
	case !tomb.PolicyExpiresAt.Equal(expiry0):
		t.Fatalf("tombstone expiry = %s, want %s", tomb.PolicyExpiresAt, expiry0)
	case tomb.DisposedBy != "records-officer/kd-4":
		t.Fatalf("tombstone disposedBy = %q", tomb.DisposedBy)
	case tomb.Reason == "":
		t.Fatal("tombstone carries no reason")
	}

	// The disposed record itself is still in the chain: a chain with
	// a hole in it is not a chain of custody.
	entries := chain.Entries()
	if len(entries) != 4 {
		t.Fatalf("chain holds %d entries after disposal, want 4", len(entries))
	}
	if entries[0].Kind != KindRecording || entries[0].Record == nil {
		t.Fatal("the disposed recording was removed from the chain")
	}
	if idx, err := chain.Verify(); err != nil || idx != -1 {
		t.Fatalf("chain does not verify after disposal: (%d, %v)", idx, err)
	}

	// And it is no longer reported as due, at any later instant.
	due, err := chain.Due(expiry0.Add(365 * 24 * time.Hour))
	if err != nil {
		t.Fatalf("Due(): %v", err)
	}
	for _, d := range due {
		if d.Index == 0 {
			t.Fatal("a disposed record is still reported as due")
		}
	}
}

func TestDisposeRefusals(t *testing.T) {
	cases := []struct {
		name       string
		index      uint64
		at         time.Time
		disposedBy string
		reason     string
		predispose bool
		wantErr    string
	}{
		{name: "unknown index", index: 9, at: testBase, disposedBy: "kd-4", reason: "r", wantErr: "no entry at index 9"},
		{name: "no disposition time", index: 0, disposedBy: "kd-4", reason: "r", wantErr: "disposition time is required"},
		{name: "no operator", index: 0, at: testBase, reason: "r", wantErr: "disposedBy"},
		{name: "no reason", index: 0, at: testBase, disposedBy: "kd-4", wantErr: "disposition reason is required"},
		{name: "already disposed", index: 0, at: testBase, disposedBy: "kd-4", reason: "r", predispose: true, wantErr: "was already disposed of by entry"},
		{name: "disposing a tombstone", index: 3, at: testBase, disposedBy: "kd-4", reason: "r", predispose: true, wantErr: `is a "disposition", not a recording`},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			chain, _ := dueChain(t)
			if tc.predispose {
				if _, err := chain.Dispose(0, testBase, "kd-1", "first disposal"); err != nil {
					t.Fatalf("setup Dispose(): %v", err)
				}
			}
			_, err := chain.Dispose(tc.index, tc.at, tc.disposedBy, tc.reason)
			if err == nil {
				t.Fatalf("Dispose() = nil, want an error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Dispose() = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
			if idx, err := chain.Verify(); err != nil || idx != -1 {
				t.Fatalf("a refused disposal broke the chain: (%d, %v)", idx, err)
			}
		})
	}
}

// TestDueReportsARecordWithNoPolicy covers the case where a chain is
// reloaded under a policy set that no longer governs one of its
// classes. Skipping such a record would hide it; it is reported.
func TestDueReportsARecordWithNoPolicy(t *testing.T) {
	chain, _ := dueChain(t)
	narrower, err := NewPolicySet(Policy{Class: classEmergency, Retention: time.Hour, Disposition: DispositionReview, Authority: "RS-1 item 4"})
	if err != nil {
		t.Fatalf("NewPolicySet: %v", err)
	}
	reloaded, err := LoadChain(narrower, chain.Entries())
	if err != nil {
		t.Fatalf("LoadChain: %v", err)
	}
	if _, err := reloaded.Due(testBase.Add(365 * 24 * time.Hour)); err == nil {
		t.Fatal("Due() silently skipped a record whose class has no policy")
	} else if !strings.Contains(err.Error(), `no retention policy for class "routine-group-call"`) {
		t.Fatalf("Due() = %q, want it to name the class with no policy", err.Error())
	}
}

func indices(due []DueRecord) []uint64 {
	out := make([]uint64, 0, len(due))
	for _, d := range due {
		out = append(out, d.Index)
	}
	return out
}
