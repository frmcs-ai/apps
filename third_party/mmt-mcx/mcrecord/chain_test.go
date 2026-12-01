// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// buildChain appends n records, each one minute long and one hour
// apart, and returns the chain.
func buildChain(t *testing.T, n int) *Chain {
	t.Helper()
	chain, err := NewChain(testPolicies(t))
	if err != nil {
		t.Fatalf("NewChain: %v", err)
	}
	for i := 0; i < n; i++ {
		start := testBase.Add(time.Duration(i) * time.Hour)
		rec := validRecord(classRoutine, start, time.Minute)
		rec.SessionID = "call-" + string(rune('a'+i)) + "@ps.example.org"
		if _, err := chain.Append(rec, start.Add(2*time.Minute)); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	return chain
}

func TestChainVerifies(t *testing.T) {
	cases := []struct {
		name    string
		entries int
	}{
		{name: "empty chain", entries: 0},
		{name: "one entry", entries: 1},
		{name: "five entries", entries: 5},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			chain := buildChain(t, tc.entries)
			if got := chain.Len(); got != tc.entries {
				t.Fatalf("Len() = %d, want %d", got, tc.entries)
			}
			idx, err := chain.Verify()
			if err != nil || idx != -1 {
				t.Fatalf("Verify() = (%d, %v), want (-1, nil)", idx, err)
			}
			entries := chain.Entries()
			// The first entry chains to the genesis digest, and each
			// later one to its predecessor.
			prev := GenesisDigest()
			for i, e := range entries {
				if !bytes.Equal(e.PrevDigest, prev) {
					t.Fatalf("entry %d predecessor digest %x, want %x", i, e.PrevDigest, prev)
				}
				prev = e.Digest
			}
			if !bytes.Equal(chain.Head(), prev) {
				t.Fatalf("Head() = %x, want %x", chain.Head(), prev)
			}
		})
	}
}

