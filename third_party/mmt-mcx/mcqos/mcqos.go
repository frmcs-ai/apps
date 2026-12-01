// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcqos builds the mission-critical QoS invocation any MC
// application sends to the 5G core AF northbound (mmt-studio-5g6g-ha
// nf/af, /naf-session/v1) to obtain a mission-critical dedicated flow
// for a session. It captures the three MC service profiles so voice,
// video and data applications all invoke QoS the same, spec-grounded
// way:
//
//	MCPTT  (TS 23.379 / TS 29.514 §4.2.2.19) → mcpttId,  media AUDIO → 5QI 65
//	MCVideo(TS 23.281 / TS 29.514 §4.2.2.20) → mcVideoId, media VIDEO → 5QI 67
//	MCData (TS 23.282)                        → mcDataId,  media DATA  → 5QI 70
//
// The core PCF derives the MC 5QI + pre-emption-capable ARP from the
// mc*Id + media type (TS 23.501 Table 5.7.4-1 / §5.7.2.2); resPrio
// (TS 29.514 §5.6.3.4) sets the ARP priority level.
//
// The package is catalogue-neutral: which application rides which MC
// service, and at which priority, is a Binding supplied by the
// product's application catalogue (see binding.go). Nothing here
// defaults a service or a priority — an unspecified service or an
// out-of-range ReservPriority is an error, never a substitution.
package mcqos

import (
	"fmt"
	"strconv"
	"strings"
)

func itoa(n int) string { return strconv.Itoa(n) }

// Service is one of the three mission-critical service types. The
// zero value is Unspecified and is rejected by Body and ForBinding:
// a request that never chose a service must not silently become an
// MCPTT invocation.
type Service int

const (
	Unspecified Service = iota
	MCPTT
	MCVideo
	MCData
)

// String names the service for diagnostics.
func (s Service) String() string {
	switch s {
	case MCPTT:
		return "MCPTT"
	case MCVideo:
		return "MCVideo"
	case MCData:
		return "MCData"
	case Unspecified:
		return "Unspecified"
	}
	return "Service(" + itoa(int(s)) + ")"
}

// profile returns the AF QoSRequest attribute that marks the session
// mission-critical for this service (TS 29.514 §4.2.2.19 mcpttId,
// §4.2.2.20 mcVideoId, mcDataId) and the media type the PCF maps to
// the service's MC 5QI (TS 23.501 Table 5.7.4-1). Exhaustive: any
// other value is an error.
func (s Service) profile() (idField, mediaType string, err error) {
	switch s {
	case MCPTT:
		return "mcpttId", "AUDIO", nil
	case MCVideo:
		return "mcVideoId", "VIDEO", nil
	case MCData:
		return "mcDataId", "DATA", nil
	}
	return "", "", fmt.Errorf("mcqos: %s is not a mission-critical service (want MCPTT, MCVideo or MCData)", s)
}

// resPrioPrefix is the literal prefix of every TS 29.514 §5.6.3.4
// ReservPriority enumeration value.
const resPrioPrefix = "PRIO_"

// ReservPriority bounds per TS 29.514 §5.6.3.4 Table 5.6.3.4-1:
// PRIO_1 is the lowest priority, PRIO_16 the highest. The same
// enumeration is carried verbatim in the core's
// codecs/api/sbi/REL19/TS29514_Npcf_PolicyAuthorization.yaml.
const (
	resPrioMin = 1
	resPrioMax = 16
)

// ParseResPrio validates a TS 29.514 §5.6.3.4 ReservPriority value
// ("PRIO_1" … "PRIO_16") and returns its numeric level. The match is
// exact — no case folding, no leading zeros, no whitespace — because
// the value is sent verbatim to the AF, which validates it the same
// way (nf/af rejects anything outside the enumeration).
func ParseResPrio(s string) (int, error) {
	if !strings.HasPrefix(s, resPrioPrefix) {
		return 0, fmt.Errorf("mcqos: %q is not a TS 29.514 §5.6.3.4 ReservPriority (PRIO_1..PRIO_16)", s)
	}
	digits := s[len(resPrioPrefix):]
	n, err := strconv.Atoi(digits)
	if err != nil || strconv.Itoa(n) != digits || n < resPrioMin || n > resPrioMax {
		return 0, fmt.Errorf("mcqos: %q is not a TS 29.514 §5.6.3.4 ReservPriority (PRIO_1..PRIO_16)", s)
	}
	return n, nil
}

