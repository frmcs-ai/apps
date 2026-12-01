// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcptt holds the MCPTT call-control building blocks of 3GPP
// TS 24.379 that both the MCPTT clients and the participating /
// controlling MCPTT functions of every product plane share: the
// application/vnd.3gpp.mcptt-info+xml body (Annex F.1), the
// application/resource-lists+xml body naming the invited users
// (IETF RFC 4826 as used by clause 11), the SIP header values a
// call request must carry (clause 11.1.1.2.1.1 items 5–8: feature
// tags, Accept-Contact, ICSI; Answer-Mode / Priv-Answer-Mode of
// IETF RFC 5373), the multipart body split and the clause 4.4
// warning texts the procedures answer with.
package mcptt

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
)

// Media types and identifiers.
const (
	MIMEInfo          = "application/vnd.3gpp.mcptt-info+xml"
	MIMEResourceLists = "application/resource-lists+xml"
	MIMESDP           = "application/sdp"
	NSInfo            = "urn:3gpp:ns:mcpttInfo:1.0"
	NSResourceLists   = "urn:ietf:params:xml:ns:resource-lists"
	// ICSI is the MCPTT IMS communication service identifier
	// (clause 11.1.1.2.1.1 item 7).
	ICSI = "urn:urn-7:3gpp-service.ims.icsi.mcptt"
	// FeatureTagMCPTT and FeatureTagICSIRef are the media feature tags
	// of the Contact header (item 5; RFC 3840).
	FeatureTagMCPTT   = "+g.3gpp.mcptt"
	FeatureTagICSIRef = "+g.3gpp.icsi-ref=\"" + ICSI + "\""
	// ContactFeatureParams is what a client appends to its Contact URI.
	ContactFeatureParams = ";" + FeatureTagMCPTT + ";" + FeatureTagICSIRef
	// AcceptContactMCPTT and AcceptContactICSI are the Accept-Contact
	// header values of items 6 and 8 (RFC 3841 require + explicit).
	AcceptContactMCPTT = "*;" + FeatureTagMCPTT + ";require;explicit"
	AcceptContactICSI  = "*;" + FeatureTagICSIRef + ";require;explicit"
	// FeatureCapAmbientRelease is the feature-capability indicator of
	// Annex D.3, carried in Feature-Caps (RFC 6809) by a server able to
	// receive a SIP BYE releasing an ambient listening call.
	FeatureCapAmbientRelease = "*;+g.3gpp.mcptt.ambient-listening-call-release"
)

// Session types of the <session-type> element (Annex F.1 item 2).
const (
	SessionChat            = "chat"
	SessionPrearranged     = "prearranged"
	SessionPrivate         = "private"
	SessionFirstToAnswer   = "first-to-answer"
	SessionAmbientListening = "ambient-listening"
	SessionAdhoc           = "adhoc"
)

// Ambient listening types of the <ambient-listening-type> element
// (clause 11.1.6.2.1.1 item 8).
const (
	AmbientLocalInit  = "local-init"  // the originator is listened to
	AmbientRemoteInit = "remote-init" // the originator listens
)

// Answer modes (IETF RFC 5373; clause 11.1.1.2.1.1 item 14).
const (
	AnswerModeAuto   = "Auto"
	AnswerModeManual = "Manual"
)

// Info is the <mcpttinfo><mcptt-Params> content the call procedures
// read and write. Unknown elements are preserved on parse only as far
// as AnyExt raw XML.
type Info struct {
	SessionType          string
	AmbientListeningType string
	BroadcastInd         *bool  // <broadcast-ind> (Annex F.1 item 11): nil = absent = non-broadcast
	RequestURI           string // <mcptt-request-uri>
	CallingUserID        string // <mcptt-calling-user-id>
	CalledPartyID        string // <mcptt-called-party-id>
	ClientID             string // <mcptt-client-id>
	EmergencyInd         *bool  // <emergency-ind>
	AlertInd             *bool  // <alert-ind>
	ReleaseReason        string // <release-reason>
	AnyExt               string // raw inner XML of <anyExt>, verbatim
}

type xmlInfo struct {
	XMLName xml.Name  `xml:"urn:3gpp:ns:mcpttInfo:1.0 mcpttinfo"`
	Params  xmlParams `xml:"mcptt-Params"`
}

