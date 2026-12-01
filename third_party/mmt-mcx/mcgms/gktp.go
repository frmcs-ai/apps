// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcgms implements MC group management key distribution: the
// group management server (GMS) and client (GMC) procedures of
// 3GPP TS 24.481 clause 6.3.13 (group document subscription and
// notification over SIP SUBSCRIBE / NOTIFY, IETF RFC 6665 with the
// xcap-diff event package of RFC 5875) carrying the MCS group key
// transport payloads (GKTP) document of clause 7.7, whose <GKTP>
// elements are the MIKEY-SAKKE I_MESSAGEs of clause 7.4 that
// distribute the group master key (GMK) per 3GPP TS 33.180 clause 5.7
// and Annex E.2. The procedures are transport-agnostic: they speak
// mcdata.Request / mcdata.Response / mcdata.Outgoing and every product
// plane mounts them behind its own SIP adapter.
package mcgms

import (
	"bytes"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Namespaces and identifiers.
const (
	// NSListService is the OMA PoC list-service namespace of the
	// <group> / <list-service> elements (OMA-SUP-XSD_poc_listService-
	// V1_0_2, TS 24.481 7.7.2).
	NSListService = "urn:oma:xml:poc:list-service"
	// NSGKTP is the MCS GKTP extension namespace (TS 24.481 7.7.4.2).
	NSGKTP = "urn:3gpp:ns:mcpttGKTP:1.0"
	// NSXCAPDiff is the XCAP diff format namespace (RFC 5874 §5).
	NSXCAPDiff = "urn:ietf:params:xml:ns:xcap-diff"
	// NSResourceLists is the resource-lists namespace (RFC 4826 §3).
	NSResourceLists = "urn:ietf:params:xml:ns:resource-lists"
	// NSMCPTTInfo is the mcptt-info body namespace (TS 24.379 Annex F.1).
	NSMCPTTInfo = "urn:3gpp:ns:mcpttInfo:1.0"

	// AUID is the application unique ID of MCS GKTP documents (TS 24.481 7.7.3).
	AUID = "org.3gpp.MCPTT-GKTP"
	// ByGroupIDDir is the global-tree subdirectory holding documents
	// addressed by a group ID (TS 24.481 7.7.10, Table 7.7.10.2-1).
	ByGroupIDDir = "byGroupID"

	// EventPackage is the SIP event package name (RFC 5875 §4.2).
	EventPackage = "xcap-diff"
	// MIMEXCAPDiff is the NOTIFY body type (RFC 5875 §4.6).
	MIMEXCAPDiff = "application/xcap-diff+xml"
	// MIMEResourceLists is the SUBSCRIBE body type (RFC 5875 §4.4; TS 24.481 6.3.13.2.1 a).
	MIMEResourceLists = "application/resource-lists+xml"
	// MIMEMCPTTInfo is the access-token body of the SUBSCRIBE (TS 24.481 6.3.13.2.1 c).
	MIMEMCPTTInfo = "application/vnd.3gpp.mcptt-info+xml"
	// ICSI of the MCPTT service (TS 24.481 6.3.13.2.1 e/f).
	ICSI = "urn:urn-7:3gpp-service.ims.icsi.mcptt"
)

// GKTP is one <GKTP> element of the <GMK-GKTPs> element (TS 24.481
// 7.7.4.2, 7.7.8): the hexBinary group key transport payload (the
// I_MESSAGE of 7.4.2) encrypted to the accessing user, its unique id
// and the activation time used to pick the most recent GKTP during a
// key change transition.
type GKTP struct {
	ID             string
	ActivationTime time.Time
	Payload        []byte
}

// Document is the MCS GKTP document of one group (TS 24.481 7.7.2):
// <group> holding one <list-service uri=groupID> whose <GKTPs> element
// carries the <GMK-GKTPs>. MKFC payloads are not sent by a GMS of this
// release (7.4.1) and <on-network-regrouped-GKTPs> are not produced.
type Document struct {
	GroupID string
	GMK     []GKTP
}

// ── wire structs ─────────────────────────────────────────────────────

type xmlGroup struct {
	XMLName     xml.Name       `xml:"urn:oma:xml:poc:list-service group"`
	ListService xmlListService `xml:"urn:oma:xml:poc:list-service list-service"`
}

type xmlListService struct {
	URI   string   `xml:"uri,attr"`
	GKTPs xmlGKTPs `xml:"urn:3gpp:ns:mcpttGKTP:1.0 GKTPs"`
}

type xmlGKTPs struct {
	XMLName xml.Name  `xml:"urn:3gpp:ns:mcpttGKTP:1.0 GKTPs"`
	GMK     *xmlGKTPList `xml:"urn:3gpp:ns:mcpttGKTP:1.0 GMK-GKTPs"`
}

type xmlGKTPList struct {
	GKTP []xmlGKTP `xml:"urn:3gpp:ns:mcpttGKTP:1.0 GKTP"`
}

type xmlGKTP struct {
	ID             string `xml:"id,attr"`
	ActivationTime string `xml:"activationtime,attr,omitempty"`
	Value          string `xml:",chardata"`
}

// Marshal renders the whole GKTP document.
func (d *Document) Marshal() ([]byte, error) {
	if d.GroupID == "" {
		return nil, errors.New("mcgms: GKTP document needs the group ID (list-service uri, 7.7.8)")
	}
	g, err := d.gktps()
	if err != nil {
		return nil, err
	}
	doc := xmlGroup{ListService: xmlListService{URI: d.GroupID, GKTPs: *g}}
	out, err := xml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// MarshalGKTPs renders only the <GKTPs> element — the XCAP component
// a GMC subscribes to (6.3.13.2.1 a.2.C) and the content the NOTIFY
// carries inside the xcap-diff <element> (RFC 5874 §4.3).
func (d *Document) MarshalGKTPs() ([]byte, error) {
	g, err := d.gktps()
	if err != nil {
		return nil, err
	}
	return xml.Marshal(g)
}

func (d *Document) gktps() (*xmlGKTPs, error) {
	g := &xmlGKTPs{GMK: &xmlGKTPList{}}
	seen := map[string]bool{}
	for _, k := range d.GMK {
		if k.ID == "" || len(k.Payload) == 0 {
			return nil, errors.New("mcgms: a GKTP needs an id and a payload (7.7.2, 7.7.8)")
		}
		if seen[k.ID] {
			return nil, fmt.Errorf("mcgms: GKTP id %q is not unique within its parent (7.7.8)", k.ID)
		}
		seen[k.ID] = true
		e := xmlGKTP{ID: k.ID, Value: strings.ToUpper(hex.EncodeToString(k.Payload))}
		if !k.ActivationTime.IsZero() {
			e.ActivationTime = k.ActivationTime.UTC().Format(time.RFC3339)
		}
		g.GMK.GKTP = append(g.GMK.GKTP, e)
	}
	return g, nil
}

// ParseGKTPs decodes a <GKTPs> element (as carried in an xcap-diff
// <element>). Elements outside 7.7.2 are ignored unless they carry
// must-understand="true", in which case the document is ignored
// (7.7.8) — reported as an error here.
func ParseGKTPs(b []byte) ([]GKTP, error) {
	if err := rejectMustUnderstand(b); err != nil {
		return nil, err
	}
	var g xmlGKTPs
	if err := xml.Unmarshal(b, &g); err != nil {
		return nil, fmt.Errorf("mcgms: GKTPs: %w", err)
	}
	if g.XMLName.Space != NSGKTP {
		return nil, fmt.Errorf("mcgms: GKTPs element in namespace %q, want %s (7.7.4.2)", g.XMLName.Space, NSGKTP)
	}
	var out []GKTP
	if g.GMK == nil {
		return out, nil
	}
	seen := map[string]bool{}
	for _, e := range g.GMK.GKTP {
		if e.ID == "" || seen[e.ID] {
			return nil, errors.New("mcgms: GKTP without a unique id (7.7.8)")
		}
		seen[e.ID] = true
		raw, err := hex.DecodeString(strings.TrimSpace(e.Value))
		if err != nil || len(raw) == 0 {
			return nil, fmt.Errorf("mcgms: GKTP %s is not hexBinary (7.7.4.2)", e.ID)
		}
		k := GKTP{ID: e.ID, Payload: raw}
		if e.ActivationTime != "" {
			t, err := time.Parse(time.RFC3339, e.ActivationTime)
			if err != nil {
				return nil, fmt.Errorf("mcgms: GKTP %s activationtime %q is not xs:dateTime", e.ID, e.ActivationTime)
			}
			k.ActivationTime = t.UTC()
		}
		out = append(out, k)
	}
	return out, nil
}

// ParseDocument decodes a whole GKTP document.
func ParseDocument(b []byte) (*Document, error) {
	if err := rejectMustUnderstand(b); err != nil {
		return nil, err
	}
	var g xmlGroup
	if err := xml.Unmarshal(b, &g); err != nil {
		return nil, fmt.Errorf("mcgms: GKTP document: %w", err)
	}
	if g.ListService.URI == "" {
		return nil, errors.New("mcgms: GKTP document list-service without uri (7.7.2)")
	}
	inner, err := xml.Marshal(g.ListService.GKTPs)
	if err != nil {
		return nil, err
	}
	keys, err := ParseGKTPs(inner)
	if err != nil {
		return nil, err
	}
	return &Document{GroupID: g.ListService.URI, GMK: keys}, nil
}

// rejectMustUnderstand implements the 7.7.8 rule for unknown elements
// flagged must-understand="true".
func rejectMustUnderstand(b []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(b))
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		for _, a := range se.Attr {
			if a.Name.Local == "must-understand" && a.Value == "true" && !knownElement(se.Name) {
				return fmt.Errorf("mcgms: element %s carries must-understand=\"true\" and is not understood; the document is ignored (7.7.8)", se.Name.Local)
			}
		}
	}
}

