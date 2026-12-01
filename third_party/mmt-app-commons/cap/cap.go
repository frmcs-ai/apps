// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package cap implements the OASIS Common Alerting Protocol Version 1.2
// (CAP-v1.2-os, 1 July 2010): the alert message data dictionary of
// clause 3.2 — <alert> (3.2.1), <info> (3.2.2), <resource> (3.2.3) and
// <area> (3.2.4) — the value sets the schema (3.4, CAP-v1.2.xsd) fixes,
// the WGS 84 polygon and circle forms of 3.3.1, the dateTime form of
// 3.3.2, and the producer / consumer conformance rules of clause 4.
//
// The package is a codec and a validator only. What a plane does with
// an alert (map its areas to corridor sections and advise drivers; emit
// it toward cell-broadcast, siren or signage contracts) is the
// consuming product's adapter. Nothing here substitutes a value the
// message does not carry: a message that violates clause 4.2 is
// refused with the violation named.
package cap

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Namespace is the CAP 1.2 XML namespace (3.2.1 "alert": the alert
// element "MUST include the xmlns attribute referencing the CAP URN as
// the namespace").
const Namespace = "urn:oasis:names:tc:emergency:cap:1.2"

// MIME is the media type registered for CAP 1.2 documents.
const MIME = "application/common-alerting-protocol+xml"

// Value sets fixed by the schema (3.4) and the data dictionary (3.2).
// A value outside a set is a clause 4.2 violation, never coerced.
var (
	Statuses      = []string{"Actual", "Exercise", "System", "Test", "Draft"}                                                               // 3.2.1 <status>
	MsgTypes      = []string{"Alert", "Update", "Cancel", "Ack", "Error"}                                                                   // 3.2.1 <msgType>
	Scopes        = []string{"Public", "Restricted", "Private"}                                                                             // 3.2.1 <scope>
	Categories    = []string{"Geo", "Met", "Safety", "Security", "Rescue", "Fire", "Health", "Env", "Transport", "Infra", "CBRNE", "Other"} // 3.2.2 <category>
	ResponseTypes = []string{"Shelter", "Evacuate", "Prepare", "Execute", "Avoid", "Monitor", "Assess", "AllClear", "None"}                 // 3.2.2 <responseType>
	Urgencies     = []string{"Immediate", "Expected", "Future", "Past", "Unknown"}                                                          // 3.2.2 <urgency>
	Severities    = []string{"Extreme", "Severe", "Moderate", "Minor", "Unknown"}                                                           // 3.2.2 <severity>
	Certainties   = []string{"Observed", "Likely", "Possible", "Unlikely", "Unknown"}                                                       // 3.2.2 <certainty>
)

// Alert is the <alert> element (3.2.1). Element order follows the
// schema sequence, which encoding/xml preserves on output.
type Alert struct {
	XMLName     xml.Name `xml:"urn:oasis:names:tc:emergency:cap:1.2 alert"`
	Identifier  string   `xml:"identifier"`            // (1) required, unique with sender + sent
	Sender      string   `xml:"sender"`                // (1) required, globally unique originator id
	Sent        string   `xml:"sent"`                  // (1) required, dateTime of 3.3.2
	Status      string   `xml:"status"`                // (1) required, Statuses
	MsgType     string   `xml:"msgType"`               // (1) required, MsgTypes
	Source      string   `xml:"source,omitempty"`      // (0..1)
	Scope       string   `xml:"scope"`                 // (1) required, Scopes
	Restriction string   `xml:"restriction,omitempty"` // (0..1) required when scope Restricted
	Addresses   string   `xml:"addresses,omitempty"`   // (0..1) required when scope Private; space-delimited, quoted when containing spaces
	Code        []string `xml:"code,omitempty"`        // (0..n)
	Note        string   `xml:"note,omitempty"`        // (0..1) required for Exercise / Error
	References  string   `xml:"references,omitempty"`  // (0..1) required for Update / Cancel: sender,identifier,sent triples, space-delimited
	Incidents   string   `xml:"incidents,omitempty"`   // (0..1)
	Info        []Info   `xml:"info,omitempty"`        // (0..n)
}

// Info is the <info> element (3.2.2).
type Info struct {
	Language     string      `xml:"language,omitempty"`     // (0..1) RFC 3066; absent = en-US
	Category     []string    `xml:"category"`               // (1..n) Categories
	Event        string      `xml:"event"`                  // (1)
	ResponseType []string    `xml:"responseType,omitempty"` // (0..n) ResponseTypes
	Urgency      string      `xml:"urgency"`                // (1) Urgencies
	Severity     string      `xml:"severity"`               // (1) Severities
	Certainty    string      `xml:"certainty"`              // (1) Certainties
	Audience     string      `xml:"audience,omitempty"`     // (0..1)
	EventCode    []NameValue `xml:"eventCode,omitempty"`    // (0..n)
	Effective    string      `xml:"effective,omitempty"`    // (0..1) dateTime; absent = <sent>
	Onset        string      `xml:"onset,omitempty"`        // (0..1) dateTime
	Expires      string      `xml:"expires,omitempty"`      // (0..1) dateTime; absent = recipient's discretion
	SenderName   string      `xml:"senderName,omitempty"`   // (0..1)
	Headline     string      `xml:"headline,omitempty"`     // (0..1) "Headlines SHOULD be less than 160 characters"
	Description  string      `xml:"description,omitempty"`  // (0..1)
	Instruction  string      `xml:"instruction,omitempty"`  // (0..1)
	Web          string      `xml:"web,omitempty"`          // (0..1) anyURI
	Contact      string      `xml:"contact,omitempty"`      // (0..1)
	Parameter    []NameValue `xml:"parameter,omitempty"`    // (0..n)
	Resource     []Resource  `xml:"resource,omitempty"`     // (0..n)
	Area         []Area      `xml:"area,omitempty"`         // (0..n)
}

// NameValue is the <eventCode>, <parameter> and <geocode> form:
// valueName + value (3.2.2, 3.2.4).
type NameValue struct {
	ValueName string `xml:"valueName"`
	Value     string `xml:"value"`
}

// Resource is the <resource> element (3.2.3).
type Resource struct {
	ResourceDesc string `xml:"resourceDesc"`       // (1)
	MimeType     string `xml:"mimeType"`           // (1) RFC 2046
	Size         int64  `xml:"size,omitempty"`     // (0..1) bytes
	URI          string `xml:"uri,omitempty"`      // (0..1)
	DerefURI     string `xml:"derefUri,omitempty"` // (0..1) base64 content
	Digest       string `xml:"digest,omitempty"`   // (0..1) SHA-1 hex
}

// Area is the <area> element (3.2.4).
type Area struct {
	AreaDesc string      `xml:"areaDesc"`           // (1)
	Polygon  []string    `xml:"polygon,omitempty"`  // (0..n) "lat,lon lat,lon ..." ≥ 4 pairs, first == last (3.3.1)
	Circle   []string    `xml:"circle,omitempty"`   // (0..n) "lat,lon radius_km"
	Geocode  []NameValue `xml:"geocode,omitempty"`  // (0..n)
	Altitude *float64    `xml:"altitude,omitempty"` // (0..1) feet above mean sea level (WGS 84 datum)
	Ceiling  *float64    `xml:"ceiling,omitempty"`  // (0..1) feet; "MUST NOT be used unless altitude is also"
}

// Marshal renders the alert as a CAP 1.2 XML document (3.4). It
// validates first (4.3 producer conformance: a producer MUST NOT emit
// a non-conformant message).
func (a *Alert) Marshal() ([]byte, error) {
	if err := a.Validate(); err != nil {
		return nil, err
	}
	b, err := xml.MarshalIndent(a, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}

// Parse decodes a CAP 1.2 document and validates it (4.4 consumer
// conformance: a consumer MUST reject a non-conformant message; here it
// is refused with the violation named). A document in another
// namespace is refused: CAP 1.1 / 1.0 messages are not silently read
// as 1.2.
func Parse(doc []byte) (*Alert, error) {
	var a Alert
	if err := xml.Unmarshal(doc, &a); err != nil {
		return nil, fmt.Errorf("cap: %w", err)
	}
	if a.XMLName.Space != Namespace {
		return nil, fmt.Errorf("cap: root element is {%s}%s, want {%s}alert (3.2.1)", a.XMLName.Space, a.XMLName.Local, Namespace)
	}
	if err := a.Validate(); err != nil {
		return nil, err
	}
	return &a, nil
}

// Validate applies the clause 3.2 data dictionary constraints and the
// clause 4.2 conformance requirements. Every violation is reported.
func (a *Alert) Validate() error {
	var errs []string
	req := func(name, v string) {
		if strings.TrimSpace(v) == "" {
			errs = append(errs, "alert."+name+" is required (3.2.1)")
		}
	}
	req("identifier", a.Identifier)
	req("sender", a.Sender)
	req("sent", a.Sent)
	for _, f := range []struct{ name, v string }{{"identifier", a.Identifier}, {"sender", a.Sender}} {
		if strings.ContainsAny(f.v, " ,<&") {
			errs = append(errs, "alert."+f.name+" MUST NOT include spaces, commas or restricted characters (< and &) (3.2.1)")
		}
	}
	if a.Sent != "" {
		if _, err := ParseDateTime(a.Sent); err != nil {
			errs = append(errs, "alert.sent: "+err.Error())
		}
	}
	if !in(Statuses, a.Status) {
		errs = append(errs, fmt.Sprintf("alert.status %q not in %v (3.2.1)", a.Status, Statuses))
	}
	if !in(MsgTypes, a.MsgType) {
		errs = append(errs, fmt.Sprintf("alert.msgType %q not in %v (3.2.1)", a.MsgType, MsgTypes))
	}
	if !in(Scopes, a.Scope) {
		errs = append(errs, fmt.Sprintf("alert.scope %q not in %v (3.2.1)", a.Scope, Scopes))
	}
	if a.Scope == "Restricted" && a.Restriction == "" {
		errs = append(errs, "alert.restriction is required when scope is Restricted (3.2.1)")
	}
	if a.Scope == "Private" && a.Addresses == "" {
		errs = append(errs, "alert.addresses is required when scope is Private (3.2.1)")
	}
	if (a.MsgType == "Update" || a.MsgType == "Cancel") && a.References == "" {
		errs = append(errs, "alert.references is required for msgType "+a.MsgType+" (3.2.1)")
	}
	if a.References != "" {
		for _, ref := range strings.Fields(a.References) {
			if strings.Count(ref, ",") != 2 {
				errs = append(errs, fmt.Sprintf("alert.references entry %q is not sender,identifier,sent (3.2.1)", ref))
			}
		}
	}
	if (a.Status == "Exercise" || a.MsgType == "Error") && a.Note == "" {
		errs = append(errs, "alert.note is required for status Exercise / msgType Error (3.2.1)")
	}
	for i := range a.Info {
		for _, e := range a.Info[i].validate() {
			errs = append(errs, fmt.Sprintf("info[%d].%s", i, e))
		}
	}
	if len(errs) > 0 {
		return errors.New("cap: " + strings.Join(errs, "; "))
	}
	return nil
}

func (i *Info) validate() []string {
	var errs []string
	if len(i.Category) == 0 {
		errs = append(errs, "category is required (3.2.2)")
	}
	for _, c := range i.Category {
		if !in(Categories, c) {
			errs = append(errs, fmt.Sprintf("category %q not in %v (3.2.2)", c, Categories))
		}
	}
	if strings.TrimSpace(i.Event) == "" {
		errs = append(errs, "event is required (3.2.2)")
	}
	for _, r := range i.ResponseType {
		if !in(ResponseTypes, r) {
			errs = append(errs, fmt.Sprintf("responseType %q not in %v (3.2.2)", r, ResponseTypes))
		}
	}
	if !in(Urgencies, i.Urgency) {
		errs = append(errs, fmt.Sprintf("urgency %q not in %v (3.2.2)", i.Urgency, Urgencies))
	}
	if !in(Severities, i.Severity) {
		errs = append(errs, fmt.Sprintf("severity %q not in %v (3.2.2)", i.Severity, Severities))
	}
	if !in(Certainties, i.Certainty) {
		errs = append(errs, fmt.Sprintf("certainty %q not in %v (3.2.2)", i.Certainty, Certainties))
	}
	for _, f := range []struct{ name, v string }{{"effective", i.Effective}, {"onset", i.Onset}, {"expires", i.Expires}} {
		if f.v != "" {
			if _, err := ParseDateTime(f.v); err != nil {
				errs = append(errs, f.name+": "+err.Error())
			}
		}
	}
	for j, r := range i.Resource {
		if r.ResourceDesc == "" || r.MimeType == "" {
			errs = append(errs, fmt.Sprintf("resource[%d]: resourceDesc and mimeType are required (3.2.3)", j))
		}
	}
	for j, a := range i.Area {
		if strings.TrimSpace(a.AreaDesc) == "" {
			errs = append(errs, fmt.Sprintf("area[%d].areaDesc is required (3.2.4)", j))
		}
		for k, p := range a.Polygon {
			if _, err := ParsePolygon(p); err != nil {
				errs = append(errs, fmt.Sprintf("area[%d].polygon[%d]: %v", j, k, err))
			}
		}
		for k, c := range a.Circle {
			if _, err := ParseCircle(c); err != nil {
				errs = append(errs, fmt.Sprintf("area[%d].circle[%d]: %v", j, k, err))
			}
		}
		if a.Ceiling != nil && a.Altitude == nil {
			errs = append(errs, fmt.Sprintf("area[%d].ceiling MUST NOT be used unless altitude is also (3.2.4)", j))
		}
	}
	return errs
}

func in(set []string, v string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

// ParseDateTime parses the CAP dateTime form of 3.3.2: the XML Schema
// dateTime restricted to "YYYY-MM-DDThh:mm:ssXzz:zz" — seconds
// present, a numeric zone always present ("Z" is not permitted; UTC is
// written "-00:00" or "+00:00").
func ParseDateTime(s string) (time.Time, error) {
	if strings.HasSuffix(s, "Z") {
		return time.Time{}, fmt.Errorf("dateTime %q uses Z; CAP requires a numeric zone, UTC as -00:00 (3.3.2)", s)
	}
	t, err := time.Parse("2006-01-02T15:04:05-07:00", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("dateTime %q is not YYYY-MM-DDThh:mm:ssXzz:zz (3.3.2)", s)
	}
	return t, nil
}

// FormatDateTime renders t in the 3.3.2 form (numeric zone, UTC as
// "-00:00").
func FormatDateTime(t time.Time) string {
	s := t.Format("2006-01-02T15:04:05-07:00")
	if strings.HasSuffix(s, "+00:00") {
		s = strings.TrimSuffix(s, "+00:00") + "-00:00"
	}
	return s
}

// Reference is one sender,identifier,sent triple of <references>
// (3.2.1).
type Reference struct {
	Sender, Identifier, Sent string
}

// Ref renders the alert's own reference triple for use in a later
// Update / Cancel.
func (a *Alert) Ref() string {
	return a.Sender + "," + a.Identifier + "," + a.Sent
}

// ParseReferences splits <references> into triples.
func ParseReferences(s string) ([]Reference, error) {
	var out []Reference
	for _, ref := range strings.Fields(s) {
		parts := strings.Split(ref, ",")
		if len(parts) != 3 {
			return nil, fmt.Errorf("cap: references entry %q is not sender,identifier,sent (3.2.1)", ref)
		}
		out = append(out, Reference{parts[0], parts[1], parts[2]})
	}
	return out, nil
}

// Expired reports whether every <info> of the alert has an <expires>
// in the past at now. An alert with an <info> lacking <expires> is not
// expired: "If this item is not provided, each recipient is free to set
// its own policy" (3.2.2) — the policy belongs to the consumer.
func (a *Alert) Expired(now time.Time) bool {
	if len(a.Info) == 0 {
		return false
	}
	for _, i := range a.Info {
		if i.Expires == "" {
			return false
		}
		t, err := ParseDateTime(i.Expires)
		if err != nil || !t.Before(now) {
			return false
		}
	}
	return true
}