type xmlParams struct {
	SessionType   string  `xml:"session-type,omitempty"`
	RequestURI    string  `xml:"mcptt-request-uri,omitempty"`
	CallingUserID string  `xml:"mcptt-calling-user-id,omitempty"`
	CalledPartyID string  `xml:"mcptt-called-party-id,omitempty"`
	ClientID      string  `xml:"mcptt-client-id,omitempty"`
	EmergencyInd  *string `xml:"emergency-ind,omitempty"`
	AlertInd      *string `xml:"alert-ind,omitempty"`
	BroadcastInd  *string `xml:"broadcast-ind,omitempty"`
	AmbientType   string  `xml:"ambient-listening-type,omitempty"`
	ReleaseReason string  `xml:"release-reason,omitempty"`
	AnyExt        *xmlAny `xml:"anyExt,omitempty"`
}

type xmlAny struct {
	Inner []byte `xml:",innerxml"`
}

func boolStr(b *bool) *string {
	if b == nil {
		return nil
	}
	s := "false"
	if *b {
		s = "true"
	}
	return &s
}

func strBool(s *string) (*bool, error) {
	if s == nil {
		return nil, nil
	}
	switch strings.TrimSpace(*s) {
	case "true":
		v := true
		return &v, nil
	case "false":
		v := false
		return &v, nil
	}
	return nil, fmt.Errorf("mcptt: boolean element value %q is not true/false", *s)
}

