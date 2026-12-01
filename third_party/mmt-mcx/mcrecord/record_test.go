// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"strings"
	"testing"
	"time"
)

var testBase = time.Date(2026, 9, 7, 10, 0, 0, 0, time.UTC)

const (
	classEmergency = Class("emergency-call")
	classRoutine   = Class("routine-group-call")
)

// testPolicies is the policy set every test chain is opened with.
func testPolicies(t *testing.T) *PolicySet {
	t.Helper()
	set, err := NewPolicySet(
		Policy{Class: classEmergency, Retention: 90 * 24 * time.Hour, Disposition: DispositionReview, Authority: "agency records schedule RS-1 item 4"},
		Policy{Class: classRoutine, Retention: 30 * 24 * time.Hour, Disposition: DispositionDestroy, Authority: "agency records schedule RS-1 item 9"},
	)
	if err != nil {
		t.Fatalf("NewPolicySet: %v", err)
	}
	return set
}

// validRecord builds a record that passes Validate, so that each
// negative case can change exactly one thing.
func validRecord(class Class, start time.Time, dur time.Duration) Record {
	end := start.Add(dur)
	return Record{
		Class:     class,
		Service:   ServiceMCPTT,
		Kind:      KindGroup,
		SessionID: "call-id-9f2a@ps.example.org",
		GroupID:   "sip:pursuit-1@ps.example.org",
		Participants: []Participant{
			{
				MCServiceID:     "sip:unit-11@ps.example.org",
				MCID:            "unit-11",
				FunctionalAlias: "sip:incident-commander@ps.example.org",
				Role:            RoleOriginator,
				JoinedAt:        start,
				LeftAt:          end,
			},
			{
				MCServiceID: "sip:unit-24@ps.example.org",
				Role:        RoleParticipant,
				JoinedAt:    start.Add(time.Second),
				LeftAt:      end,
			},
		},
		StartTime:       start,
		EndTime:         end,
		ClockSource:     ClockGNSS,
		ControlProtocol: ControlMCPTTFloor,
		Transitions: []ControlTransition{
			{At: start.Add(time.Second), Subtype: 1, MCServiceID: "sip:unit-11@ps.example.org"},
			{At: start.Add(5 * time.Second), Subtype: 4, MCServiceID: "sip:unit-11@ps.example.org"},
		},
		MediaCapture: MediaNotCaptured,
		RecordedBy:   "ps-control-room/mcptt-1",
	}
}