func TestVerifyDetectsAlteration(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(entries []Entry)
		wantIndex int
		wantErr   string
	}{
		{
			name:      "session identity rewritten in the middle",
			mutate:    func(e []Entry) { e[2].Record.SessionID = "call-substituted@ps.example.org" },
			wantIndex: 2,
			wantErr:   "does not match its content",
		},
		{
			name:      "retention class downgraded",
			mutate:    func(e []Entry) { e[1].Record.Class = classEmergency },
			wantIndex: 1,
			wantErr:   "does not match its content",
		},
		{
			name:      "participant removed from a record",
			mutate:    func(e []Entry) { e[3].Record.Participants = e[3].Record.Participants[:1] },
			wantIndex: 3,
			wantErr:   "does not match its content",
		},
		{
			name:      "floor transition time moved",
			mutate:    func(e []Entry) { e[0].Record.Transitions[0].At = e[0].Record.Transitions[0].At.Add(time.Second) },
			wantIndex: 0,
			wantErr:   "does not match its content",
		},
		{
			name:      "custody time back-dated",
			mutate:    func(e []Entry) { e[4].RecordedAt = e[4].RecordedAt.Add(-time.Hour) },
			wantIndex: 4,
			wantErr:   "does not match its content",
		},
		{
			name:      "digest replaced to match an altered record",
			mutate:    func(e []Entry) { e[2].Record.RecordedBy = "someone-else"; e[2].Digest = entryDigest(e[2]) },
			wantIndex: 3, // entry 2 is now self-consistent; entry 3 no longer chains to it
			wantErr:   "does not chain to its predecessor",
		},
		{
			name:      "predecessor digest rewritten",
			mutate:    func(e []Entry) { e[1].PrevDigest = bytes.Repeat([]byte{0xAA}, digestLen) },
			wantIndex: 1,
			wantErr:   "does not chain to its predecessor",
		},
		{
			name:      "index rewritten",
			mutate:    func(e []Entry) { e[3].Index = 99 },
			wantIndex: 3,
			wantErr:   "an entry has been removed or re-ordered",
		},
		{
			name:      "schema swapped",
			mutate:    func(e []Entry) { e[2].Schema = "some-other-log/v1" },
			wantIndex: 2,
			wantErr:   "expected",
		},
		{
			name:      "record emptied but kind left as a recording",
			mutate:    func(e []Entry) { e[1].Record = nil },
			wantIndex: 1,
			wantErr:   "carries no record",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			entries := buildChain(t, 5).Entries()
			tc.mutate(entries)
			idx, err := VerifyEntries(entries)
			if err == nil {
				t.Fatalf("VerifyEntries() = (%d, nil), want a break at %d", idx, tc.wantIndex)
			}
			if idx != tc.wantIndex {
				t.Fatalf("VerifyEntries() broke at %d (%v), want the first break at %d", idx, err, tc.wantIndex)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("VerifyEntries() error = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestVerifyDetectsRemoval(t *testing.T) {
	cases := []struct {
		name      string
		remove    int
		wantIndex int
	}{
		{name: "first entry removed", remove: 0, wantIndex: 0},
		{name: "middle entry removed", remove: 2, wantIndex: 2},
		{name: "penultimate entry removed", remove: 3, wantIndex: 3},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			entries := buildChain(t, 5).Entries()
			shortened := append([]Entry{}, entries[:tc.remove]...)
			shortened = append(shortened, entries[tc.remove+1:]...)
			idx, err := VerifyEntries(shortened)
			if err == nil {
				t.Fatalf("VerifyEntries() = (%d, nil), want a break at %d", idx, tc.wantIndex)
			}
			if idx != tc.wantIndex {
				t.Fatalf("VerifyEntries() broke at %d (%v), want the first break at %d", idx, err, tc.wantIndex)
			}
			// The entry that moved up carries the wrong index, which
			// is the cheapest signal available and the one reported.
			if !strings.Contains(err.Error(), "removed or re-ordered") {
				t.Fatalf("VerifyEntries() error = %q, want it to name a removal", err.Error())
			}
		})
	}
}

// TestVerifyCannotDetectTailTruncation records a limitation rather
// than a feature: dropping entries off the end leaves a chain every
// link of which is intact. Only a head digest witnessed outside the
// log reveals the loss. The package comment says so; this test keeps
// the claim honest.
func TestVerifyCannotDetectTailTruncation(t *testing.T) {
	chain := buildChain(t, 5)
	full := chain.Entries()
	truncated := full[:3]
	if idx, err := VerifyEntries(truncated); err != nil || idx != -1 {
		t.Fatalf("VerifyEntries(truncated) = (%d, %v), want (-1, nil): truncation is not detectable by re-walking", idx, err)
	}
	// What does detect it is comparing against the witnessed head.
	if bytes.Equal(truncated[len(truncated)-1].Digest, full[len(full)-1].Digest) {
		t.Fatal("truncated head equals the full head; the test fixture is wrong")
	}
}

func TestChainAppendRefusals(t *testing.T) {
	cases := []struct {
		name    string
		rec     func() Record
		at      time.Time
		wantErr string
	}{
		{
			name:    "class with no retention policy",
			rec:     func() Record { r := validRecord("covert-surveillance", testBase, time.Minute); return r },
			at:      testBase.Add(time.Hour),
			wantErr: `no retention policy for class "covert-surveillance"`,
		},
		{
			name:    "no custody time",
			rec:     func() Record { return validRecord(classRoutine, testBase, time.Minute) },
			at:      time.Time{},
			wantErr: "custody time (recordedAt) is required",
		},
		{
			name:    "custody time before the session ended",
			rec:     func() Record { return validRecord(classRoutine, testBase, time.Hour) },
			at:      testBase.Add(time.Minute),
			wantErr: "precedes the end of the session it records",
		},
		{
			name: "invalid record",
			rec: func() Record {
				r := validRecord(classRoutine, testBase, time.Minute)
				r.ClockSource = ""
				return r
			},
			at:      testBase.Add(time.Hour),
			wantErr: "clock source is required",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			chain, err := NewChain(testPolicies(t))
			if err != nil {
				t.Fatalf("NewChain: %v", err)
			}
			if _, err := chain.Append(tc.rec(), tc.at); err == nil {
				t.Fatalf("Append() = nil, want an error containing %q", tc.wantErr)
			} else if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Append() = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
			if chain.Len() != 0 {
				t.Fatalf("a refused append left %d entries in the chain", chain.Len())
			}
		})
	}
}

