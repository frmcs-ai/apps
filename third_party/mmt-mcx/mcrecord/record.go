// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"fmt"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// Service names the MC service that carried the recorded traffic.
// The four values are the MC services this estate implements; there
// is no "other" and no zero value, so a record cannot be written
// without saying what it is a recording of.
type Service string

const (
	// ServiceMCPTT is mission-critical push-to-talk (3GPP TS 24.379).
	ServiceMCPTT Service = "mcptt"
	// ServiceMCVideo is mission-critical video (3GPP TS 24.281).
	ServiceMCVideo Service = "mcvideo"
	// ServiceMCData is mission-critical data (3GPP TS 24.282).
	ServiceMCData Service = "mcdata"
	// ServiceRTT is real-time text carried over RTP (IETF RFC 4103).
	// It is listed as an MC service here because an agency records it
	// as one; register §1.6 records that the estate does not yet
	// implement RTT as a service.
	ServiceRTT Service = "rtt"
)

// Validate reports whether the service is one of the four modelled
// values.
func (s Service) Validate() error {
	switch s {
	case ServiceMCPTT, ServiceMCVideo, ServiceMCData, ServiceRTT:
		return nil
	case "":
		return fmt.Errorf("mcrecord: MC service is required (one of %q, %q, %q, %q)",
			ServiceMCPTT, ServiceMCVideo, ServiceMCData, ServiceRTT)
	default:
		return fmt.Errorf("mcrecord: unknown MC service %q", string(s))
	}
}

// SessionKind distinguishes the call types whose identity fields
// differ. A group and a broadcast-group session are addressed by an
// MC service group ID (3GPP TS 23.280 §8.1.3); a private call is
// addressed between two MC service IDs and carries no group ID at
// all.
type SessionKind string

const (
	// KindGroup is a group session (TS 24.379 clause 10.1 for MCPTT).
	KindGroup SessionKind = "group"
	// KindBroadcastGroup is a broadcast group session, where the
	// originator transmits and the recipients do not request the
	// floor (TS 24.379 clause 10.1.1.4).
	KindBroadcastGroup SessionKind = "broadcast-group"
	// KindPrivate is a one-to-one session (TS 24.379 clause 11).
	KindPrivate SessionKind = "private"
)

func (k SessionKind) Validate() error {
	switch k {
	case KindGroup, KindBroadcastGroup, KindPrivate:
		return nil
	case "":
		return fmt.Errorf("mcrecord: session kind is required (one of %q, %q, %q)",
			KindGroup, KindBroadcastGroup, KindPrivate)
	default:
		return fmt.Errorf("mcrecord: unknown session kind %q", string(k))
	}
}

// ClockSource names where the wall-clock readings in a record came
// from. It is required and has no default.
//
// A timestamp whose clock source is unstated cannot be defended: the
// difference between a GNSS-disciplined clock and an undisciplined
// host RTC that has drifted is the difference between a usable and an
// unusable sequence of events. No 3GPP clause requires this field —
// it is general evidentiary practice, recorded here because the
// alternative is to write down a number nobody can later account for.
type ClockSource string

const (
	// ClockGNSS is a receiver disciplined by a global navigation
	// satellite system.
	ClockGNSS ClockSource = "gnss"
	// ClockPTP is a clock disciplined by IEEE 1588 precision time
	// protocol.
	ClockPTP ClockSource = "ptp"
	// ClockNTP is a clock disciplined by IETF RFC 5905 network time
	// protocol.
	ClockNTP ClockSource = "ntp"
	// ClockHostRTC is the host real-time clock with no external
	// discipline. Recording it as such is the point: it says the
	// timestamps are only as good as that clock.
	ClockHostRTC ClockSource = "host-rtc"
)

func (c ClockSource) Validate() error {
	switch c {
	case ClockGNSS, ClockPTP, ClockNTP, ClockHostRTC:
		return nil
	case "":
		return fmt.Errorf("mcrecord: clock source is required (one of %q, %q, %q, %q)",
			ClockGNSS, ClockPTP, ClockNTP, ClockHostRTC)
	default:
		return fmt.Errorf("mcrecord: unknown clock source %q", string(c))
	}
}

// Role is the part a participant played in the session.
type Role string

