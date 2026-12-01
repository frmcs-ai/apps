// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"encoding/xml"
	"fmt"
)

// AUIDUserProfile is the Application Unique ID of the MCPTT user
// profile configuration document (TS 24.484 clause 8.3.2.2).
const AUIDUserProfile = "org.3gpp.mcptt.user-profile"

// MIMEUserProfile is its MIME type (clause 8.3.2.5).
const MIMEUserProfile = "application/vnd.3gpp.mcptt-user-profile+xml"

// NSUserProfile is its default document namespace (clause 8.3.2.4).
const NSUserProfile = "urn:3gpp:mcptt:user-profile:1.0"

// GroupMembership is one group in a user profile's on-network or
// off-network group list (TS 24.484 clause 8.3.2.1 items 9–10,
// <MCPTTGroupInfo>/<entry>), carrying the member's relative
// presentation priority for that group (clause 8.3.2.7, corresponding
// to TS 24.483 clauses 5.2.48B7 / 5.2.53B): an integer in [0,255].
// Priority 0 and an absent element are the same "lowest possible
// priority" (clause 8.3.2.7), so this package omits the element on
// the wire when Priority is 0.
type GroupMembership struct {
	GroupID  string
	Priority uint16
}

// UserProfileDocument is the MCPTT user profile configuration
// document (TS 24.484 clause 8.3): the operational subset — identity
// and alias bindings, the services the user is authorised for, the
// ruleset actions this estate's optional-services procedures actually
// consume (mcxsip/mcpttsrv/services.go), emergency / imminent-peril /
// alert authorisation, and on-network / off-network group membership
// with priority. See doc.go for why the full ~150-element ruleset is
// not modelled.
type UserProfileDocument struct {
	// XUIURI is the "XUI-URI" attribute (clause 8.3.2.1 item 1,
	// required): the MC service user's identity.
	XUIURI string
	// ProfileIndex is the "user-profile-index" attribute (item 4,
	// required).
	ProfileIndex uint8
	Name         string // <Name> (item 2)
	ProfileName  string // <ProfileName> (item 6)
	// Active is <Status> (item 3, required): whether the profile is
	// enabled.
	Active bool
	// MCPTTUserID is <Common>/<MCPTTUserID>/<uri-entry> (item 8.c,
	// required).
	MCPTTUserID string
	// MissionCriticalOrganization is
	// <Common>/<MissionCriticalOrganization> (item 8.g, required).
	MissionCriticalOrganization string
	// Aliases is <Common>/<UserAlias>/<alias-entry>* (item 8.b,
	// required — at least one) — the alias bindings.
	Aliases []string

	// AuthorizedServices are the MC service enablers (ICSI values;
	// e.g. mcptt.ICSI, mcvideo.ICSI, mcdata.ICSISDS) this profile
	// authorises the user for.
	AuthorizedServices []string

	// The ruleset actions (clause 8.3.2.1 item 11.b) the optional
	// MCPTT services of this estate actually decide on — the same
	// subset mcxsip/mcpttsrv/services.go reads today from local JSON.
	AllowPrivateCall            bool // <allow-private-call> (item 11.b.vii)
	AllowPrivateCallToAnyUser   bool // <allow-private-call-to-any-user> (item 11.b.xxvii)
	AllowRegroup                bool // <allow-regroup> (item 11.b.xxviii)
	AllowBroadcastGroupCall     bool // <allow-create-group-broadcast-group> (item 11.b.xxxvi)
	AllowAmbientListeningLocal  bool // <allow-request-locally-initiated-ambient-listening> (item 11.b.xxxviii.D)
	AllowAmbientListeningRemote bool // <allow-request-remote-initiated-ambient-listening> (item 11.b.xxxviii.C)

	// Emergency / imminent-peril authorisation (clause 8.3.2.1 item
	// 8.e.ii–v).
	EmergencyGroupCallAuthorized bool   // <EmergencyCall>/<MCPTTGroupInitiation>
	ImminentPerilCallAuthorized  bool   // <ImminentPerilCall>/<MCPTTGroupInitiation>
	EmergencyAlertAuthorized     bool   // <EmergencyAlert>
	GroupCallPriority            uint32 // <Priority>, type nonNegativeInteger (clause 8.3.2.7); no upper bound is normative at this clause

	// On-network / off-network parameters (clause 8.3.2.1 items 9–10).
	OnNetworkGroups                []GroupMembership // <OnNetwork>/<MCPTTGroupInfo>
	OffNetworkGroups               []GroupMembership // <OffNetwork>/<MCPTTGroupInfo>
	MaxAffiliationsN2              uint32            // <OnNetwork>/<MaxAffiliationsN2>
	MaxSimultaneousTransmissionsN7 uint32            // <OnNetwork>/<MaxSimultaneousTransmissionsN7>
	PrivateEmergencyAlertTarget    string            // <OnNetwork>/<PrivateEmergencyAlert>/<entry>
}