func TestRecordValidate(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Record)
		wantErr string // empty means the record must validate
	}{
		{name: "valid", mutate: func(*Record) {}},
		{
			name:    "no class",
			mutate:  func(r *Record) { r.Class = "" },
			wantErr: "retention class is required",
		},
		{
			name:    "no service",
			mutate:  func(r *Record) { r.Service = "" },
			wantErr: "MC service is required",
		},
		{
			name:    "unknown service",
			mutate:  func(r *Record) { r.Service = "mcsomething" },
			wantErr: `unknown MC service "mcsomething"`,
		},
		{
			name:    "no session kind",
			mutate:  func(r *Record) { r.Kind = "" },
			wantErr: "session kind is required",
		},
		{
			name:    "no session id",
			mutate:  func(r *Record) { r.SessionID = "" },
			wantErr: "session identity is required",
		},
		{
			name:    "no custodian",
			mutate:  func(r *Record) { r.RecordedBy = "  " },
			wantErr: "recordedBy",
		},
		{
			name:    "group session without group id",
			mutate:  func(r *Record) { r.GroupID = "" },
			wantErr: "MC service group ID is required",
		},
		{
			name: "private session carrying a group id",
			mutate: func(r *Record) {
				r.Kind = KindPrivate
			},
			wantErr: "must not carry an MC service group ID",
		},
		{
			name:    "no clock source",
			mutate:  func(r *Record) { r.ClockSource = "" },
			wantErr: "clock source is required",
		},
		{
			name:    "unknown clock source",
			mutate:  func(r *Record) { r.ClockSource = "wristwatch" },
			wantErr: `unknown clock source "wristwatch"`,
		},
		{
			name:    "no start time",
			mutate:  func(r *Record) { r.StartTime = time.Time{} },
			wantErr: "session start time is required",
		},
		{
			name:    "end before start",
			mutate:  func(r *Record) { r.EndTime = r.StartTime.Add(-time.Second) },
			wantErr: "precedes start",
		},
		{
			name:    "no participants",
			mutate:  func(r *Record) { r.Participants = nil },
			wantErr: "at least one participant is required",
		},
		{
			name:    "no originator",
			mutate:  func(r *Record) { r.Participants[0].Role = RoleParticipant },
			wantErr: `no participant has role "originator"`,
		},
		{
			name:    "participant identity not a URI",
			mutate:  func(r *Record) { r.Participants[1].MCServiceID = "unit-24" },
			wantErr: "MCServiceID",
		},
		{
			name:    "participant with no leave time",
			mutate:  func(r *Record) { r.Participants[1].LeftAt = time.Time{} },
			wantErr: "leave time is required",
		},
		{
			name:    "participant outside the session interval",
			mutate:  func(r *Record) { r.Participants[1].LeftAt = r.EndTime.Add(time.Minute) },
			wantErr: "lies outside the session interval",
		},
		{
			name: "control transitions on a service that has none",
			mutate: func(r *Record) {
				r.Service = ServiceMCData
				r.ControlProtocol = ControlMCPTTFloor
			},
			wantErr: "has no floor or transmission control",
		},
		{
			name: "control protocol with no transitions",
			mutate: func(r *Record) {
				r.Transitions = nil
			},
			wantErr: "is set but no control transitions are recorded",
		},
		{
			name: "transitions with no control protocol",
			mutate: func(r *Record) {
				r.ControlProtocol = ""
			},
			wantErr: "control protocol is required",
		},
		{
			name: "MCVideo numbered by the MCPTT table",
			mutate: func(r *Record) {
				r.Service = ServiceMCVideo
			},
			wantErr: "MCVideo transitions must be numbered by",
		},
		{
			name: "transition outside the session interval",
			mutate: func(r *Record) {
				r.Transitions[1].At = r.EndTime.Add(time.Hour)
			},
			wantErr: "lies outside the session interval",
		},
		{
			name:    "no media capture state",
			mutate:  func(r *Record) { r.MediaCapture = "" },
			wantErr: "media capture state is required",
		},
		{
			name: "capture claimed with no reference",
			mutate: func(r *Record) {
				r.MediaCapture = MediaCaptured
			},
			wantErr: "no media reference is present",
		},
		{
			name: "reference present but capture denied",
			mutate: func(r *Record) {
				r.Media = &MediaReference{URI: "s3://evidence/x", Digest: make([]byte, digestLen), SizeBytes: 1, Protection: ProtectionSRTP}
			},
			wantErr: "a media reference is present",
		},
		{
			name: "media digest wrong length",
			mutate: func(r *Record) {
				r.MediaCapture = MediaCaptured
				r.Media = &MediaReference{URI: "s3://evidence/x", Digest: make([]byte, 8), SizeBytes: 1, Protection: ProtectionSRTP}
			},
			wantErr: "digest must be 32 bytes",
		},
		{
			name: "media size not stated",
			mutate: func(r *Record) {
				r.MediaCapture = MediaCaptured
				r.Media = &MediaReference{URI: "s3://evidence/x", Digest: make([]byte, digestLen), Protection: ProtectionSRTP}
			},
			wantErr: "size must be positive",
		},
		{
			name: "media protection not stated",
			mutate: func(r *Record) {
				r.MediaCapture = MediaCaptured
				r.Media = &MediaReference{URI: "s3://evidence/x", Digest: make([]byte, digestLen), SizeBytes: 4096}
			},
			wantErr: "media protection is required",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			rec := validRecord(classRoutine, testBase, time.Minute)
			tc.mutate(&rec)
			err := rec.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() = nil, want an error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestAdmissibilityCaveats(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Record)
		want   []string // substrings, in order
	}{
		{
			name:   "no media captured",
			mutate: func(*Record) {},
			want:   []string{"no media was captured"},
		},
		{
			name: "clear RTP media",
			mutate: func(r *Record) {
				r.MediaCapture = MediaCaptured
				r.Media = &MediaReference{URI: "s3://evidence/x", Digest: make([]byte, digestLen), SizeBytes: 4096, Protection: ProtectionClearRTP}
			},
			want: []string{"clear-RTP path"},
		},
		{
			name: "SRTP media on a disciplined clock has no known caveat",
			mutate: func(r *Record) {
				r.MediaCapture = MediaCaptured
				r.Media = &MediaReference{URI: "s3://evidence/x", Digest: make([]byte, digestLen), SizeBytes: 4096, Protection: ProtectionSRTP}
			},
			want: nil,
		},
		{
			name: "SRTP media on an undisciplined clock",
			mutate: func(r *Record) {
				r.ClockSource = ClockHostRTC
				r.MediaCapture = MediaCaptured
				r.Media = &MediaReference{URI: "s3://evidence/x", Digest: make([]byte, digestLen), SizeBytes: 4096, Protection: ProtectionSRTP}
			},
			want: []string{"host real-time clock"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			rec := validRecord(classRoutine, testBase, time.Minute)
			tc.mutate(&rec)
			if err := rec.Validate(); err != nil {
				t.Fatalf("test record does not validate: %v", err)
			}
			got := rec.AdmissibilityCaveats()
			if len(got) != len(tc.want) {
				t.Fatalf("AdmissibilityCaveats() = %v, want %d entries", got, len(tc.want))
			}
			for i, want := range tc.want {
				if !strings.Contains(got[i], want) {
					t.Fatalf("caveat %d = %q, want it to contain %q", i, got[i], want)
				}
			}
		})
	}
}