const (
	// RoleOriginator is the party that originated the session. Every
	// record must name at least one, because "who started this" is
	// the first question asked of a recording and the record has no
	// other way to answer it.
	RoleOriginator Role = "originator"
	// RoleParticipant is an invited or affiliated party.
	RoleParticipant Role = "participant"
	// RoleAmbientListener is a party receiving under ambient
	// listening (TS 24.379 clause 12), which is recorded separately
	// because the listened-to user is not aware of it.
	RoleAmbientListener Role = "ambient-listener"
)

func (r Role) Validate() error {
	switch r {
	case RoleOriginator, RoleParticipant, RoleAmbientListener:
		return nil
	case "":
		return fmt.Errorf("mcrecord: participant role is required (one of %q, %q, %q)",
			RoleOriginator, RoleParticipant, RoleAmbientListener)
	default:
		return fmt.Errorf("mcrecord: unknown participant role %q", string(r))
	}
}

// Participant is one party to the recorded session.
//
// MCServiceID is the application-layer identity (TS 23.280 §8.1.2)
// and is required. MCID, the identity held against the identity
// management server (§8.1.1), and FunctionalAlias, the role-based
// address (§8.1.5), are optional because a recording function does
// not always see them — but if either is present it must be valid,
// so that a malformed identity cannot be written down as if it were
// a real one.
type Participant struct {
	MCServiceID     mcxid.MCServiceID     `json:"mcServiceId"`
	MCID            mcxid.MCID            `json:"mcId,omitempty"`
	FunctionalAlias mcxid.FunctionalAlias `json:"functionalAlias,omitempty"`
	Role            Role                  `json:"role"`
	JoinedAt        time.Time             `json:"joinedAt"`
	LeftAt          time.Time             `json:"leftAt"`
}

// ControlProtocol names which control protocol the transitions in a
// record were taken from, because the two protocols number their
// message types independently and a bare integer is ambiguous
// without it.
type ControlProtocol string

const (
	// ControlMCPTTFloor is MCPTT floor control, TS 24.380 table
	// 8.2.2.1-1. The subtype values match mcpttfloor.Subtype.
	ControlMCPTTFloor ControlProtocol = "ts24.380-floor"
	// ControlMCVideoTransmission is MCVideo transmission control,
	// TS 24.581.
	ControlMCVideoTransmission ControlProtocol = "ts24.581-transmission"
)

func (p ControlProtocol) Validate() error {
	switch p {
	case ControlMCPTTFloor, ControlMCVideoTransmission:
		return nil
	case "":
		return fmt.Errorf("mcrecord: control protocol is required when control transitions are recorded (one of %q, %q)",
			ControlMCPTTFloor, ControlMCVideoTransmission)
	default:
		return fmt.Errorf("mcrecord: unknown control protocol %q", string(p))
	}
}

// ControlTransition is one floor-control or transmission-control
// transition. Subtype is the protocol's own message-type value,
// interpreted against Record.ControlProtocol; this package does not
// re-enumerate the two tables, because they belong to mcpttfloor and
// mcvideo respectively and duplicating them here would let the two
// copies drift.
type ControlTransition struct {
	At          time.Time         `json:"at"`
	Subtype     uint8             `json:"subtype"`
	MCServiceID mcxid.MCServiceID `json:"mcServiceId"`
}

// MediaProtection says how the referenced media was protected on the
// wire it was captured from.
type MediaProtection string

const (
	// ProtectionSRTP is SRTP with keys derived from the MC key
	// hierarchy (TS 33.180 clause 7).
	ProtectionSRTP MediaProtection = "srtp"
	// ProtectionClearRTP is unprotected RTP. It is a permitted value
	// because it is the truth about the public-safety video path
	// today (register §1.4, audit PSF-11 / XP-02) and recording that
	// truth is more useful than refusing the record.
	ProtectionClearRTP MediaProtection = "clear-rtp"
)

func (p MediaProtection) Validate() error {
	switch p {
	case ProtectionSRTP, ProtectionClearRTP:
		return nil
	case "":
		return fmt.Errorf("mcrecord: media protection is required (one of %q, %q)",
			ProtectionSRTP, ProtectionClearRTP)
	default:
		return fmt.Errorf("mcrecord: unknown media protection %q", string(p))
	}
}