// Validate applies the structural rules TS 24.484 clause 8.3.2.1
// states as "shall" for the elements this package models, plus the
// [0,255] range clause 8.3.2.7 states for RelativePresentationPriority.
// It does not — and cannot, on its own — check that a group a member
// belongs to actually supports a service this profile authorises, or
// that groups referenced exist at all: see ValidateUserProfileGroups
// in validate.go, which needs the group configuration store.
func (d *UserProfileDocument) Validate() error {
	if d.XUIURI == "" {
		return ConstraintFailure("user profile document needs the XUI-URI attribute (TS 24.484 §8.3.2.1 item 1)")
	}
	if d.MCPTTUserID == "" {
		return ConstraintFailure("user profile document needs the MCPTTUserID (TS 24.484 §8.3.2.1 item 8.c)")
	}
	if d.MissionCriticalOrganization == "" {
		return ConstraintFailure("user profile document needs the MissionCriticalOrganization (TS 24.484 §8.3.2.1 item 8.g)")
	}
	if len(d.Aliases) == 0 {
		return ConstraintFailure("user profile document needs at least one alias binding (TS 24.484 §8.3.2.1 item 8.b)")
	}
	seenAlias := map[string]bool{}
	for _, a := range d.Aliases {
		if a == "" {
			return ConstraintFailure("an alias-entry cannot be empty (TS 24.484 §8.3.2.1 item 8.b)")
		}
		if seenAlias[a] {
			return ConstraintFailure(fmt.Sprintf("alias %q is bound more than once", a))
		}
		seenAlias[a] = true
	}
	if err := validateMemberships("OnNetwork", d.OnNetworkGroups); err != nil {
		return err
	}
	if err := validateMemberships("OffNetwork", d.OffNetworkGroups); err != nil {
		return err
	}
	return nil
}

func validateMemberships(where string, ms []GroupMembership) error {
	seen := map[string]bool{}
	for _, m := range ms {
		if m.GroupID == "" {
			return ConstraintFailure(fmt.Sprintf("a %s group-membership entry needs a group ID", where))
		}
		if seen[m.GroupID] {
			return ConstraintFailure(fmt.Sprintf("%s lists group %q more than once", where, m.GroupID))
		}
		seen[m.GroupID] = true
		if m.Priority > 255 {
			return ConstraintFailure(fmt.Sprintf("%s RelativePresentationPriority of group %q must be in [0,255], got %d (TS 24.484 §8.3.2.7)", where, m.GroupID, m.Priority))
		}
	}
	return nil
}

// ── wire structs ─────────────────────────────────────────────────────
//
// Every nested element is its own struct field with its own fully
// qualified tag (no "parent>child" chained tags): encoding/xml does
// not reliably round-trip a namespaced leaf through an unnamespaced
// synthetic wrapper produced by a chained tag, so mcgms's convention
// of one struct per XML level is followed throughout.