func TestNewChainRequiresPolicies(t *testing.T) {
	if _, err := NewChain(nil); err == nil {
		t.Fatal("NewChain(nil) = nil error, want a refusal naming the missing policy set")
	} else if !strings.Contains(err.Error(), "retention policy set is required") {
		t.Fatalf("NewChain(nil) = %q, want it to name the missing policy set", err.Error())
	}
}

func TestLoadChainReportsBreak(t *testing.T) {
	entries := buildChain(t, 4).Entries()
	entries[1].Record.SessionID = "tampered@ps.example.org"
	if _, err := LoadChain(testPolicies(t), entries); err == nil {
		t.Fatal("LoadChain() accepted a broken chain")
	} else if !strings.Contains(err.Error(), "broken at entry 1") {
		t.Fatalf("LoadChain() = %q, want it to name entry 1", err.Error())
	}

	good := buildChain(t, 4).Entries()
	loaded, err := LoadChain(testPolicies(t), good)
	if err != nil {
		t.Fatalf("LoadChain(good): %v", err)
	}
	if loaded.Len() != 4 {
		t.Fatalf("LoadChain(good).Len() = %d, want 4", loaded.Len())
	}
	// A chain must not alias what it was handed.
	good[0].Record.SessionID = "mutated-after-load@ps.example.org"
	if idx, err := loaded.Verify(); err != nil || idx != -1 {
		t.Fatalf("mutating the caller's slice broke the loaded chain: (%d, %v)", idx, err)
	}
}