// MediaReference points at media some other component captured and
// stored. This package does not define, write or read a media
// container: URI is opaque to it, and Digest is supplied by whatever
// wrote the object.
type MediaReference struct {
	URI        string          `json:"uri"`
	Digest     []byte          `json:"digest"`
	SizeBytes  int64           `json:"sizeBytes"`
	Protection MediaProtection `json:"protection"`
}

// MediaCapture states whether media was captured at all. It is a
// required field rather than an inference from whether Media is nil,
// so that "no recorder was attached" is written down as a decision
// instead of read off an absent pointer.
type MediaCapture string

const (
	// MediaCaptured means Media names a stored object.
	MediaCaptured MediaCapture = "captured"
	// MediaNotCaptured means no media was retained for this session.
	// This is the normal case in this estate today: nothing captures
	// RTP.
	MediaNotCaptured MediaCapture = "not-captured"
)

func (c MediaCapture) Validate() error {
	switch c {
	case MediaCaptured, MediaNotCaptured:
		return nil
	case "":
		return fmt.Errorf("mcrecord: media capture state is required (one of %q, %q)",
			MediaCaptured, MediaNotCaptured)
	default:
		return fmt.Errorf("mcrecord: unknown media capture state %q", string(c))
	}
}

// Record is one recorded MC session.
//
// Every field below is covered by the chain digest. A field added
// here without also being added to the canonical encoding in
// canon.go would be a field an editor could change undetected, so the
// two are kept in step deliberately and TestDigestCoversEveryField
// exists to catch a divergence.
type Record struct {
	// Class selects the retention policy. It is agency-defined and
	// must be present in the chain's policy set.
	Class Class `json:"class"`
	// Service is the MC service that carried the traffic.
	Service Service `json:"service"`
	// Kind distinguishes group, broadcast-group and private sessions.
	Kind SessionKind `json:"kind"`
	// SessionID is the session identity as the signalling plane knows
	// it — a SIP Call-ID for a call, an MCData conversation
	// identifier for a data exchange. It is opaque to this package
	// beyond being non-empty.
	SessionID string `json:"sessionId"`
	// GroupID is the MC service group ID (TS 23.280 §8.1.3).
	// Required for a group or broadcast-group session; must be empty
	// for a private one.
	GroupID mcxid.MCServiceGroupID `json:"groupId,omitempty"`
	// Participants lists every party, with at least one originator.
	Participants []Participant `json:"participants"`
	// StartTime and EndTime are wall-clock, read from ClockSource.
	// A record is written when the session is over, so both are
	// required; there is no open-ended record.
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	// ClockSource says which clock produced every time in this
	// record, including the participant and transition times.
	ClockSource ClockSource `json:"clockSource"`
	// ControlProtocol identifies the numbering used by Transitions.
	// Required when Transitions is non-empty, forbidden when it is
	// empty.
	ControlProtocol ControlProtocol `json:"controlProtocol,omitempty"`
	// Transitions are the floor or transmission control transitions.
	// MCData and RTT have neither, so a record for those services
	// must not carry any.
	Transitions []ControlTransition `json:"transitions,omitempty"`
	// MediaCapture and Media describe the media payload reference.
	MediaCapture MediaCapture    `json:"mediaCapture"`
	Media        *MediaReference `json:"media,omitempty"`
	// RecordedBy names the functional entity that produced this
	// record — the custodian. A record with no custodian cannot be
	// attributed to anyone, so it is required. Evidentiary practice,
	// not a 3GPP clause.
	RecordedBy string `json:"recordedBy"`
}

// Validate reports the first problem with the record, naming it.
//
// The order of checks is the order in which a reader would notice
// the problem, so the first error is the most useful one.
func (r Record) Validate() error {
	if strings.TrimSpace(string(r.Class)) == "" {
		return fmt.Errorf("mcrecord: retention class is required")
	}
	if err := r.Service.Validate(); err != nil {
		return err
	}
	if err := r.Kind.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(r.SessionID) == "" {
		return fmt.Errorf("mcrecord: session identity is required")
	}
	if strings.TrimSpace(r.RecordedBy) == "" {
		return fmt.Errorf("mcrecord: recordedBy (the custodian that produced this record) is required")
	}
	if err := r.validateGroupIdentity(); err != nil {
		return err
	}
	if err := r.ClockSource.Validate(); err != nil {
		return err
	}
	if err := r.validateInterval(); err != nil {
		return err
	}
	if err := r.validateParticipants(); err != nil {
		return err
	}
	if err := r.validateTransitions(); err != nil {
		return err
	}
	return r.validateMedia()
}