type xmlUserProfile struct {
	XMLName            xml.Name               `xml:"urn:3gpp:mcptt:user-profile:1.0 mcptt-user-profile"`
	XUIURI             string                 `xml:"XUI-URI,attr"`
	ProfileIndex       uint8                  `xml:"user-profile-index,attr"`
	Name               string                 `xml:"urn:3gpp:mcptt:user-profile:1.0 Name,omitempty"`
	Status             bool                   `xml:"urn:3gpp:mcptt:user-profile:1.0 Status"`
	ProfileName        string                 `xml:"urn:3gpp:mcptt:user-profile:1.0 ProfileName,omitempty"`
	Common             xmlUserProfileCommon   `xml:"urn:3gpp:mcptt:user-profile:1.0 Common"`
	OnNetwork          *xmlUserProfileOnNet   `xml:"urn:3gpp:mcptt:user-profile:1.0 OnNetwork,omitempty"`
	OffNetwork         *xmlUserProfileOffNet  `xml:"urn:3gpp:mcptt:user-profile:1.0 OffNetwork,omitempty"`
	AuthorizedServices *xmlAuthorizedServices `xml:"urn:3gpp:mcptt:user-profile:1.0 authorized-services,omitempty"`
	Ruleset            xmlUserProfileRuleset  `xml:"urn:ietf:params:xml:ns:common-policy ruleset"`
}

type xmlAuthorizedServices struct {
	Service []string `xml:"urn:3gpp:mcptt:user-profile:1.0 service"`
}

type xmlUserProfileCommon struct {
	UserAlias                   xmlUserAlias            `xml:"urn:3gpp:mcptt:user-profile:1.0 UserAlias"`
	MCPTTUserID                 xmlURIEntry             `xml:"urn:3gpp:mcptt:user-profile:1.0 MCPTTUserID"`
	GroupCall                   xmlUserProfileGroupCall `xml:"urn:3gpp:mcptt:user-profile:1.0 MCPTT-group-call"`
	MissionCriticalOrganization string                  `xml:"urn:3gpp:mcptt:user-profile:1.0 MissionCriticalOrganization"`
}

type xmlUserAlias struct {
	Entries []string `xml:"urn:3gpp:mcptt:user-profile:1.0 alias-entry"`
}

type xmlURIEntry struct {
	URI string `xml:"urn:3gpp:mcptt:user-profile:1.0 uri-entry"`
}

type xmlUserProfileGroupCall struct {
	Emergency      xmlGroupInitiation  `xml:"urn:3gpp:mcptt:user-profile:1.0 EmergencyCall"`
	ImminentPeril  xmlGroupInitiation  `xml:"urn:3gpp:mcptt:user-profile:1.0 ImminentPerilCall"`
	EmergencyAlert xmlUserProfileEntry `xml:"urn:3gpp:mcptt:user-profile:1.0 EmergencyAlert"`
	Priority       uint32              `xml:"urn:3gpp:mcptt:user-profile:1.0 Priority"`
}

// xmlGroupInitiation is <EmergencyCall> / <ImminentPerilCall>, each
// wrapping one <MCPTTGroupInitiation> element (clause 8.3.2.1 items
// 8.e.ii–iii).
type xmlGroupInitiation struct {
	Initiation xmlUserProfileEntry `xml:"urn:3gpp:mcptt:user-profile:1.0 MCPTTGroupInitiation"`
}

// xmlUserProfileEntry wraps a single, optional <entry> element. The
// authorisation it represents (this estate never needs the target URI
// itself, only whether the authorisation is granted) reduces to
// whether Entry is present; when this package writes one, the "uri"
// attribute carries authorizedEntryURI.
type xmlUserProfileEntry struct {
	Entry *xmlEntryURI `xml:"urn:3gpp:mcptt:user-profile:1.0 entry,omitempty"`
}

type xmlEntryURI struct {
	URI string `xml:"uri,attr"`
}

const authorizedEntryURI = "authorized"

type xmlUserProfileOnNet struct {
	Index                          string              `xml:"index,attr,omitempty"`
	GroupInfo                      xmlMCPTTGroupInfo   `xml:"urn:3gpp:mcptt:user-profile:1.0 MCPTTGroupInfo"`
	MaxAffiliationsN2              uint32              `xml:"urn:3gpp:mcptt:user-profile:1.0 MaxAffiliationsN2"`
	MaxSimultaneousTransmissionsN7 uint32              `xml:"urn:3gpp:mcptt:user-profile:1.0 MaxSimultaneousTransmissionsN7"`
	PrivateEmergencyAlert          xmlUserProfileEntry `xml:"urn:3gpp:mcptt:user-profile:1.0 PrivateEmergencyAlert"`
}

