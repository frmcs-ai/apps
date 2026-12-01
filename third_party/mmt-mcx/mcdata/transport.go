// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcdata

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// The procedures in this package are transport-agnostic: a SIP stack
// adapter maps its request/response types onto these structs, so the
// same MCData server and client code runs on every product plane.

// Request is an inbound SIP request as the procedures need it.
type Request struct {
	Method      string
	RequestURI  string
	From        string   // bare URI of the From header (display name and tag removed)
	To          string   // bare URI of the To header
	Contact     []string // raw Contact header values (REGISTER)
	Expires     string   // Expires header value, "" when absent
	ContentType string
	Body        []byte
	Source      string // transport source address, for diagnostics
	// PAssertedIdentity is the bare URI of P-Asserted-Identity (RFC 3325)
	// when the transport carries one; the location procedures use it as
	// the report target (TS 24.379 §13.3.4.2 item 1).
	PAssertedIdentity string
	// Dialog identification of the request (RFC 3261 §12): Call-ID, the
	// From tag and the To tag ("" for an out-of-dialog request) and the
	// CSeq number — what the SIP-events procedures (RFC 6665
	// SUBSCRIBE / NOTIFY) need to correlate a subscription.
	CallID  string
	FromTag string
	ToTag   string
	CSeq    uint32
	// Headers carries every header of the request as received (values
	// in wire order, names as sent), for procedures that read headers
	// beyond the fields above (Event, Subscription-State, Accept ...).
	Headers map[string][]string
}

// Dialog names an existing SIP dialog an Outgoing request is sent
// within (RFC 3261 §12.2.1.1): the adapter uses these instead of
// generating a new Call-ID and From tag, and puts RemoteTag in To.
type Dialog struct {
	CallID    string
	LocalTag  string
	RemoteTag string
	CSeq      uint32
}

// Response is what the procedures answer. Warning is the TS 24.282
// §4.9 warning text; the adapter renders it as a Warning header with
// warn-code 399 and itself as warn-agent (RFC 3261 §20.43).
type Response struct {
	Code    int
	Reason  string
	Warning string
	Headers map[string][]string // extra headers (Contact, Date)
	// ToTag, when set on a response to an out-of-dialog request,
	// becomes the tag of the echoed To header — the UAS half of a
	// dialog (RFC 3261 §12.1.1; RFC 6665 §4.2.1.1 for SUBSCRIBE).
	ToTag string
	// ContentType and Body, when set, are the response body.
	ContentType string
	Body        []byte
}

func (r Response) String() string {
	if r.Warning != "" {
		return fmt.Sprintf("%d %s (%s)", r.Code, r.Reason, r.Warning)
	}
	return fmt.Sprintf("%d %s", r.Code, r.Reason)
}

// Outgoing is a request the procedures want sent. Target is the
// host:port to deliver to when the procedures know it (a registered
// contact); empty means "the configured server".
type Outgoing struct {
	Method      string
	RequestURI  string
	From        string
	To          string
	Target      string
	Headers     map[string][]string
	ContentType string
	Body        []byte
	// Dialog, when set, sends the request within that dialog (NOTIFY
	// of RFC 6665 §4.4.1; re-SUBSCRIBE of §4.1.2.2).
	Dialog *Dialog
}

// Transport delivers one request and returns the final response code
// and its Warning text, or an error when no final response arrived
// (RFC 3261 §17.1.2.2 Timer F).
type Transport interface {
	Send(out Outgoing) (code int, warning string, err error)
}

// ExtractURI pulls the URI out of a From/To/Contact header value like
// `"Unit 42" <sip:unit-42@ps>;tag=abc` (RFC 3261 §20.10, §20.20).
func ExtractURI(header string) string {
	if i := strings.Index(header, "<"); i >= 0 {
		if j := strings.Index(header[i+1:], ">"); j >= 0 {
			return header[i+1 : i+1+j]
		}
	}
	s := strings.TrimSpace(header)
	if sc := strings.IndexAny(s, " ;"); sc >= 0 {
		return strings.TrimSpace(s[:sc])
	}
	return s
}

// HeaderParam returns the value of ;name= on a header value, or "".
// Parameters after the closing angle bracket belong to the header,
// those inside belong to the URI (RFC 3261 §20.10).
func HeaderParam(header, name string) string {
	if i := strings.Index(header, ">"); i >= 0 {
		header = header[i+1:]
	}
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, name+"=") {
			return strings.TrimPrefix(part, name+"=")
		}
	}
	return ""
}

// ContactHostPort resolves a Contact URI's host:port (RFC 3261 §19.1.1;
// the port is 5060 only when absent, which is a protocol rule of
// §19.1.2, not a local default). The host must be an IP literal: there
// is no DNS in the procedures.
func ContactHostPort(uri string) (string, error) {
	u := uri
	if i := strings.Index(u, ":"); i >= 0 {
		u = u[i+1:] // strip scheme
	}
	if i := strings.Index(u, "@"); i >= 0 {
		u = u[i+1:]
	}
	if i := strings.IndexAny(u, ";?"); i >= 0 {
		u = u[:i]
	}
	host, port := u, "5060"
	if h, p, err := net.SplitHostPort(u); err == nil {
		host, port = h, p
	}
	if net.ParseIP(host) == nil {
		return "", fmt.Errorf("contact host %q is not an IP literal", host)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 || n > 65535 {
		return "", fmt.Errorf("contact port %q", port)
	}
	return net.JoinHostPort(host, port), nil
}

// UserPart returns the user of a SIP URI.
func UserPart(uri string) string {
	u := uri
	if i := strings.Index(u, ":"); i >= 0 {
		u = u[i+1:]
	}
	if i := strings.Index(u, "@"); i >= 0 {
		u = u[:i]
	}
	return u
}

// HostPart returns the host of a SIP URI (user and parameters removed).
func HostPart(uri string) string {
	u := uri
	if i := strings.Index(u, "@"); i >= 0 {
		u = u[i+1:]
	} else if i := strings.Index(u, ":"); i >= 0 {
		u = u[i+1:]
	}
	if i := strings.IndexAny(u, ";?"); i >= 0 {
		u = u[:i]
	}
	return u
}

var errNoBody = errors.New("mcdata: request carries no body")