// ARP priority-level bounds per TS 23.501 §5.7.2.2: the range is
// 1..15 with 1 the highest priority.
const (
	arpMin = 1
	arpMax = 15
)

// ResPrioFromARP maps a TS 23.501 §5.7.2.2 ARP priority level (1..15,
// 1 highest) onto the TS 29.514 §5.6.3.4 ReservPriority the AF/PCF
// consume (PRIO_1 lowest … PRIO_16 highest): PRIO_n = 17 − arp. An ARP
// outside 1..15 is an error, not clamped — a catalogue that declares
// an impossible ARP must be fixed, not accommodated.
func ResPrioFromARP(arp int) (string, error) {
	if arp < arpMin || arp > arpMax {
		return "", fmt.Errorf("mcqos: ARP priority level %d outside TS 23.501 §5.7.2.2 range %d..%d", arp, arpMin, arpMax)
	}
	return resPrioPrefix + itoa(17-arp), nil
}

// Flow is one service data flow (5-tuple subset) toward the UE. Proto
// is the IP protocol number (17 = UDP for RTP); Dst is the UE CIDR;
// DstPort, when non-zero, makes the SDF filter port-exact.
type Flow struct {
	Proto   int
	Dst     string
	DstPort int
}

// Request is a service-neutral MC QoS invocation.
type Request struct {
	Service  Service
	NotifURI string
	AfAppID  string
	Supi     string
	Dnn      string
	Sst      int
	Sd       string // hex; "" = no SD
	// McID is the MC service identity marking the session MC (the
	// caller's MCPTT/MCVideo/MCData ID).
	McID string
	// ResPrio is the TS 29.514 §5.6.3.4 ReservPriority ("PRIO_1"…
	// "PRIO_16"). When absent the attribute is omitted from the
	// request and the AF applies the spec's own rule for an absent
	// resPrio (TS 29.514 §4.2.2.2 — PRIO_1). Any non-empty value must
	// be a valid enumeration member.
	ResPrio          string
	MarBwUl, MarBwDl string
	Flows            []Flow
}

// Body renders the AF /naf-session QoSRequest JSON object. It always
// subscribes to the bearer-readiness events (TS 29.514 §4.2.5.2) so
// the app can gate on the dedicated flow being ready. It fails when
// the service is unspecified or the ReservPriority is not a
// TS 29.514 §5.6.3.4 enumeration member.
func (r Request) Body() (map[string]any, error) {
	idField, mediaType, err := r.Service.profile()
	if err != nil {
		return nil, err
	}
	if r.ResPrio != "" {
		if _, err := ParseResPrio(r.ResPrio); err != nil {
			return nil, err
		}
	}
	body := map[string]any{
		"notifUri":        r.NotifURI,
		"afAppId":         r.AfAppID,
		"supi":            r.Supi,
		"dnn":             r.Dnn,
		"mediaType":       mediaType,
		idField:           r.McID,
		"subscribeEvents": []string{"SUCCESSFUL_RESOURCES_ALLOCATION", "FAILED_RESOURCES_ALLOCATION"},
	}
	if r.MarBwUl != "" {
		body["marBwUl"] = r.MarBwUl
	}
	if r.MarBwDl != "" {
		body["marBwDl"] = r.MarBwDl
	}
	if r.ResPrio != "" {
		body["resPrio"] = r.ResPrio
	}
	if len(r.Flows) > 0 {
		flows := make([]map[string]any, 0, len(r.Flows))
		for _, f := range r.Flows {
			m := map[string]any{"proto": f.Proto, "dst": f.Dst}
			if f.DstPort > 0 {
				m["dstPort"] = itoa(f.DstPort)
			}
			flows = append(flows, m)
		}
		body["flows"] = flows
	}
	if r.Sst > 0 {
		sn := map[string]any{"sst": r.Sst}
		if r.Sd != "" {
			sn["sd"] = r.Sd
		}
		body["snssai"] = sn
	}
	return body, nil
}
