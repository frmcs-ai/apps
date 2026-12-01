// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mciwf is the MCX side of the interworking function between a
// mission-critical system and a land-mobile-radio (LMR) system — 3GPP
// TS 23.283 V19.5.0 (stage 2) with the stage-3 procedures of TS 29.379
// V19.1.0 (MCPTT, reference point IWF-1) and TS 29.582 V19.0.0 (MCData
// SDS, reference point IWF-2). Built railway-first (GAP-INT-002: the
// GSM-R / VHF transition) and consumed unchanged by the public-safety
// plane (TETRA / P25 / DMR, PROPOSAL V7).
//
// What the IWF is here (TS 23.283 7.3.1, 7.4): the entity that maps
// identities (8.1: every LMR user is known to the MC system as an
// MCPTT ID / MCData ID, every LMR group as an MC group ID; the IWF
// derives the LMR identities from them), affiliates on behalf of its
// homed users (10.1; the IWF uses a configured MC service ID when it
// affiliates itself, 10.1.1.2 NOTE), originates and terminates group
// calls (10.3), private calls (10.4), emergency (10.6) and SDS (10.8)
// toward the MC system, and speaks the legacy side through an adapter
// (the "internal function of the IWF is out of scope", 7.3.1).
//
// Stage 3 on IWF-1 (TS 29.379): the IWF acts toward the MCPTT server
// like a participating function serving its homed users (5.1) —
// its SDP offer carries one speech stream (i=speech) and one media-
// floor control entity (6.6.2.1.1.1), its INVITE carries Session-Expires
// / Supported: timer, P-Asserted-Identity = the IWF's public service
// identity, the g.3gpp.mcptt feature tag and the MCPTT ICSI in
// P-Asserted-Service (6.6.2.1.2); a prearranged group call it
// originates is addressed to the controlling function's PSI with the
// LMR user's MCPTT ID in <mcptt-calling-user-id> (10.1.3.1.1); an
// emergency alert on behalf of an LMR user is a SIP MESSAGE with the
// mcptt-info body (12.1.1); the interworking warning texts are 300
// "LMR end-to-end encryption not permitted", 301 "LMR end-to-end
// encryption required", 302 "LMR codec required" (4.2.2). On IWF-2
// (TS 29.582 9.2.2.2.1) an SDS for a homed user is the standalone SDS
// MESSAGE of TS 24.282 with the resource list, mcdata-info
// request-type one-to-one-sds / group-sds and the SDS SIGNALLING
// PAYLOAD + DATA PAYLOAD of 15.1.2 / 15.1.4 — the mmt-mcx/mcdata client
// already builds exactly that, so the IWF drives it.
//
// What is NOT here, stated: floor-control interworking (10.5) relies on
// TS 29.380, held only as a .doc whose text could not be extracted —
// floor indications are relayed with the TS 24.380 codec this
// module's servers already speak, and the limitation is recorded in
// Status; transcoding (10.7) is a licensing decision before an
// engineering one; encrypted-speech interworking (10.9) and LMR
// security transport (10.12) need the LMR key-management contract of
// the deployed LMR system; the LMR sides themselves are adapters —
// an adapter without a configured gateway reports "not deployed".
package mciwf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcptt"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// LMRSystem is the kind of legacy system behind the adapter
// (TS 23.283 10.13 names analogue FM / TIA-603-D and "other legacy LMR";
// TETRA, P25 and DMR are the digital trunked families).
type LMRSystem string

const (
	SystemTETRA      LMRSystem = "tetra"
	SystemP25        LMRSystem = "p25"
	SystemDMR        LMRSystem = "dmr"
	SystemAnalogueFM LMRSystem = "analogue-fm" // TIA-603-D conventional FM (10.13)
	SystemGSMR       LMRSystem = "gsm-r"       // railway transition (GAP-INT-002)
	SystemLoopback   LMRSystem = "loopback"    // test double: the tester is the LMR side
)

// Warning texts for interworking (TS 29.379 table 4.2.2-1).
const (
	Warn300E2EENotPermitted = "300 LMR end-to-end encryption not permitted"
	Warn301E2EERequired     = "301 LMR end-to-end encryption required"
	Warn302LMRCodecRequired = "302 LMR codec required"
)

