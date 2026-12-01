// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"encoding/xml"
	"fmt"
	"net/url"
)

// AUIDGroup is the Application Unique ID of the MCS group document
// (TS 24.481 clause 7.2.3, citing OMA-TS-XDM_Group-V1_1_1's
// Application Unique ID for the group-management XDM application
// usage).
const AUIDGroup = "org.openmobilealliance.groups"

// MIMEGroup is the group document's MIME type (RFC 4826 §3.2 /
// OMA-TS-XDM_Group-V1_1_1, carried unchanged into TS 24.481).
const MIMEGroup = "application/vnd.oma.poc.groups+xml"

// NSGroup is the default document namespace of a group document — the
// OMA PoC list-service namespace (TS 24.481 clause 7.2.2 NOTE; the
// same namespace mcgms.NSListService names for the GKTP document's
// <group> wrapper).
const NSGroup = "urn:oma:xml:poc:list-service"

// NSGroupInfo is the MCS group-info extension namespace carrying the
// 3GPP-specific elements of clause 7.2.4.2 (constituent-group IDs,
// on-network group priority, supported-services enabler/group-media,
// per-member priority and participation flags).
const NSGroupInfo = "urn:3gpp:ns:mcpttGroupInfo:1.0"

// byGroupIDDir is the global-tree subdirectory a group document
// addressed by a group ID lives under (TS 24.481 clause 7.2.10.2).
const byGroupIDDir = "byGroupID"

// GroupSelector is the XCAP document selector of a group document
// addressed by its group ID (TS 24.481 clause 7.2.10.2: the document
// name is the group ID itself).
func GroupSelector(groupID string) string {
	return AUIDGroup + "/global/" + byGroupIDDir + "/" + url.PathEscape(groupID)
}

// GroupMember is one member of a group's <list> (TS 24.481 clause
// 7.2.2 <entry>): its identity, participant type, whether affiliation
// is required on-network, and its priority / reception priority
// (clause 7.2.4.2 priorityType, [0,255]).
type GroupMember struct {
	URI               string
	ParticipantType   string // <participant-type>
	OnNetworkRequired bool   // <on-network-required>
	Priority          uint16 // <user-priority>
	ReceptionPriority uint16 // <user-reception-priority>
}

// GroupConfigDocument is the MCS group document (TS 24.481 clause
// 7.2): the group-configuration counterpart to mcgms.Group, which
// only ever carries members and a media-protection flag "as far as
// key management needs it". This document owns everything else the
// group document defines and mcgms deliberately does not: which MC
// services the group supports, group membership beyond the GMS's own
// authorisation list, the on-network group priority, and the
// constituent-group list of a pre-configured regroup target.
type GroupConfigDocument struct {
	// GroupID is the <list-service> "uri" attribute (clause 7.2.2 a,
	// required).
	GroupID string
	// DisplayName is <list-service>/<display-name> (clause 7.2.2 b).
	DisplayName string
	// SupportedServices is the group's <supported-services> element
	// (clause 7.2.2 e, required — "shall include", one or more): the
	// MC service enabler ICSIs (e.g. mcptt.ICSI, mcvideo.ICSI,
	// mcdata.ICSISDS) this group supports.
	SupportedServices []string
	// Members is the group's <list>/<entry>* (clause 7.2.2).
	Members []GroupMember
	// OnNetworkGroupPriority is <on-network-group-priority> (clause
	// 7.2.4.2, priorityType [0,255]); nil means absent, which clause
	// 7.2.8 states as "the lowest possible priority" — not the same
	// as an explicit 0, so this is a pointer rather than defaulting.
	OnNetworkGroupPriority *uint16
	// ConstituentGroupIDs is <on-network-temporary>/
	// <constituent-MCPTT-group-IDs>/<constituent-MCPTT-group-ID>*
	// (clause 7.2.4.2): the pre-configured regroup target definition
	// — the groups this (temporary) group combines. A non-empty list
	// marks GroupID as a temporary group (clause 7.2.8).
	ConstituentGroupIDs []string
}