type xmlUserProfileOffNet struct {
	Index     string            `xml:"index,attr,omitempty"`
	GroupInfo xmlMCPTTGroupInfo `xml:"urn:3gpp:mcptt:user-profile:1.0 MCPTTGroupInfo"`
}

type xmlMCPTTGroupInfo struct {
	Entries []xmlGroupMembershipEntry `xml:"urn:3gpp:mcptt:user-profile:1.0 entry"`
}

type xmlGroupMembershipEntry struct {
	URI    string                      `xml:"uri,attr"`
	Index  string                      `xml:"index,attr,omitempty"`
	AnyExt *xmlGroupMembershipEntryExt `xml:"urn:3gpp:mcptt:user-profile:1.0 anyExt,omitempty"`
}

// xmlGroupMembershipEntryExt is the <entry>'s <anyExt> element
// carrying <RelativePresentationPriority> (clause 8.3.2.7).
type xmlGroupMembershipEntryExt struct {
	Priority uint16 `xml:"urn:3gpp:mcptt:user-profile:1.0 RelativePresentationPriority,omitempty"`
}

func marshalMembership(m GroupMembership) xmlGroupMembershipEntry {
	e := xmlGroupMembershipEntry{URI: m.GroupID}
	if m.Priority != 0 {
		e.AnyExt = &xmlGroupMembershipEntryExt{Priority: m.Priority}
	}
	return e
}

func parseMembership(e xmlGroupMembershipEntry) GroupMembership {
	m := GroupMembership{GroupID: e.URI}
	if e.AnyExt != nil {
		m.Priority = e.AnyExt.Priority
	}
	return m
}

// xmlUserProfileRuleset carries the ruleset actions this estate reads
// (clause 8.3.2.1 item 11), conforming to IETF RFC 4745's
// common-policy shape with a single unconditional <rule>.
type xmlUserProfileRuleset struct {
	Rule xmlUserProfileRule `xml:"urn:ietf:params:xml:ns:common-policy rule"`
}

type xmlUserProfileRule struct {
	Actions xmlUserProfileActions `xml:"urn:ietf:params:xml:ns:common-policy actions"`
}

type xmlUserProfileActions struct {
	AllowPrivateCall          *xmlEmpty             `xml:"urn:3gpp:mcptt:user-profile:1.0 allow-private-call,omitempty"`
	AllowPrivateCallToAnyUser *xmlEmpty             `xml:"urn:3gpp:mcptt:user-profile:1.0 allow-private-call-to-any-user,omitempty"`
	AllowRegroup              *xmlEmpty             `xml:"urn:3gpp:mcptt:user-profile:1.0 allow-regroup,omitempty"`
	AllowBroadcastGroupCall   *xmlEmpty             `xml:"urn:3gpp:mcptt:user-profile:1.0 allow-create-group-broadcast-group,omitempty"`
	AnyExt                    *xmlUserProfileActExt `xml:"urn:3gpp:mcptt:user-profile:1.0 anyExt,omitempty"`
}

// xmlUserProfileActExt is the <actions>/<anyExt> element carrying the
// two ambient-listening authorisations (clause 8.3.2.1 item
// 11.b.xxxviii.C/D).
type xmlUserProfileActExt struct {
	AllowAmbientListeningLocal  *xmlEmpty `xml:"urn:3gpp:mcptt:user-profile:1.0 allow-request-locally-initiated-ambient-listening,omitempty"`
	AllowAmbientListeningRemote *xmlEmpty `xml:"urn:3gpp:mcptt:user-profile:1.0 allow-request-remote-initiated-ambient-listening,omitempty"`
}

type xmlEmpty struct{}

func flag(b bool) *xmlEmpty {
	if b {
		return &xmlEmpty{}
	}
	return nil
}

func entryIf(b bool) *xmlEntryURI {
	if b {
		return &xmlEntryURI{URI: authorizedEntryURI}
	}
	return nil
}