func knownElement(n xml.Name) bool {
	switch n.Space + " " + n.Local {
	case NSListService + " group", NSListService + " list-service", NSGKTP + " GKTPs", NSGKTP + " GMK-GKTPs", NSGKTP + " MKFC-GKTPs", NSGKTP + " GKTP", NSGKTP + " on-network-regrouped-GKTPs", NSGKTP + " anyExt":
		return true
	}
	return false
}

// ── XCAP selectors ───────────────────────────────────────────────────

// DocumentSelector is the XCAP document selector of a group's GKTP
// document relative to the XCAP root (TS 24.481 7.7.10): the AUID,
// the global tree, the byGroupID subdirectory and the group ID as
// document name (percent-encoded as a path segment, RFC 4825 §6.1).
func DocumentSelector(groupID string) string {
	return AUID + "/global/" + ByGroupIDDir + "/" + url.PathEscape(groupID)
}

// GKTPsNodeSelector is the node selector of the <GKTPs> element of a
// GKTP document (RFC 4825 §6.3; TS 24.481 6.3.13.2.1 a.2.C). GKTPs is
// outside the AUID's default document namespace (the list-service
// namespace), so it is qualified with a prefix bound in the query
// component (RFC 4825 §6.4; RFC 5875 §4.4).
const GKTPsNodeSelector = "~~/group/list-service/mgktp:GKTPs?xmlns(mgktp=" + NSGKTP + ")"