func (r Record) validateGroupIdentity() error {
	switch r.Kind {
	case KindGroup, KindBroadcastGroup:
		if strings.TrimSpace(string(r.GroupID)) == "" {
			return fmt.Errorf("mcrecord: MC service group ID is required for a %q session", string(r.Kind))
		}
		if err := r.GroupID.Validate(); err != nil {
			return fmt.Errorf("mcrecord: group ID: %w", err)
		}
	case KindPrivate:
		if strings.TrimSpace(string(r.GroupID)) != "" {
			return fmt.Errorf("mcrecord: a private session must not carry an MC service group ID, got %q", string(r.GroupID))
		}
	}
	return nil
}

func (r Record) validateInterval() error {
	if r.StartTime.IsZero() {
		return fmt.Errorf("mcrecord: session start time is required")
	}
	if r.EndTime.IsZero() {
		return fmt.Errorf("mcrecord: session end time is required")
	}
	if r.EndTime.Before(r.StartTime) {
		return fmt.Errorf("mcrecord: session end %s precedes start %s",
			r.EndTime.UTC().Format(time.RFC3339Nano), r.StartTime.UTC().Format(time.RFC3339Nano))
	}
	return nil
}

func (r Record) validateParticipants() error {
	if len(r.Participants) == 0 {
		return fmt.Errorf("mcrecord: at least one participant is required")
	}
	originators := 0
	for i, p := range r.Participants {
		if err := p.MCServiceID.Validate(); err != nil {
			return fmt.Errorf("mcrecord: participant %d: %w", i, err)
		}
		if p.MCID != "" {
			if err := p.MCID.Validate(); err != nil {
				return fmt.Errorf("mcrecord: participant %d: %w", i, err)
			}
		}
		if p.FunctionalAlias != "" {
			if err := p.FunctionalAlias.Validate(); err != nil {
				return fmt.Errorf("mcrecord: participant %d: %w", i, err)
			}
		}
		if err := p.Role.Validate(); err != nil {
			return fmt.Errorf("mcrecord: participant %d (%s): %w", i, p.MCServiceID, err)
		}
		if p.Role == RoleOriginator {
			originators++
		}
		if p.JoinedAt.IsZero() {
			return fmt.Errorf("mcrecord: participant %d (%s): join time is required", i, p.MCServiceID)
		}
		if p.LeftAt.IsZero() {
			return fmt.Errorf("mcrecord: participant %d (%s): leave time is required; a record is written after the session ends, so there is no open-ended participant", i, p.MCServiceID)
		}
		if p.JoinedAt.Before(r.StartTime) || p.LeftAt.After(r.EndTime) || p.LeftAt.Before(p.JoinedAt) {
			return fmt.Errorf("mcrecord: participant %d (%s) interval %s..%s lies outside the session interval %s..%s",
				i, p.MCServiceID,
				p.JoinedAt.UTC().Format(time.RFC3339Nano), p.LeftAt.UTC().Format(time.RFC3339Nano),
				r.StartTime.UTC().Format(time.RFC3339Nano), r.EndTime.UTC().Format(time.RFC3339Nano))
		}
	}
	if originators == 0 {
		return fmt.Errorf("mcrecord: no participant has role %q; the record cannot say who originated the session", RoleOriginator)
	}
	return nil
}