// Marshal renders the mcptt-info body.
func (i *Info) Marshal() ([]byte, error) {
	if i == nil {
		return nil, errors.New("mcptt: nil info")
	}
	if i.SessionType != "" && !ValidSessionType(i.SessionType) {
		return nil, fmt.Errorf("mcptt: session-type %q is not one of Annex F.1 item 2", i.SessionType)
	}
	if i.AmbientListeningType != "" && i.AmbientListeningType != AmbientLocalInit && i.AmbientListeningType != AmbientRemoteInit {
		return nil, fmt.Errorf("mcptt: ambient-listening-type %q is not local-init / remote-init", i.AmbientListeningType)
	}
	p := xmlParams{SessionType: i.SessionType, RequestURI: i.RequestURI, CallingUserID: i.CallingUserID, CalledPartyID: i.CalledPartyID, ClientID: i.ClientID,
		EmergencyInd: boolStr(i.EmergencyInd), AlertInd: boolStr(i.AlertInd), BroadcastInd: boolStr(i.BroadcastInd), AmbientType: i.AmbientListeningType, ReleaseReason: i.ReleaseReason}
	if i.AnyExt != "" {
		p.AnyExt = &xmlAny{Inner: []byte(i.AnyExt)}
	}
	out, err := xml.Marshal(xmlInfo{Params: p})
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// Parse decodes an mcptt-info body. The namespace must be Annex F.1's.
func Parse(b []byte) (*Info, error) {
	var x xmlInfo
	if err := xml.Unmarshal(b, &x); err != nil {
		return nil, fmt.Errorf("mcptt: mcptt-info: %w", err)
	}
	if x.XMLName.Space != NSInfo {
		return nil, fmt.Errorf("mcptt: mcptt-info root in namespace %q, want %s (Annex F.1)", x.XMLName.Space, NSInfo)
	}
	p := x.Params
	info := &Info{SessionType: strings.TrimSpace(p.SessionType), AmbientListeningType: strings.TrimSpace(p.AmbientType), RequestURI: strings.TrimSpace(p.RequestURI),
		CallingUserID: strings.TrimSpace(p.CallingUserID), CalledPartyID: strings.TrimSpace(p.CalledPartyID), ClientID: strings.TrimSpace(p.ClientID), ReleaseReason: strings.TrimSpace(p.ReleaseReason)}
	if info.SessionType != "" && !ValidSessionType(info.SessionType) {
		return nil, fmt.Errorf("mcptt: session-type %q is not one of Annex F.1 item 2", info.SessionType)
	}
	var err error
	if info.EmergencyInd, err = strBool(p.EmergencyInd); err != nil {
		return nil, err
	}
	if info.AlertInd, err = strBool(p.AlertInd); err != nil {
		return nil, err
	}
	if info.BroadcastInd, err = strBool(p.BroadcastInd); err != nil {
		return nil, err
	}
	if p.AnyExt != nil {
		info.AnyExt = string(bytes.TrimSpace(p.AnyExt.Inner))
	}
	return info, nil
}

// ValidSessionType reports whether s is an Annex F.1 item 2 value.
func ValidSessionType(s string) bool {
	switch s {
	case SessionChat, SessionPrearranged, SessionPrivate, SessionFirstToAnswer, SessionAmbientListening, SessionAdhoc:
		return true
	}
	return false
}

// Broadcast reports whether the info marks a broadcast group call
// (Annex F.1 item 11: absent = non-broadcast).
func (i *Info) Broadcast() bool { return i != nil && i.BroadcastInd != nil && *i.BroadcastInd }

// ── resource-lists (RFC 4826) ────────────────────────────────────────

type xmlResourceLists struct {
	XMLName xml.Name  `xml:"urn:ietf:params:xml:ns:resource-lists resource-lists"`
	Lists   []xmlList `xml:"list"`
}

type xmlList struct {
	Entries []xmlEntry `xml:"entry"`
}

type xmlEntry struct {
	URI string `xml:"uri,attr"`
}

// MarshalResourceList renders the invited users (clause 11.1.1.2.1.1
// item 9: one MCPTT ID for a private call).
func MarshalResourceList(uris []string) ([]byte, error) {
	if len(uris) == 0 {
		return nil, errors.New("mcptt: resource list needs at least one entry")
	}
	rl := xmlResourceLists{Lists: []xmlList{{}}}
	for _, u := range uris {
		if u == "" {
			return nil, errors.New("mcptt: empty resource list entry")
		}
		rl.Lists[0].Entries = append(rl.Lists[0].Entries, xmlEntry{URI: u})
	}
	out, err := xml.Marshal(rl)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// ParseResourceList returns every <entry> uri of every <list>.
func ParseResourceList(b []byte) ([]string, error) {
	var rl xmlResourceLists
	if err := xml.Unmarshal(b, &rl); err != nil {
		return nil, fmt.Errorf("mcptt: resource-lists: %w", err)
	}
	if rl.XMLName.Space != NSResourceLists {
		return nil, fmt.Errorf("mcptt: resource list in namespace %q, want %s (RFC 4826)", rl.XMLName.Space, NSResourceLists)
	}
	var out []string
	for _, l := range rl.Lists {
		for _, e := range l.Entries {
			if strings.TrimSpace(e.URI) == "" {
				return nil, errors.New("mcptt: resource list entry without uri")
			}
			out = append(out, strings.TrimSpace(e.URI))
		}
	}
	return out, nil
}

// ── bodies ───────────────────────────────────────────────────────────

// Part is one MIME body part of a SIP request.
type Part struct {
	ContentType string
	Data        []byte
}

// SplitBodies returns the parts of a request body: the single part
// itself, or the parts of a multipart/mixed body (RFC 2046 §5.1.3).
func SplitBodies(contentType string, body []byte) ([]Part, error) {
	if strings.TrimSpace(contentType) == "" {
		if len(body) == 0 {
			return nil, nil
		}
		return nil, errors.New("mcptt: body without Content-Type")
	}
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, fmt.Errorf("mcptt: Content-Type %q: %w", contentType, err)
	}
	if !strings.HasPrefix(mt, "multipart/") {
		return []Part{{ContentType: mt, Data: body}}, nil
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, errors.New("mcptt: multipart body without boundary")
	}
	r := multipart.NewReader(bytes.NewReader(body), boundary)
	var parts []Part
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("mcptt: multipart: %w", err)
		}
		data, err := io.ReadAll(p)
		if err != nil {
			return nil, err
		}
		pmt, _, err := mime.ParseMediaType(p.Header.Get("Content-Type"))
		if err != nil {
			return nil, fmt.Errorf("mcptt: multipart part Content-Type: %w", err)
		}
		parts = append(parts, Part{ContentType: pmt, Data: data})
	}
	return parts, nil
}