// TestDigestCoversEveryField pairs with the note on Record: a field
// present in the struct but missing from the canonical encoding could
// be changed without breaking the chain. Each case changes one field
// and requires the digest to move.
func TestDigestCoversEveryField(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Record)
	}{
		{"class", func(r *Record) { r.Class = classEmergency }},
		{"service", func(r *Record) { r.Service = ServiceMCVideo }},
		{"kind", func(r *Record) { r.Kind = KindBroadcastGroup }},
		{"sessionID", func(r *Record) { r.SessionID = "other@ps.example.org" }},
		{"groupID", func(r *Record) { r.GroupID = "sip:pursuit-2@ps.example.org" }},
		{"participant identity", func(r *Record) { r.Participants[1].MCServiceID = "sip:unit-99@ps.example.org" }},
		{"participant MC ID", func(r *Record) { r.Participants[0].MCID = "unit-12" }},
		{"participant alias", func(r *Record) { r.Participants[0].FunctionalAlias = "sip:safety-officer@ps.example.org" }},
		{"participant role", func(r *Record) { r.Participants[1].Role = RoleAmbientListener }},
		{"participant join time", func(r *Record) { r.Participants[1].JoinedAt = r.StartTime }},
		{"participant leave time", func(r *Record) { r.Participants[1].LeftAt = r.EndTime.Add(-time.Second) }},
		{"participant count", func(r *Record) { r.Participants = r.Participants[:1] }},
		{"start time", func(r *Record) { r.StartTime = r.StartTime.Add(-time.Second) }},
		{"end time", func(r *Record) { r.EndTime = r.EndTime.Add(time.Second) }},
		{"clock source", func(r *Record) { r.ClockSource = ClockHostRTC }},
		{"control protocol", func(r *Record) { r.ControlProtocol = ControlMCVideoTransmission }},
		{"transition subtype", func(r *Record) { r.Transitions[0].Subtype = 3 }},
		{"transition time", func(r *Record) { r.Transitions[0].At = r.Transitions[0].At.Add(time.Millisecond) }},
		{"transition identity", func(r *Record) { r.Transitions[0].MCServiceID = "sip:unit-24@ps.example.org" }},
		{"transition count", func(r *Record) { r.Transitions = r.Transitions[:1] }},
		{"media capture state", func(r *Record) { r.MediaCapture = MediaCaptured }},
		{"media reference appearing", func(r *Record) {
			r.Media = &MediaReference{URI: "s3://evidence/x", Digest: make([]byte, digestLen), SizeBytes: 1, Protection: ProtectionSRTP}
		}},
		{"recordedBy", func(r *Record) { r.RecordedBy = "ps-control-room/mcptt-2" }},
	}

	baseline := entryDigest(Entry{
		Schema: entrySchema, Index: 0, Kind: KindRecording,
		RecordedAt: testBase.Add(time.Hour), PrevDigest: GenesisDigest(),
		Record: recordPtr(validRecord(classRoutine, testBase, time.Minute)),
	})

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			rec := validRecord(classRoutine, testBase, time.Minute)
			tc.mutate(&rec)
			got := entryDigest(Entry{
				Schema: entrySchema, Index: 0, Kind: KindRecording,
				RecordedAt: testBase.Add(time.Hour), PrevDigest: GenesisDigest(),
				Record: recordPtr(rec),
			})
			if bytes.Equal(got, baseline) {
				t.Fatalf("changing %s left the digest unchanged: the canonical encoding does not cover it", tc.name)
			}
		})
	}

	t.Run("entry envelope fields", func(t *testing.T) {
		rec := validRecord(classRoutine, testBase, time.Minute)
		envelopes := []struct {
			name string
			e    Entry
		}{
			{"index", Entry{Schema: entrySchema, Index: 1, Kind: KindRecording, RecordedAt: testBase.Add(time.Hour), PrevDigest: GenesisDigest(), Record: recordPtr(rec)}},
			{"kind", Entry{Schema: entrySchema, Index: 0, Kind: KindDisposition, RecordedAt: testBase.Add(time.Hour), PrevDigest: GenesisDigest(), Record: recordPtr(rec)}},
			{"recordedAt", Entry{Schema: entrySchema, Index: 0, Kind: KindRecording, RecordedAt: testBase.Add(2 * time.Hour), PrevDigest: GenesisDigest(), Record: recordPtr(rec)}},
			{"prevDigest", Entry{Schema: entrySchema, Index: 0, Kind: KindRecording, RecordedAt: testBase.Add(time.Hour), PrevDigest: bytes.Repeat([]byte{1}, digestLen), Record: recordPtr(rec)}},
			{"schema", Entry{Schema: "other/v1", Index: 0, Kind: KindRecording, RecordedAt: testBase.Add(time.Hour), PrevDigest: GenesisDigest(), Record: recordPtr(rec)}},
		}
		for _, env := range envelopes {
			if bytes.Equal(entryDigest(env.e), baseline) {
				t.Fatalf("changing entry field %s left the digest unchanged", env.name)
			}
		}
	})
}

// TestDigestIsStableAcrossLocationAndMonotonicReading guards the
// reason canon.go encodes times as UTC seconds and nanoseconds: an
// entry that round-trips through the store loses both its location
// and its monotonic reading, and the digest must survive that.
func TestDigestIsStableAcrossLocationAndMonotonicReading(t *testing.T) {
	rec := validRecord(classRoutine, testBase, time.Minute)
	base := entryDigest(Entry{Schema: entrySchema, Kind: KindRecording, RecordedAt: testBase, PrevDigest: GenesisDigest(), Record: recordPtr(rec)})

	east := time.FixedZone("UTC+5:30", 5*3600+1800)
	shifted := rec
	shifted.StartTime = rec.StartTime.In(east)
	shifted.EndTime = rec.EndTime.In(east)
	got := entryDigest(Entry{Schema: entrySchema, Kind: KindRecording, RecordedAt: testBase.In(east), PrevDigest: GenesisDigest(), Record: recordPtr(shifted)})
	if !bytes.Equal(base, got) {
		t.Fatalf("digest changed when the same instants were expressed in another time zone")
	}
}

func recordPtr(r Record) *Record { return &r }