// User is one LMR user homed in the IWF (8.1: known to the MC system
// by an MCPTT ID / MCData ID).
type User struct {
	LMRID    string `json:"lmr_id"`                     // the LMR system's own identity (ISSI, radio ID, unit)
	MCPTTID  string `json:"mcptt_id"`                   // MC service ID toward the MCPTT server
	MCDataID string `json:"mcdata_id,omitempty"`        // MC service ID toward the MCData server (defaults to MCPTTID)
	Alias    string `json:"functional_alias,omitempty"` // 8.1: a functional alias of the MC system for role-based LMR addressing
	Display  string `json:"display,omitempty"`
}

// Group is an interworking group (10.2.3): homed in the MC system or in
// the LMR system.
type Group struct {
	LMRID     string `json:"lmr_id"` // talkgroup / channel identity on the LMR side
	MCGroupID string `json:"mc_group_id"`
	HomedIn   string `json:"homed_in"` // "mc" | "lmr" (10.2.3.1)
	Display   string `json:"display,omitempty"`
}

// Map is the identity mapping of 8.1 as a configuration document.
type Map struct {
	System LMRSystem `json:"system"`
	// IWFID is the MC service ID the IWF uses for itself (10.1.1.2 NOTE:
	// "The IWF is configured with an MC service ID for use when the IWF
	// is affiliating itself to the group on behalf of the LMR system").
	IWFID  string  `json:"iwf_id"`
	Users  []User  `json:"users"`
	Groups []Group `json:"groups"`

	byLMR, byMC   map[string]*User
	gByLMR, gByMC map[string]*Group
}