// GKTPsSelector is the full relative URI a GMC subscribes to for the
// <GKTPs> element of a group's GKTP document.
func GKTPsSelector(groupID string) string {
	return DocumentSelector(groupID) + "/" + GKTPsNodeSelector
}

// GroupOfSelector inverts GKTPsSelector: it returns the group ID a
// subscribed URI addresses, or an error when the URI is not a GKTPs
// element selector of this AUID.
func GroupOfSelector(sel string) (string, error) {
	prefix := AUID + "/global/" + ByGroupIDDir + "/"
	if !strings.HasPrefix(sel, prefix) {
		return "", fmt.Errorf("mcgms: %q is not under %s (7.7.10)", sel, prefix)
	}
	rest := strings.TrimPrefix(sel, prefix)
	i := strings.Index(rest, "/")
	if i < 0 {
		return "", fmt.Errorf("mcgms: %q selects a document, not its GKTPs element (6.3.13.2.1 a.2.C)", sel)
	}
	if rest[i+1:] != GKTPsNodeSelector {
		return "", fmt.Errorf("mcgms: node selector %q is not the GKTPs element (6.3.13.2.1 a.2.C)", rest[i+1:])
	}
	g, err := url.PathUnescape(rest[:i])
	if err != nil || g == "" {
		return "", fmt.Errorf("mcgms: group ID in %q is not a path segment", sel)
	}
	return g, nil
}