// Validate applies the structural rules TS 24.481 clause 7.2 states
// as "shall" for the elements this package models, plus the [0,255]
// priorityType range of clause 7.2.4.2. It does not check that the
// constituent groups of a regroup target actually exist, or that a
// group does not name itself — see ValidateGroupConfig in validate.go,
// which needs the store to look other groups up.
func (d *GroupConfigDocument) Validate() error {
	if d.GroupID == "" {
		return ConstraintFailure("group document needs the list-service uri (TS 24.481 §7.2.2 a)")
	}
	if len(d.SupportedServices) == 0 {
		return ConstraintFailure(fmt.Sprintf("group %q needs at least one supported-services entry (TS 24.481 §7.2.2 e: \"shall include one or more <service> element\")", d.GroupID))
	}
	seenSvc := map[string]bool{}
	for _, svc := range d.SupportedServices {
		if svc == "" {
			return ConstraintFailure(fmt.Sprintf("group %q has an empty supported-services entry", d.GroupID))
		}
		if seenSvc[svc] {
			return ConstraintFailure(fmt.Sprintf("group %q lists supported service %q more than once", d.GroupID, svc))
		}
		seenSvc[svc] = true
	}
	seenMember := map[string]bool{}
	for _, m := range d.Members {
		if m.URI == "" {
			return ConstraintFailure(fmt.Sprintf("group %q has a member entry without a uri (TS 24.481 §7.2.2)", d.GroupID))
		}
		if seenMember[m.URI] {
			return ConstraintFailure(fmt.Sprintf("group %q lists member %q more than once", d.GroupID, m.URI))
		}
		seenMember[m.URI] = true
	}
	if d.OnNetworkGroupPriority != nil && *d.OnNetworkGroupPriority > 255 {
		return ConstraintFailure(fmt.Sprintf("group %q on-network-group-priority must be in [0,255], got %d (TS 24.481 §7.2.4.2 priorityType)", d.GroupID, *d.OnNetworkGroupPriority))
	}
	seenConst := map[string]bool{}
	for _, c := range d.ConstituentGroupIDs {
		if c == "" {
			return ConstraintFailure(fmt.Sprintf("group %q has an empty constituent-MCPTT-group-ID", d.GroupID))
		}
		if c == d.GroupID {
			return ConstraintFailure(fmt.Sprintf("group %q names itself as its own constituent group", d.GroupID))
		}
		if seenConst[c] {
			return ConstraintFailure(fmt.Sprintf("group %q lists constituent group %q more than once", d.GroupID, c))
		}
		seenConst[c] = true
	}
	return nil
}

// ── wire structs ─────────────────────────────────────────────────────

type xmlGroupDoc struct {
	XMLName     xml.Name        `xml:"urn:oma:xml:poc:list-service group"`
	ListService xmlGroupListSvc `xml:"urn:oma:xml:poc:list-service list-service"`
}

type xmlGroupListSvc struct {
	URI                string                 `xml:"uri,attr"`
	DisplayName        string                 `xml:"urn:oma:xml:poc:list-service display-name,omitempty"`
	List               *xmlGroupList          `xml:"urn:oma:xml:poc:list-service list,omitempty"`
	SupportedServices  xmlSupportedServices   `xml:"urn:oma:xml:poc:list-service supported-services"`
	OnNetworkPriority  *uint16                `xml:"urn:3gpp:ns:mcpttGroupInfo:1.0 on-network-group-priority,omitempty"`
	OnNetworkTemporary *xmlOnNetworkTemporary `xml:"urn:3gpp:ns:mcpttGroupInfo:1.0 on-network-temporary,omitempty"`
}

type xmlGroupList struct {
	Entries []xmlGroupMemberEntry `xml:"urn:oma:xml:poc:list-service entry"`
}

type xmlGroupMemberEntry struct {
	URI                   string    `xml:"uri,attr"`
	ParticipantType       string    `xml:"urn:3gpp:ns:mcpttGroupInfo:1.0 participant-type,omitempty"`
	OnNetworkRequired     *xmlEmpty `xml:"urn:3gpp:ns:mcpttGroupInfo:1.0 on-network-required,omitempty"`
	UserPriority          uint16    `xml:"urn:3gpp:ns:mcpttGroupInfo:1.0 user-priority,omitempty"`
	UserReceptionPriority uint16    `xml:"urn:3gpp:ns:mcpttGroupInfo:1.0 user-reception-priority,omitempty"`
}

type xmlSupportedServices struct {
	Service []xmlGroupService `xml:"urn:oma:xml:poc:list-service service"`
}

type xmlGroupService struct {
	Enabler string `xml:"enabler,attr"`
}

type xmlOnNetworkTemporary struct {
	ConstituentGroupIDs xmlConstituentGroupIDs `xml:"urn:3gpp:ns:mcpttGroupInfo:1.0 constituent-MCPTT-group-IDs"`
}