func (r Record) validateTransitions() error {
	// Only MCPTT floor control (TS 24.380) and MCVideo transmission
	// control (TS 24.581) exist. MCData (TS 24.282) and RTT
	// (RFC 4103) have no equivalent, so transitions recorded against
	// them would be a category error rather than a missing feature.
	if len(r.Transitions) > 0 && (r.Service == ServiceMCData || r.Service == ServiceRTT) {
		return fmt.Errorf("mcrecord: MC service %q has no floor or transmission control, so it cannot carry control transitions", string(r.Service))
	}
	if len(r.Transitions) == 0 {
		if r.ControlProtocol != "" {
			return fmt.Errorf("mcrecord: control protocol %q is set but no control transitions are recorded", string(r.ControlProtocol))
		}
		return nil
	}
	if err := r.ControlProtocol.Validate(); err != nil {
		return err
	}
	if r.Service == ServiceMCPTT && r.ControlProtocol != ControlMCPTTFloor {
		return fmt.Errorf("mcrecord: MCPTT transitions must be numbered by %q, got %q", ControlMCPTTFloor, string(r.ControlProtocol))
	}
	if r.Service == ServiceMCVideo && r.ControlProtocol != ControlMCVideoTransmission {
		return fmt.Errorf("mcrecord: MCVideo transitions must be numbered by %q, got %q", ControlMCVideoTransmission, string(r.ControlProtocol))
	}
	for i, t := range r.Transitions {
		if t.At.IsZero() {
			return fmt.Errorf("mcrecord: control transition %d: time is required", i)
		}
		if t.At.Before(r.StartTime) || t.At.After(r.EndTime) {
			return fmt.Errorf("mcrecord: control transition %d at %s lies outside the session interval %s..%s",
				i, t.At.UTC().Format(time.RFC3339Nano),
				r.StartTime.UTC().Format(time.RFC3339Nano), r.EndTime.UTC().Format(time.RFC3339Nano))
		}
		if err := t.MCServiceID.Validate(); err != nil {
			return fmt.Errorf("mcrecord: control transition %d: %w", i, err)
		}
	}
	return nil
}

func (r Record) validateMedia() error {
	if err := r.MediaCapture.Validate(); err != nil {
		return err
	}
	if r.MediaCapture == MediaNotCaptured {
		if r.Media != nil {
			return fmt.Errorf("mcrecord: media capture state is %q but a media reference is present", MediaNotCaptured)
		}
		return nil
	}
	if r.Media == nil {
		return fmt.Errorf("mcrecord: media capture state is %q but no media reference is present", MediaCaptured)
	}
	if strings.TrimSpace(r.Media.URI) == "" {
		return fmt.Errorf("mcrecord: media reference URI is required")
	}
	if len(r.Media.Digest) != digestLen {
		return fmt.Errorf("mcrecord: media reference digest must be %d bytes of SHA-256, got %d", digestLen, len(r.Media.Digest))
	}
	if r.Media.SizeBytes <= 0 {
		return fmt.Errorf("mcrecord: media reference size must be positive, got %d", r.Media.SizeBytes)
	}
	return r.Media.Protection.Validate()
}

// AdmissibilityCaveats reports the reasons a court or oversight body
// might reject this record, in the wording of the register that
// identified them. An empty result does not mean the record is
// admissible — it means this package knows of no reason it is not.
func (r Record) AdmissibilityCaveats() []string {
	var out []string
	if r.MediaCapture == MediaNotCaptured {
		out = append(out, "no media was captured: this record is metadata about a session whose content was not retained")
	}
	if r.Media != nil && r.Media.Protection == ProtectionClearRTP {
		// Register §1.4 states the compounding problem directly, and
		// audit findings PSF-11 / XP-02 are the underlying defects.
		out = append(out, "media was captured from a clear-RTP path, which has no cryptographic binding to its source, so it is not admissible-grade (PS-FEATURE-GAPS-2026-09-07 §1.4; audit PSF-11, XP-02)")
	}
	if r.ClockSource == ClockHostRTC {
		out = append(out, "timestamps come from an undisciplined host real-time clock, so the sequence of events is only as good as that clock")
	}
	return out
}

// clone returns a deep copy so that a caller mutating what it was
// handed cannot mutate a chain's own state.
func (r Record) clone() Record {
	out := r
	if r.Participants != nil {
		out.Participants = append([]Participant(nil), r.Participants...)
	}
	if r.Transitions != nil {
		out.Transitions = append([]ControlTransition(nil), r.Transitions...)
	}
	if r.Media != nil {
		media := *r.Media
		media.Digest = append([]byte(nil), r.Media.Digest...)
		out.Media = &media
	}
	return out
}