// JoinBodies renders parts as one body: a single part as itself,
// several as multipart/mixed with the given boundary.
func JoinBodies(parts []Part, boundary string) (contentType string, body []byte, err error) {
	switch len(parts) {
	case 0:
		return "", nil, errors.New("mcptt: no bodies to join")
	case 1:
		return parts[0].ContentType, parts[0].Data, nil
	}
	if boundary == "" {
		return "", nil, errors.New("mcptt: multipart boundary is empty")
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.SetBoundary(boundary); err != nil {
		return "", nil, err
	}
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", p.ContentType)
		pw, err := w.CreatePart(h)
		if err != nil {
			return "", nil, err
		}
		if _, err := pw.Write(p.Data); err != nil {
			return "", nil, err
		}
	}
	if err := w.Close(); err != nil {
		return "", nil, err
	}
	return "multipart/mixed; boundary=" + boundary, buf.Bytes(), nil
}

// FindPart returns the first part of the media type.
func FindPart(parts []Part, mediaType string) ([]byte, bool) {
	for _, p := range parts {
		if strings.EqualFold(p.ContentType, mediaType) {
			return p.Data, true
		}
	}
	return nil, false
}

// ── warning texts (clause 4.4, Table 4.4.2-1) ────────────────────────

// Warning codes the call procedures use, with the texts of Table
// 4.4.2-1 of TS 24.379 (mcptt-warn-code followed by mcptt-warn-text).
const (
	Warn100FunctionNotAllowed          = 100 // function not allowed due to <detailed reason>
	Warn110NotAuthorisedPrivateCalls   = 110 // user not authorised to make private calls
	Warn110UserDeclined                = 110 // user declined the call invitation (6.2.3.2.1; same code in the held text)
	Warn125NoAutomaticCommencement     = 125 // user not authorised to make private call with automatic commencement
	Warn126NoManualCommencement        = 126 // user not authorised to make private call with manual commencement
	Warn127NotAuthorisedToBeCalled     = 127 // user not authorised to be called in private call
	Warn136IMessageAuthFailed          = 136 // authentication of the MIKEY-SAKKE I_MESSAGE failed
	Warn141UserUnknown                 = 141 // user unknown to the participating function
	Warn142NoControllingFunction       = 142 // unable to determine the controlling function
	Warn144NotAuthorisedThisUser       = 144 // user not authorised to call this particular user
	Warn145CalledPartyUndetermined     = 145 // unable to determine called party
	Warn159NotAuthorisedByOriginator   = 159 // user not authorised to be called by this originating user
)

var warnTexts = map[int]string{
	Warn100FunctionNotAllowed:        "function not allowed due to %s",
	Warn110NotAuthorisedPrivateCalls: "user not authorised to make private calls",
	Warn125NoAutomaticCommencement:   "user not authorised to make private call with automatic commencement",
	Warn126NoManualCommencement:      "user not authorised to make private call with manual commencement",
	Warn127NotAuthorisedToBeCalled:   "user not authorised to be called in private call",
	Warn136IMessageAuthFailed:        "authentication of the MIKEY-SAKKE I_MESSAGE failed",
	Warn141UserUnknown:               "user unknown to the participating function",
	Warn142NoControllingFunction:     "unable to determine the controlling function",
	Warn144NotAuthorisedThisUser:     "user not authorised to call this particular user",
	Warn145CalledPartyUndetermined:   "unable to determine called party",
	Warn159NotAuthorisedByOriginator: "user not authorised to be called by this originating user",
}

// WarningText renders "<code> <text>" of Table 4.4.2-1; the 100 text
// takes the detailed reason as its argument.
func WarningText(code int, detail string) string {
	t, ok := warnTexts[code]
	if !ok {
		return fmt.Sprintf("%d %s", code, detail)
	}
	if code == Warn100FunctionNotAllowed {
		return fmt.Sprintf("%d %s", code, fmt.Sprintf(t, detail))
	}
	return fmt.Sprintf("%d %s", code, t)
}

// WarnDeclined is the 6.2.3.2.1 decline text ("110 user declined the
// call invitation" in the procedure text of the held TS 24.379 V19.6.0).
const WarnDeclined = "110 user declined the call invitation"

// WarnAmbientNotAuthorised is the 11.1.6.3.1.1 step 4 text (no code
// assigned in the held text).
const WarnAmbientNotAuthorised = "user not authorised to make an ambient listening call"