type xmlConstituentGroupIDs struct {
	ID []string `xml:"urn:3gpp:ns:mcpttGroupInfo:1.0 constituent-MCPTT-group-ID"`
}

func marshalGroupMember(m GroupMember) xmlGroupMemberEntry {
	e := xmlGroupMemberEntry{URI: m.URI, ParticipantType: m.ParticipantType, UserPriority: m.Priority, UserReceptionPriority: m.ReceptionPriority}
	if m.OnNetworkRequired {
		e.OnNetworkRequired = &xmlEmpty{}
	}
	return e
}

func parseGroupMember(e xmlGroupMemberEntry) GroupMember {
	return GroupMember{
		URI:               e.URI,
		ParticipantType:   e.ParticipantType,
		OnNetworkRequired: e.OnNetworkRequired != nil,
		Priority:          e.UserPriority,
		ReceptionPriority: e.UserReceptionPriority,
	}
}

// Marshal validates and renders the whole document.
func (d *GroupConfigDocument) Marshal() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	x := xmlGroupDoc{ListService: xmlGroupListSvc{
		URI:               d.GroupID,
		DisplayName:       d.DisplayName,
		OnNetworkPriority: d.OnNetworkGroupPriority,
	}}
	for _, svc := range d.SupportedServices {
		x.ListService.SupportedServices.Service = append(x.ListService.SupportedServices.Service, xmlGroupService{Enabler: svc})
	}
	if len(d.Members) > 0 {
		gl := &xmlGroupList{}
		for _, m := range d.Members {
			gl.Entries = append(gl.Entries, marshalGroupMember(m))
		}
		x.ListService.List = gl
	}
	if len(d.ConstituentGroupIDs) > 0 {
		x.ListService.OnNetworkTemporary = &xmlOnNetworkTemporary{ConstituentGroupIDs: xmlConstituentGroupIDs{ID: d.ConstituentGroupIDs}}
	}
	out, err := xml.Marshal(x)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// ParseGroupConfigDocument decodes and validates a group document.
func ParseGroupConfigDocument(b []byte) (*GroupConfigDocument, error) {
	var x xmlGroupDoc
	if err := xml.Unmarshal(b, &x); err != nil {
		return nil, BadRequest("group document: " + err.Error())
	}
	if x.XMLName.Space != NSGroup {
		return nil, BadRequest(fmt.Sprintf("group document in namespace %q, want %s (TS 24.481 §7.2.2)", x.XMLName.Space, NSGroup))
	}
	d := &GroupConfigDocument{
		GroupID:                x.ListService.URI,
		DisplayName:            x.ListService.DisplayName,
		OnNetworkGroupPriority: x.ListService.OnNetworkPriority,
	}
	for _, svc := range x.ListService.SupportedServices.Service {
		d.SupportedServices = append(d.SupportedServices, svc.Enabler)
	}
	if x.ListService.List != nil {
		for _, e := range x.ListService.List.Entries {
			d.Members = append(d.Members, parseGroupMember(e))
		}
	}
	if x.ListService.OnNetworkTemporary != nil {
		d.ConstituentGroupIDs = x.ListService.OnNetworkTemporary.ConstituentGroupIDs.ID
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return d, nil
}

var groupConfigParts = map[string]func(*GroupConfigDocument) ([]byte, error){
	"supported-services": func(d *GroupConfigDocument) ([]byte, error) {
		x := xmlSupportedServices{}
		for _, svc := range d.SupportedServices {
			x.Service = append(x.Service, xmlGroupService{Enabler: svc})
		}
		return xml.Marshal(x)
	},
	"members": func(d *GroupConfigDocument) ([]byte, error) {
		x := xmlGroupList{}
		for _, m := range d.Members {
			x.Entries = append(x.Entries, marshalGroupMember(m))
		}
		return xml.Marshal(x)
	},
	"constituent-groups": func(d *GroupConfigDocument) ([]byte, error) {
		return xml.Marshal(xmlConstituentGroupIDs{ID: d.ConstituentGroupIDs})
	},
}

// Part renders the named subset of the document, or a NotFound fault
// when name is not one of the fixed set this package serves.
func (d *GroupConfigDocument) Part(name string) ([]byte, error) {
	fn, ok := groupConfigParts[name]
	if !ok {
		return nil, NotFound(fmt.Sprintf("group document has no named subset %q", name))
	}
	return fn(d)
}
