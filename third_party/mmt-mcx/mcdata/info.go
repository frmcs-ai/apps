// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcdata

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
)

// NSInfo is the mcdata-info namespace (TS 24.282 Annex D.1.2).
const NSInfo = "urn:3gpp:ns:mcdataInfo:1.0"

// NSResourceLists is the resource-lists namespace (IETF RFC 4826 §3).
const NSResourceLists = "urn:ietf:params:xml:ns:resource-lists"

// Request types of <request-type> (TS 24.282 §9.2.2.2.1).
const (
	RequestOneToOneSDS = "one-to-one-sds"
	RequestGroupSDS    = "group-sds"
	RequestAdHocGroup  = "ad-hoc-group-sds"
)

// Content is the mcdatainfo:contentType choice (Annex D.1.2): exactly
// one of a URI, a string or a boolean.
type Content struct {
	URI     string `xml:"mcdataURI,omitempty"`
	String  string `xml:"mcdataString,omitempty"`
	Boolean *bool  `xml:"mcdataBoolean,omitempty"`
}

// URIContent builds a URI-valued content element.
func URIContent(u string) *Content { return &Content{URI: u} }

// AnyExt carries the <anyExt> elements of mcdata-Params used by SDS
// (Annex D.1.2, §9.2.2.2.1, §9.2.2.4.1.1).
type AnyExt struct {
	CallToFunctionalAliasInd *bool    `xml:"call-to-functional-alias-ind,omitempty"`
	FunctionalAliasURI       *Content `xml:"functional-alias-URI,omitempty"`
	CalledFunctionalAliasURI *Content `xml:"called-functional-alias-URI,omitempty"`
	UserRequestedPriority    *uint    `xml:"user-requested-priority,omitempty"`
	UsedPriority             *uint    `xml:"used-priority,omitempty"`
	AssociatedGroupID        string   `xml:"associated-group-id,omitempty"`
	EndToEndSecurity         *bool    `xml:"end-to-end-security,omitempty"`
}

// Params is <mcdata-Params> (Annex D.1.2 mcdata-ParamsType).
type Params struct {
	RequestType    string   `xml:"request-type,omitempty"`
	RequestURI     *Content `xml:"mcdata-request-uri,omitempty"`
	CallingUserID  *Content `xml:"mcdata-calling-user-id,omitempty"`
	CalledPartyID  *Content `xml:"mcdata-called-party-id,omitempty"`
	CallingGroupID *Content `xml:"mcdata-calling-group-id,omitempty"`
	ClientID       *Content `xml:"mcdata-client-id,omitempty"`
	AnyExt         *AnyExt  `xml:"anyExt,omitempty"`
}

// Info is the <mcdatainfo> root element of an
// application/vnd.3gpp.mcdata-info+xml body.
type Info struct {
	XMLName xml.Name `xml:"urn:3gpp:ns:mcdataInfo:1.0 mcdatainfo"`
	Params  *Params  `xml:"mcdata-Params,omitempty"`
}

// Marshal renders the XML document.
func (i *Info) Marshal() ([]byte, error) {
	if i.Params == nil {
		return nil, errors.New("mcdata: mcdata-info needs an mcdata-Params element (TS 24.282 Annex D.1.2)")
	}
	b, err := xml.Marshal(i)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}

// ParseInfo decodes an mcdata-info body and checks its namespace.
func ParseInfo(b []byte) (*Info, error) {
	var i Info
	if err := xml.Unmarshal(b, &i); err != nil {
		return nil, fmt.Errorf("mcdata: mcdata-info: %w", err)
	}
	if i.XMLName.Space != NSInfo || i.XMLName.Local != "mcdatainfo" {
		return nil, fmt.Errorf("mcdata: root element is {%s}%s, want {%s}mcdatainfo (TS 24.282 Annex D.1)", i.XMLName.Space, i.XMLName.Local, NSInfo)
	}
	if i.Params == nil {
		return nil, errors.New("mcdata: mcdata-info carries no mcdata-Params element (TS 24.282 Annex D.1.2)")
	}
	return &i, nil
}

// ResourceLists is the application/resource-lists+xml body naming the
// target of a one-to-one SDS (IETF RFC 4826; TS 24.282 §9.2.2.2.1
// item 2a). Exactly one entry is allowed for one-to-one SDS
// (§9.2.2.4.2 item 5b i).
type ResourceLists struct {
	XMLName xml.Name `xml:"urn:ietf:params:xml:ns:resource-lists resource-lists"`
	Lists   []struct {
		Entries []struct {
			URI string `xml:"uri,attr"`
		} `xml:"entry"`
	} `xml:"list"`
}

// MarshalResourceList renders a single-entry resource list.
func MarshalResourceList(uri string) ([]byte, error) {
	if uri == "" {
		return nil, errors.New("mcdata: resource list target URI is empty")
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	buf.WriteString(`<resource-lists xmlns="` + NSResourceLists + `"><list><entry uri="`)
	xml.EscapeText(&buf, []byte(uri))
	buf.WriteString(`"/></list></resource-lists>`)
	return buf.Bytes(), nil
}

// ParseResourceList decodes a resource list and returns its entries.
func ParseResourceList(b []byte) ([]string, error) {
	var rl ResourceLists
	if err := xml.Unmarshal(b, &rl); err != nil {
		return nil, fmt.Errorf("mcdata: resource-lists: %w", err)
	}
	if rl.XMLName.Space != NSResourceLists {
		return nil, fmt.Errorf("mcdata: resource-lists namespace %q, want %q (RFC 4826)", rl.XMLName.Space, NSResourceLists)
	}
	var out []string
	for _, l := range rl.Lists {
		for _, e := range l.Entries {
			if e.URI == "" {
				return nil, errors.New("mcdata: resource-lists entry without uri")
			}
			out = append(out, e.URI)
		}
	}
	return out, nil
}