// ── resource-lists (RFC 4826) ────────────────────────────────────────

type xmlResourceLists struct {
	XMLName xml.Name  `xml:"urn:ietf:params:xml:ns:resource-lists resource-lists"`
	Lists   []xmlList `xml:"urn:ietf:params:xml:ns:resource-lists list"`
}

type xmlList struct {
	Entries []xmlEntry `xml:"urn:ietf:params:xml:ns:resource-lists entry"`
}

type xmlEntry struct {
	URI string `xml:"uri,attr"`
}

// MarshalResourceList renders the SUBSCRIBE body: one <entry> per
// selector, relative to the XCAP root (6.3.13.2.1 a; RFC 5875 §4.4).
func MarshalResourceList(selectors []string) ([]byte, error) {
	if len(selectors) == 0 {
		return nil, errors.New("mcgms: resource list needs at least one entry")
	}
	rl := xmlResourceLists{Lists: []xmlList{{}}}
	for _, s := range selectors {
		if s == "" {
			return nil, errors.New("mcgms: empty resource list entry")
		}
		rl.Lists[0].Entries = append(rl.Lists[0].Entries, xmlEntry{URI: s})
	}
	out, err := xml.Marshal(rl)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// ParseResourceList returns the entry URIs of a resource-lists body.
func ParseResourceList(b []byte) ([]string, error) {
	var rl xmlResourceLists
	if err := xml.Unmarshal(b, &rl); err != nil {
		return nil, fmt.Errorf("mcgms: resource-lists: %w", err)
	}
	if rl.XMLName.Space != NSResourceLists {
		return nil, fmt.Errorf("mcgms: resource list in namespace %q, want %s (RFC 4826)", rl.XMLName.Space, NSResourceLists)
	}
	var out []string
	for _, l := range rl.Lists {
		for _, e := range l.Entries {
			if e.URI == "" {
				return nil, errors.New("mcgms: resource list entry without uri")
			}
			out = append(out, e.URI)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("mcgms: resource list has no entries")
	}
	return out, nil
}

// ── xcap-diff (RFC 5874) ─────────────────────────────────────────────

// DiffElement is one <element> of an XCAP diff document: the selector
// of the XCAP component and its content (RFC 5874 §4.3), or its
// removal when Exists is false.
type DiffElement struct {
	Sel     string
	Content []byte // the element's XML; nil when Exists is false
	Exists  bool
}

type xmlXCAPDiff struct {
	XMLName  xml.Name         `xml:"urn:ietf:params:xml:ns:xcap-diff xcap-diff"`
	XCAPRoot string           `xml:"xcap-root,attr"`
	Elements []xmlDiffElement `xml:"urn:ietf:params:xml:ns:xcap-diff element"`
}

type xmlDiffElement struct {
	Sel    string `xml:"sel,attr"`
	Exists string `xml:"exists,attr,omitempty"`
	Inner  []byte `xml:",innerxml"`
}

// MarshalXCAPDiff renders the NOTIFY body (RFC 5875 §4.6): the XCAP
// root and one <element> per notified component.
func MarshalXCAPDiff(xcapRoot string, elements []DiffElement) ([]byte, error) {
	if xcapRoot == "" {
		return nil, errors.New("mcgms: xcap-diff needs the xcap-root attribute (RFC 5874 §4.2)")
	}
	d := xmlXCAPDiff{XCAPRoot: xcapRoot}
	for _, e := range elements {
		if e.Sel == "" {
			return nil, errors.New("mcgms: xcap-diff element without sel")
		}
		x := xmlDiffElement{Sel: e.Sel}
		if e.Exists {
			x.Inner = e.Content
		} else {
			x.Exists = "false"
		}
		d.Elements = append(d.Elements, x)
	}
	out, err := xml.Marshal(d)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// ParseXCAPDiff decodes a NOTIFY body.
func ParseXCAPDiff(b []byte) (xcapRoot string, elements []DiffElement, err error) {
	var d xmlXCAPDiff
	if err := xml.Unmarshal(b, &d); err != nil {
		return "", nil, fmt.Errorf("mcgms: xcap-diff: %w", err)
	}
	if d.XMLName.Space != NSXCAPDiff {
		return "", nil, fmt.Errorf("mcgms: body root in namespace %q, want %s (RFC 5874)", d.XMLName.Space, NSXCAPDiff)
	}
	if d.XCAPRoot == "" {
		return "", nil, errors.New("mcgms: xcap-diff without xcap-root (RFC 5874 §4.2)")
	}
	for _, e := range d.Elements {
		if e.Sel == "" {
			return "", nil, errors.New("mcgms: xcap-diff element without sel")
		}
		de := DiffElement{Sel: e.Sel, Exists: e.Exists != "false"}
		if de.Exists {
			de.Content = bytes.TrimSpace(e.Inner)
			if len(de.Content) == 0 {
				return "", nil, fmt.Errorf("mcgms: xcap-diff element %s exists but has no content", e.Sel)
			}
		}
		elements = append(elements, de)
	}
	return d.XCAPRoot, elements, nil
}

// ── mcptt-info (TS 24.379 Annex F.1) ────────────────────────────────

type xmlMCPTTInfo struct {
	XMLName xml.Name       `xml:"urn:3gpp:ns:mcpttInfo:1.0 mcptt-info"`
	Params  xmlMCPTTParams `xml:"urn:3gpp:ns:mcpttInfo:1.0 mcptt-Params"`
}

type xmlMCPTTParams struct {
	AccessToken   string `xml:"urn:3gpp:ns:mcpttInfo:1.0 mcptt-access-token,omitempty"`
	CallingUserID string `xml:"urn:3gpp:ns:mcpttInfo:1.0 mcptt-calling-user-id,omitempty"`
}

// MarshalMCPTTInfo renders the SUBSCRIBE's mcptt-info body with the
// <mcptt-access-token> element (6.3.13.2.1 c). An empty token renders
// the body without the element — only acceptable to a GMS configured
// with the access-token policy "not-deployed".
func MarshalMCPTTInfo(accessToken, callingUserID string) ([]byte, error) {
	out, err := xml.Marshal(xmlMCPTTInfo{Params: xmlMCPTTParams{AccessToken: accessToken, CallingUserID: callingUserID}})
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// ParseMCPTTInfo returns the access token and calling user ID of an
// mcptt-info body.
func ParseMCPTTInfo(b []byte) (accessToken, callingUserID string, err error) {
	var m xmlMCPTTInfo
	if err := xml.Unmarshal(b, &m); err != nil {
		return "", "", fmt.Errorf("mcgms: mcptt-info: %w", err)
	}
	if m.XMLName.Space != NSMCPTTInfo {
		return "", "", fmt.Errorf("mcgms: mcptt-info in namespace %q, want %s (TS 24.379 F.1)", m.XMLName.Space, NSMCPTTInfo)
	}
	return m.Params.AccessToken, m.Params.CallingUserID, nil
}