// Marshal validates and renders the whole document.
func (d *UserProfileDocument) Marshal() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	x := xmlUserProfile{
		XUIURI:       d.XUIURI,
		ProfileIndex: d.ProfileIndex,
		Name:         d.Name,
		Status:       d.Active,
		ProfileName:  d.ProfileName,
		Common: xmlUserProfileCommon{
			UserAlias:                   xmlUserAlias{Entries: d.Aliases},
			MCPTTUserID:                 xmlURIEntry{URI: d.MCPTTUserID},
			MissionCriticalOrganization: d.MissionCriticalOrganization,
			GroupCall: xmlUserProfileGroupCall{
				Emergency:      xmlGroupInitiation{Initiation: xmlUserProfileEntry{Entry: entryIf(d.EmergencyGroupCallAuthorized)}},
				ImminentPeril:  xmlGroupInitiation{Initiation: xmlUserProfileEntry{Entry: entryIf(d.ImminentPerilCallAuthorized)}},
				EmergencyAlert: xmlUserProfileEntry{Entry: entryIf(d.EmergencyAlertAuthorized)},
				Priority:       d.GroupCallPriority,
			},
		},
	}
	actions := xmlUserProfileActions{
		AllowPrivateCall:          flag(d.AllowPrivateCall),
		AllowPrivateCallToAnyUser: flag(d.AllowPrivateCallToAnyUser),
		AllowRegroup:              flag(d.AllowRegroup),
		AllowBroadcastGroupCall:   flag(d.AllowBroadcastGroupCall),
	}
	if d.AllowAmbientListeningLocal || d.AllowAmbientListeningRemote {
		actions.AnyExt = &xmlUserProfileActExt{
			AllowAmbientListeningLocal:  flag(d.AllowAmbientListeningLocal),
			AllowAmbientListeningRemote: flag(d.AllowAmbientListeningRemote),
		}
	}
	x.Ruleset = xmlUserProfileRuleset{Rule: xmlUserProfileRule{Actions: actions}}
	if len(d.AuthorizedServices) > 0 {
		x.AuthorizedServices = &xmlAuthorizedServices{Service: d.AuthorizedServices}
	}
	if len(d.OnNetworkGroups) > 0 || d.MaxAffiliationsN2 > 0 || d.MaxSimultaneousTransmissionsN7 > 0 || d.PrivateEmergencyAlertTarget != "" {
		on := &xmlUserProfileOnNet{MaxAffiliationsN2: d.MaxAffiliationsN2, MaxSimultaneousTransmissionsN7: d.MaxSimultaneousTransmissionsN7}
		for _, m := range d.OnNetworkGroups {
			on.GroupInfo.Entries = append(on.GroupInfo.Entries, marshalMembership(m))
		}
		if d.PrivateEmergencyAlertTarget != "" {
			on.PrivateEmergencyAlert = xmlUserProfileEntry{Entry: &xmlEntryURI{URI: d.PrivateEmergencyAlertTarget}}
		}
		x.OnNetwork = on
	}
	if len(d.OffNetworkGroups) > 0 {
		off := &xmlUserProfileOffNet{}
		for _, m := range d.OffNetworkGroups {
			off.GroupInfo.Entries = append(off.GroupInfo.Entries, marshalMembership(m))
		}
		x.OffNetwork = off
	}
	out, err := xml.Marshal(x)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// ParseUserProfileDocument decodes and validates a user profile
