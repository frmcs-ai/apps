// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcvideo

import (
	"encoding/xml"
	"errors"
	"fmt"
)

// NSInfo is the mcvideo-info namespace (TS 24.281 Annex F.1.2).
const NSInfo = "urn:3gpp:ns:mcvideoInfo:1.0"

// MIME types and SIP identifiers (TS 24.281 §10.2.2.2.1, Annex D.2, F.1.4).
const (
	MIMEInfo      = "application/vnd.3gpp.mcvideo-info+xml"
	MIMEResourceL = "application/resource-lists+xml"
	FeatureTag    = "g.3gpp.mcvideo"
	ICSI          = "urn:urn-7:3gpp-service.ims.icsi.mcvideo"
)

// Session types of <session-type> (TS 24.281 Annex F.1.3 item 2).
const (
	SessionChat            = "chat"
	SessionPrearranged     = "prearranged"
	SessionPrivate         = "private"
	SessionAmbientViewing  = "ambient-viewing"
	SessionPullFromServer  = "pull-from-server"
	SessionPullFromUser    = "pull-from-user"
	SessionPushToServer    = "push-to-server"
	SessionOneToOnePush    = "one-to-one video push"
	SessionOneToServerPush = "one-to-server video push"
	SessionAdhoc           = "adhoc"
)

// Content is the mcvideoinfo:contentType choice (Annex F.1.3 item 2):
// a URI, a string or a boolean, with type="Normal" when clear.
type Content struct {
	Type    string `xml:"type,attr,omitempty"`
	URI     string `xml:"mcvideoURI,omitempty"`
	String  string `xml:"mcvideoString,omitempty"`
	Boolean *bool  `xml:"mcvideoBoolean,omitempty"`
}

// URIContent builds a clear URI-valued element.
func URIContent(u string) *Content { return &Content{Type: "Normal", URI: u} }

// StringContent builds a clear string-valued element.
func StringContent(s string) *Content { return &Content{Type: "Normal", String: s} }

// BoolContent builds a clear boolean-valued element.
func BoolContent(b bool) *Content { return &Content{Type: "Normal", Boolean: &b} }

// AnyExt carries the <anyExt> elements of mcvideo-Params used by
// private calls (§10.2.2.2.1 item 11c).
type AnyExt struct {
	CallToFunctionalAliasInd *bool    `xml:"call-to-functional-alias-ind,omitempty"`
	FunctionalAliasURI       *Content `xml:"functional-alias-URI,omitempty"`
	CalledFunctionalAliasURI *Content `xml:"called-functional-alias-URI,omitempty"`
	UserRequestedPriority    *uint    `xml:"user-requested-priority,omitempty"`
	UsedPriority             *uint    `xml:"used-priority,omitempty"`
}

// Params is <mcvideo-Params> (Annex F.1.2 mcvideo-ParamsType, the
// subset used by private / pull / push sessions).
type Params struct {
	SessionType    string   `xml:"session-type,omitempty"`
	RequestURI     *Content `xml:"mcvideo-request-uri,omitempty"`
	CallingUserID  *Content `xml:"mcvideo-calling-user-id,omitempty"`
	CalledPartyID  *Content `xml:"mcvideo-called-party-id,omitempty"`
	CallingGroupID *Content `xml:"mcvideo-calling-group-id,omitempty"`
	EmergencyInd   *Content `xml:"emergency-ind,omitempty"`
	ClientID       *Content `xml:"mcvideo-client-id,omitempty"`
	VideoPullURL   *Content `xml:"video-pull-url,omitempty"`
	AnyExt         *AnyExt  `xml:"anyExt,omitempty"`
}

// Info is the <mcvideoinfo> root of an application/vnd.3gpp.mcvideo-info+xml body.
type Info struct {
	XMLName xml.Name `xml:"urn:3gpp:ns:mcvideoInfo:1.0 mcvideoinfo"`
	Params  *Params  `xml:"mcvideo-Params"`
}

// Marshal renders the document; mcvideo-Params is mandatory in the
// schema (minOccurs default 1).
func (i *Info) Marshal() ([]byte, error) {
	if i.Params == nil {
		return nil, errors.New("mcvideo: mcvideo-info needs an mcvideo-Params element (TS 24.281 Annex F.1.2)")
	}
	b, err := xml.Marshal(i)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}

// ParseInfo decodes an mcvideo-info body and checks its namespace.
func ParseInfo(b []byte) (*Info, error) {
	var i Info
	if err := xml.Unmarshal(b, &i); err != nil {
		return nil, fmt.Errorf("mcvideo: mcvideo-info: %w", err)
	}
	if i.XMLName.Space != NSInfo || i.XMLName.Local != "mcvideoinfo" {
		return nil, fmt.Errorf("mcvideo: root element is {%s}%s, want {%s}mcvideoinfo (TS 24.281 Annex F.1)", i.XMLName.Space, i.XMLName.Local, NSInfo)
	}
	if i.Params == nil {
		return nil, errors.New("mcvideo: mcvideo-info carries no mcvideo-Params element")
	}
	for _, c := range []*Content{i.Params.RequestURI, i.Params.CallingUserID, i.Params.CalledPartyID, i.Params.CallingGroupID, i.Params.ClientID, i.Params.VideoPullURL} {
		if c != nil && c.Type == "Encrypted" {
			return nil, errors.New("mcvideo: encrypted mcvideo-info content is not supported by this receiver (TS 24.281 Annex F.1.3 item 3)")
		}
	}
	return &i, nil
}

// ClientInviteHeaders are the header values of the originating
// INVITE (TS 24.281 §10.2.2.2.1 items 3–6): Contact feature tags,
// Accept-Contact pair with require/explicit (RFC 3841),
// P-Preferred-Service ICSI (RFC 6050).
func ClientInviteHeaders() map[string][]string {
	return map[string][]string{
		"Accept-Contact": {
			"*;+" + FeatureTag + ";require;explicit",
			`*;+g.3gpp.icsi-ref="` + ICSI + `";require;explicit`,
		},
		"P-Preferred-Service": {ICSI},
	}
}

// ContactFeatureParams are the feature parameters carried on the
// Contact header of the INVITE (item 3) and of the 200 OK
// (§6.2.3.1.1 items 3–4).
func ContactFeatureParams() string {
	return ";+" + FeatureTag + `;+g.3gpp.icsi-ref="` + ICSI + `"`
}

// Answer modes of RFC 5373 used by §10.2.2.2.1 item 11 and §6.2.3.
const (
	AnswerModeAuto   = "Auto"
	AnswerModeManual = "Manual"
)