// LoadMap reads and validates the mapping file.
func LoadMap(path string) (*Map, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("mciwf: map: %w", err)
	}
	var m Map
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("mciwf: map %s: %w", path, err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Validate checks the mapping: every identity is a valid MC service /
// group ID (TS 23.280 clause 8 via mcxid), no identity is mapped twice.
func (m *Map) Validate() error {
	var errs []string
	switch m.System {
	case SystemTETRA, SystemP25, SystemDMR, SystemAnalogueFM, SystemGSMR, SystemLoopback:
	default:
		errs = append(errs, fmt.Sprintf("system %q is not tetra, p25, dmr, analogue-fm, gsm-r or loopback", m.System))
	}
	if m.IWFID == "" {
		errs = append(errs, "iwf_id (the IWF's own MC service ID, TS 23.283 10.1.1.2 NOTE) is required")
	} else if _, err := mcxid.NewMCServiceID(m.IWFID); err != nil {
		errs = append(errs, "iwf_id: "+err.Error())
	}
	m.byLMR, m.byMC = map[string]*User{}, map[string]*User{}
	m.gByLMR, m.gByMC = map[string]*Group{}, map[string]*Group{}
	for i := range m.Users {
		u := &m.Users[i]
		if u.LMRID == "" || u.MCPTTID == "" {
			errs = append(errs, fmt.Sprintf("users[%d]: lmr_id and mcptt_id are required", i))
			continue
		}
		if _, err := mcxid.NewMCServiceID(u.MCPTTID); err != nil {
			errs = append(errs, fmt.Sprintf("users[%d] mcptt_id: %v", i, err))
		}
		if u.MCDataID == "" {
			u.MCDataID = u.MCPTTID
		}
		if _, dup := m.byLMR[u.LMRID]; dup {
			errs = append(errs, "LMR user "+u.LMRID+" mapped twice")
		}
		if _, dup := m.byMC[u.MCPTTID]; dup {
			errs = append(errs, "MCPTT ID "+u.MCPTTID+" mapped twice")
		}
		m.byLMR[u.LMRID], m.byMC[u.MCPTTID] = u, u
	}
	for i := range m.Groups {
		g := &m.Groups[i]
		if g.LMRID == "" || g.MCGroupID == "" {
			errs = append(errs, fmt.Sprintf("groups[%d]: lmr_id and mc_group_id are required", i))
			continue
		}
		if _, err := mcxid.NewMCServiceGroupID(g.MCGroupID); err != nil {
			errs = append(errs, fmt.Sprintf("groups[%d] mc_group_id: %v", i, err))
		}
		if g.HomedIn != "mc" && g.HomedIn != "lmr" {
			errs = append(errs, fmt.Sprintf("groups[%d] homed_in must be mc or lmr (TS 23.283 10.2.3.1)", i))
		}
		if _, dup := m.gByLMR[g.LMRID]; dup {
			errs = append(errs, "LMR group "+g.LMRID+" mapped twice")
		}
		if _, dup := m.gByMC[g.MCGroupID]; dup {
			errs = append(errs, "MC group "+g.MCGroupID+" mapped twice")
		}
		m.gByLMR[g.LMRID], m.gByMC[g.MCGroupID] = g, g
	}
	if len(errs) > 0 {
		return errors.New("mciwf: " + strings.Join(errs, "; "))
	}
	return nil
}

// UserByLMR / UserByMC / GroupByLMR / GroupByMC are the identity
// conversions of 8.1 (performed "during exchange of signalling and
// media messages"). An unmapped identity is an error: the IWF never
// invents an MC identity for an LMR party or vice versa.
func (m *Map) UserByLMR(id string) (*User, error) {
	if u, ok := m.byLMR[id]; ok {
		return u, nil
	}
	return nil, fmt.Errorf("mciwf: LMR user %q is not mapped to an MC service ID (TS 23.283 8.1)", id)
}

func (m *Map) UserByMC(id string) (*User, error) {
	if u, ok := m.byMC[id]; ok {
		return u, nil
	}
	return nil, fmt.Errorf("mciwf: MC service ID %q is not homed in this IWF", id)
}

func (m *Map) GroupByLMR(id string) (*Group, error) {
	if g, ok := m.gByLMR[id]; ok {
		return g, nil
	}
	return nil, fmt.Errorf("mciwf: LMR group %q is not an interworking group (TS 23.283 10.2.3)", id)
}

func (m *Map) GroupByMC(id string) (*Group, error) {
	if g, ok := m.gByMC[id]; ok {
		return g, nil
	}
	return nil, fmt.Errorf("mciwf: MC group %q is not an interworking group", id)
}

// HomedIDs lists the MCPTT IDs homed in the IWF (for the MC servers'
// "IWF users" configuration).
func (m *Map) HomedIDs() []string {
	out := make([]string, 0, len(m.Users))
	for _, u := range m.Users {
		out = append(out, u.MCPTTID)
	}
	sort.Strings(out)
	return out
}

// ── the LMR side ───────────────────────────────────────────────────────

// LMRSide is the adapter contract toward the legacy system (7.3.1: the
// LMR side is out of 3GPP scope; each market's gateway implements it).
// Every call may return ErrNotDeployed when the adapter has no gateway.
type LMRSide interface {
	System() LMRSystem
	// GroupCallSetup tells the LMR system an interworking group call
	// started from the MC side (10.3.3.2 step 3 / 10.3.3.4).
	GroupCallSetup(ctx context.Context, group *Group, caller *User, emergency bool) error
	// GroupCallRelease ends it (10.3.3.8).
	GroupCallRelease(ctx context.Context, group *Group) error
	// FloorTaken / FloorIdle relay floor state toward the LMR system
	// (10.5.3 interworking floor control; the LMR side's PTT indication).
	FloorTaken(ctx context.Context, group *Group, talker string) error
	FloorIdle(ctx context.Context, group *Group) error
	// PrivateCallSetup / PrivateCallRelease (10.4).
	PrivateCallSetup(ctx context.Context, from *User, toLMR *User) error
	PrivateCallRelease(ctx context.Context, toLMR *User) error
	// SDS delivers a short data message to an LMR user or group (10.8.6 /
	// 10.8.8: MCData → LMR).
	SDS(ctx context.Context, to string, group bool, text string) error
	// EmergencyAlert delivers an MC emergency alert toward the LMR user /
	// group (10.6.4.2).
	EmergencyAlert(ctx context.Context, group *Group, from *User, cancel bool) error
	// Status is the adapter's /status view (deployed, gateway, counters).
	Status() map[string]any
}

// ErrNotDeployed is returned by an adapter that has no configured
// gateway toward its LMR system.
var ErrNotDeployed = errors.New("mciwf: LMR side not deployed (no gateway configured for this system)")

// Event is what the LMR side reports to the IWF (the mirror of
// LMRSide): a PTT / call on a talkgroup, a private call, an SDS, an
// emergency, from an LMR user.
type Event struct {
	Kind      string    `json:"kind"` // group-call | group-release | ptt-press | ptt-release | private-call | private-release | sds | emergency | emergency-cancel
	LMRUser   string    `json:"lmr_user"`
	LMRGroup  string    `json:"lmr_group,omitempty"`
	LMRTarget string    `json:"lmr_target,omitempty"` // private call / one-to-one SDS target (an LMR user or an MC user's mapped LMR ID)
	Text      string    `json:"text,omitempty"`       // SDS content
	Priority  string    `json:"priority,omitempty"`   // "", "emergency", "imminent-peril" (10.6)
	At        time.Time `json:"at"`
}

// Validate checks an event against the mapping.
func (e *Event) Validate(m *Map) error {
	if e.LMRUser == "" {
		return errors.New("mciwf: event needs lmr_user")
	}
	if _, err := m.UserByLMR(e.LMRUser); err != nil {
		return err
	}
	switch e.Kind {
	case "group-call", "group-release", "ptt-press", "ptt-release", "emergency", "emergency-cancel":
		if e.LMRGroup == "" {
			return fmt.Errorf("mciwf: %s needs lmr_group", e.Kind)
		}
		if _, err := m.GroupByLMR(e.LMRGroup); err != nil {
			return err
		}
	case "private-call":
		if e.LMRTarget == "" {
			return fmt.Errorf("mciwf: %s needs lmr_target", e.Kind)
		}
	case "private-release":
		// the IWF finds the user's private session itself
	case "sds":
		if e.Text == "" || (e.LMRGroup == "" && e.LMRTarget == "") {
			return errors.New("mciwf: sds needs text and lmr_group or lmr_target")
		}
	default:
		return fmt.Errorf("mciwf: unknown event kind %q", e.Kind)
	}
	switch e.Priority {
	case "", "emergency", "imminent-peril":
	default:
		return fmt.Errorf("mciwf: priority %q is not emergency or imminent-peril (TS 23.283 10.6)", e.Priority)
	}
	return nil
}

// ── IWF-1 composition (TS 29.379) ──────────────────────────────────────

// InviteParams is what the IWF performing the participating role puts
// in the INVITE it originates on behalf of an LMR user (6.6.2.1.2,
// 10.1.3.1.1) — the SIP transport of the consuming service fills the
// dialog fields; the SDP offer is the service's audio + floor offer
// (6.6.2.1.1.1) supplied as offer.
type InviteParams struct {
	RequestURI  string              // the controlling function's PSI (10.1.3.1.1 item 6)
	Headers     map[string][]string // Session-Expires, Supported, P-Asserted-Identity, P-Asserted-Service, Accept-Contact
	ContactTags string              // ;+g.3gpp.mcptt;+g.3gpp.icsi-ref="urn:urn-7:3gpp-service.ims.icsi.mcptt"
	ContentType string
	Body        []byte
	Warning     string // a 4.2.2 warning the IWF attaches when it must refuse (empty otherwise)
}

// GroupCallInvite composes the on-demand prearranged group call INVITE
// the IWF originates for an LMR user (10.1.3.1.1 with 6.6.2.1.2):
// mcptt-info with <session-type> prearranged, <mcptt-request-uri> = the
// MC group, <mcptt-calling-user-id> = the LMR user's MCPTT ID (item 7),
// the SDP offer as the last part, emergency / imminent-peril indicated
// per 6.4.1 through <emergency-ind> / <imminent-peril-ind>.
func GroupCallInvite(m *Map, controllingPSI string, lmrUser, lmrGroup string, priority string, offer []byte, sessionExpires int) (*InviteParams, error) {
	u, err := m.UserByLMR(lmrUser)
	if err != nil {
		return nil, err
	}
	g, err := m.GroupByLMR(lmrGroup)
	if err != nil {
		return nil, err
	}
	if controllingPSI == "" {
		return nil, errors.New("mciwf: the controlling MCPTT function's PSI is required (TS 29.379 10.1.3.1.1 item 2)")
	}
	info := &mcptt.Info{SessionType: mcptt.SessionPrearranged, RequestURI: g.MCGroupID, CallingUserID: u.MCPTTID}
	t := true
	switch priority {
	case "emergency":
		info.EmergencyInd = &t
	case "imminent-peril":
		info.AnyExt = "<imminent-peril-ind>true</imminent-peril-ind>"
	case "":
	default:
		return nil, fmt.Errorf("mciwf: priority %q", priority)
	}
	infoXML, err := info.Marshal()
	if err != nil {
		return nil, err
	}
	ct, body, err := mcptt.JoinBodies([]mcptt.Part{{ContentType: mcptt.MIMEInfo, Data: infoXML}, {ContentType: mcptt.MIMESDP, Data: offer}}, "iwf-group")
	if err != nil {
		return nil, err
	}
	return &InviteParams{RequestURI: controllingPSI, Headers: participatingHeaders(m.IWFID, sessionExpires), ContactTags: mcptt.ContactFeatureParams, ContentType: ct, Body: body}, nil
}

// PrivateCallInvite composes the private call INVITE the IWF originates
// for an LMR user toward an MC user (TS 29.379 11.1.2.1.1 / 11.2.1.1 by
// the client procedure of TS 24.379 11.1.1.2.1.1: session-type private,
// resource list naming the MC user, Answer-Mode, feature tags), addressed
// to the participating function's PSI of the called user.
func PrivateCallInvite(m *Map, participatingPSI string, lmrUser, mcUser, answerMode string, offer []byte, sessionExpires int) (*InviteParams, error) {
	u, err := m.UserByLMR(lmrUser)
	if err != nil {
		return nil, err
	}
	if _, err := mcxid.NewMCServiceID(mcUser); err != nil {
		return nil, fmt.Errorf("mciwf: called MC user: %w", err)
	}
	if participatingPSI == "" {
		return nil, errors.New("mciwf: the participating function's PSI is required (TS 24.379 11.1.1.2.1.1 item 1)")
	}
	switch answerMode {
	case mcptt.AnswerModeAuto, mcptt.AnswerModeManual:
	default:
		return nil, fmt.Errorf("mciwf: answer mode %q is not Auto or Manual (RFC 5373)", answerMode)
	}
	infoXML, err := (&mcptt.Info{SessionType: mcptt.SessionPrivate, CallingUserID: u.MCPTTID}).Marshal()
	if err != nil {
		return nil, err
	}
	rl, err := mcptt.MarshalResourceList([]string{mcUser})
	if err != nil {
		return nil, err
	}
	ct, body, err := mcptt.JoinBodies([]mcptt.Part{{ContentType: mcptt.MIMEInfo, Data: infoXML}, {ContentType: mcptt.MIMEResourceLists, Data: rl}, {ContentType: mcptt.MIMESDP, Data: offer}}, "iwf-private")
	if err != nil {
		return nil, err
	}
	h := participatingHeaders(m.IWFID, sessionExpires)
	h["Answer-Mode"] = []string{answerMode}
	return &InviteParams{RequestURI: participatingPSI, Headers: h, ContactTags: mcptt.ContactFeatureParams, ContentType: ct, Body: body}, nil
}

// EmergencyAlertMessage composes the SIP MESSAGE for an emergency
// notification on behalf of an LMR user (TS 29.379 12.1.1: Request-URI
// the controlling function's PSI, mcptt-info with <emergency-ind> and
// <alert-ind> true, <mcptt-calling-user-id> the LMR user's MCPTT ID,
// P-Asserted-Identity the IWF's PSI); cancel sets alert-ind false.
func EmergencyAlertMessage(m *Map, controllingPSI, lmrUser, lmrGroup string, cancel bool) (*InviteParams, error) {
	u, err := m.UserByLMR(lmrUser)
	if err != nil {
		return nil, err
	}
	g, err := m.GroupByLMR(lmrGroup)
	if err != nil {
		return nil, err
	}
	if controllingPSI == "" {
		return nil, errors.New("mciwf: the controlling MCPTT function's PSI is required (TS 29.379 12.1.1 item 4)")
	}
	t, f := true, false
	info := &mcptt.Info{RequestURI: g.MCGroupID, CallingUserID: u.MCPTTID, EmergencyInd: &t, AlertInd: &t}
	if cancel {
		info.AlertInd = &f
		info.EmergencyInd = &f
	}
	infoXML, err := info.Marshal()
	if err != nil {
		return nil, err
	}
	return &InviteParams{RequestURI: controllingPSI, Headers: map[string][]string{"P-Asserted-Identity": {"<" + m.IWFID + ">"}, "P-Asserted-Service": {mcptt.ICSI}}, ContentType: mcptt.MIMEInfo, Body: infoXML}, nil
}

func participatingHeaders(iwfID string, sessionExpires int) map[string][]string {
	h := map[string][]string{
		"Supported":           {"timer"},
		"P-Asserted-Identity": {"<" + iwfID + ">"},
		"P-Asserted-Service":  {mcptt.ICSI},
		"Accept-Contact":      {mcptt.AcceptContactMCPTT, mcptt.AcceptContactICSI},
	}
	if sessionExpires > 0 {
		h["Session-Expires"] = []string{fmt.Sprint(sessionExpires)} // refresher omitted (6.6.2.1.2 item 1)
	}
	return h
}

// ── state ──────────────────────────────────────────────────────────────

// Session is one interworked call the IWF tracks (10.10 simultaneous
// interworked calls: one per group / private pair).
type Session struct {
	Kind      string    `json:"kind"` // group | private
	MCGroup   string    `json:"mc_group,omitempty"`
	LMRGroup  string    `json:"lmr_group,omitempty"`
	MCUser    string    `json:"mc_user,omitempty"`
	LMRUser   string    `json:"lmr_user,omitempty"`
	Origin    string    `json:"origin"` // mc | lmr
	CallID    string    `json:"call_id"`
	Priority  string    `json:"priority,omitempty"`
	State     string    `json:"state"` // inviting | established | released
	Talker    string    `json:"talker,omitempty"`
	StartedAt time.Time `json:"started_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// State keeps the IWF's sessions and counters.
type State struct {
	mu       sync.Mutex
	sessions map[string]*Session
	stats    map[string]int
	now      func() time.Time
}

func NewState(now func() time.Time) *State {
	if now == nil {
		now = time.Now
	}
	return &State{sessions: map[string]*Session{}, stats: map[string]int{}, now: now}
}

func (s *State) Put(sess Session) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.UpdatedAt = s.now().UTC()
	if sess.StartedAt.IsZero() {
		sess.StartedAt = sess.UpdatedAt
	}
	cp := sess
	s.sessions[sess.CallID] = &cp
	s.stats["sessions_"+sess.Origin]++
	return &cp
}

func (s *State) Update(callID string, fn func(*Session)) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[callID]
	if !ok {
		return nil, false
	}
	fn(sess)
	sess.UpdatedAt = s.now().UTC()
	cp := *sess
	return &cp, true
}

func (s *State) ByGroup(mcGroup string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sess := range s.sessions {
		if sess.Kind == "group" && sess.MCGroup == mcGroup && sess.State != "released" {
			cp := *sess
			return &cp
		}
	}
	return nil
}

func (s *State) Count(k string) {
	s.mu.Lock()
	s.stats[k]++
	s.mu.Unlock()
}

func (s *State) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		list = append(list, *sess)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].StartedAt.Before(list[j].StartedAt) })
	out := map[string]any{"sessions": list}
	for k, v := range s.stats {
		out[k] = v
	}
	return out
}