// document.
func ParseUserProfileDocument(b []byte) (*UserProfileDocument, error) {
	var x xmlUserProfile
	if err := xml.Unmarshal(b, &x); err != nil {
		return nil, BadRequest("user profile document: " + err.Error())
	}
	if x.XMLName.Space != NSUserProfile {
		return nil, BadRequest(fmt.Sprintf("user profile document in namespace %q, want %s (TS 24.484 §8.3.2.4)", x.XMLName.Space, NSUserProfile))
	}
	d := &UserProfileDocument{
		XUIURI:                       x.XUIURI,
		ProfileIndex:                 x.ProfileIndex,
		Name:                         x.Name,
		ProfileName:                  x.ProfileName,
		Active:                       x.Status,
		MCPTTUserID:                  x.Common.MCPTTUserID.URI,
		MissionCriticalOrganization:  x.Common.MissionCriticalOrganization,
		Aliases:                      x.Common.UserAlias.Entries,
		EmergencyGroupCallAuthorized: x.Common.GroupCall.Emergency.Initiation.Entry != nil,
		ImminentPerilCallAuthorized:  x.Common.GroupCall.ImminentPeril.Initiation.Entry != nil,
		EmergencyAlertAuthorized:     x.Common.GroupCall.EmergencyAlert.Entry != nil,
		GroupCallPriority:            x.Common.GroupCall.Priority,
		AllowPrivateCall:             x.Ruleset.Rule.Actions.AllowPrivateCall != nil,
		AllowPrivateCallToAnyUser:    x.Ruleset.Rule.Actions.AllowPrivateCallToAnyUser != nil,
		AllowRegroup:                 x.Ruleset.Rule.Actions.AllowRegroup != nil,
		AllowBroadcastGroupCall:      x.Ruleset.Rule.Actions.AllowBroadcastGroupCall != nil,
	}
	if x.Ruleset.Rule.Actions.AnyExt != nil {
		d.AllowAmbientListeningLocal = x.Ruleset.Rule.Actions.AnyExt.AllowAmbientListeningLocal != nil
		d.AllowAmbientListeningRemote = x.Ruleset.Rule.Actions.AnyExt.AllowAmbientListeningRemote != nil
	}
	if x.AuthorizedServices != nil {
		d.AuthorizedServices = x.AuthorizedServices.Service
	}
	if x.OnNetwork != nil {
		d.MaxAffiliationsN2 = x.OnNetwork.MaxAffiliationsN2
		d.MaxSimultaneousTransmissionsN7 = x.OnNetwork.MaxSimultaneousTransmissionsN7
		if x.OnNetwork.PrivateEmergencyAlert.Entry != nil {
			d.PrivateEmergencyAlertTarget = x.OnNetwork.PrivateEmergencyAlert.Entry.URI
		}
		for _, e := range x.OnNetwork.GroupInfo.Entries {
			d.OnNetworkGroups = append(d.OnNetworkGroups, parseMembership(e))
		}
	}
	if x.OffNetwork != nil {
		for _, e := range x.OffNetwork.GroupInfo.Entries {
			d.OffNetworkGroups = append(d.OffNetworkGroups, parseMembership(e))
		}
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return d, nil
}

var userProfileParts = map[string]func(*UserProfileDocument) ([]byte, error){
	"aliases": func(d *UserProfileDocument) ([]byte, error) {
		return xml.Marshal(xmlUserAlias{Entries: d.Aliases})
	},
	"authorized-services": func(d *UserProfileDocument) ([]byte, error) {
		return xml.Marshal(xmlAuthorizedServices{Service: d.AuthorizedServices})
	},
	"on-network": func(d *UserProfileDocument) ([]byte, error) {
		on := xmlUserProfileOnNet{MaxAffiliationsN2: d.MaxAffiliationsN2, MaxSimultaneousTransmissionsN7: d.MaxSimultaneousTransmissionsN7}
		for _, m := range d.OnNetworkGroups {
			on.GroupInfo.Entries = append(on.GroupInfo.Entries, marshalMembership(m))
		}
		return xml.Marshal(on)
	},
	"off-network": func(d *UserProfileDocument) ([]byte, error) {
		off := xmlUserProfileOffNet{}
		for _, m := range d.OffNetworkGroups {
			off.GroupInfo.Entries = append(off.GroupInfo.Entries, marshalMembership(m))
		}
		return xml.Marshal(off)
	},
}

// Part renders the named subset of the document, or a NotFound fault
// when name is not one of the fixed set this package serves.
func (d *UserProfileDocument) Part(name string) ([]byte, error) {
	fn, ok := userProfileParts[name]
	if !ok {
		return nil, NotFound(fmt.Sprintf("user profile document has no named subset %q", name))
	}
	return fn(d)
}
