// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"encoding/xml"
	"fmt"
	"net/http"
)

// NSXCAPError and MIMEXCAPError are the XCAP error namespace and
// media type (IETF RFC 4825 §11).
const (
	NSXCAPError   = "urn:ietf:params:xml:ns:xcap-error"
	MIMEXCAPError = "application/xcap-error+xml"
)

// Fault is an explicit refusal: a missing document, a document that
// fails validation, or a conditional write that lost a race. Every
// refusal path in this package returns one — never a substituted
// default. Element is the RFC 4825 §11 error element name when the
// fault has an XCAP body ("not-found", "constraint-failure"); it is
// empty for faults that are plain HTTP with no XCAP body (412
// Precondition Failed has none in RFC 4825).
type Fault struct {
	Status  int    // HTTP status code the server answers with
	Element string // RFC 4825 §11 element name, or "" for a bodyless fault
	Phrase  string // human-readable reason, named the way TS 24.484's own validation clauses phrase theirs
}

func (f *Fault) Error() string {
	if f.Element == "" {
		return fmt.Sprintf("mcconfig: %d: %s", f.Status, f.Phrase)
	}
	return fmt.Sprintf("mcconfig: %s (%d): %s", f.Element, f.Status, f.Phrase)
}

// NotFound builds the fault of a document or named subset that does
// not exist (RFC 4825 §11 <not-found>, HTTP 404).
func NotFound(phrase string) *Fault {
	return &Fault{Status: http.StatusNotFound, Element: "not-found", Phrase: phrase}
}

// ConstraintFailure builds the fault of a document that does not
// conform to its schema or this package's validation rules (RFC 4825
// §11 <constraint-failure>, HTTP 409) — the same response TS 24.484's
// validation-constraint clauses (8.2.2.6, 8.3.2.6, 8.4.2.6) name for
// every rule they state.
func ConstraintFailure(phrase string) *Fault {
	return &Fault{Status: http.StatusConflict, Element: "constraint-failure", Phrase: phrase}
}

// PreconditionFailed builds the fault of a conditional PUT whose
// If-Match did not name the document's current version (RFC 4825 §8;
// RFC 7232 §4.2), telling the client its copy is stale. RFC 4825
// defines no XCAP-error body for this case, so Element is empty and
// the response is a plain-text HTTP 412.
func PreconditionFailed(phrase string) *Fault {
	return &Fault{Status: http.StatusPreconditionFailed, Phrase: phrase}
}

// BadRequest builds the fault of a request this package cannot even
// parse (malformed XML, unsupported subset name).
func BadRequest(phrase string) *Fault {
	return &Fault{Status: http.StatusBadRequest, Phrase: phrase}
}

// xmlXCAPError is the <xcap-error> response body (RFC 4825 §11).
// Only the two elements this package emits are modelled; the
// remainder of the RFC's catalogue (cannot-insert, not-well-formed,
// not-xml-att-value, not-xml-att-name, not-xml-frag, cannot-delete,
// uniqueness-failure, no-parent, not-utf-8, ...) is not needed by any
// refusal this package produces.
type xmlXCAPError struct {
	XMLName           xml.Name        `xml:"urn:ietf:params:xml:ns:xcap-error xcap-error"`
	NotFound          *xmlPhraseError `xml:"urn:ietf:params:xml:ns:xcap-error not-found"`
	ConstraintFailure *xmlPhraseError `xml:"urn:ietf:params:xml:ns:xcap-error constraint-failure"`
}

type xmlPhraseError struct {
	Phrase string `xml:"phrase,attr,omitempty"`
	Detail string `xml:",chardata"`
}

// body renders the XCAP error body of the fault, or nil when the
// fault carries no XCAP body (Element == "").
func (f *Fault) body() []byte {
	e := &xmlXCAPError{}
	switch f.Element {
	case "not-found":
		e.NotFound = &xmlPhraseError{Phrase: f.Phrase}
	case "constraint-failure":
		e.ConstraintFailure = &xmlPhraseError{Phrase: f.Phrase}
	default:
		return nil
	}
	out, err := xml.Marshal(e)
	if err != nil {
		return nil
	}
	return append([]byte(xml.Header), out...)
}

// writeFault writes a Fault as the HTTP response: an <xcap-error>
// body with the fault's status when it has one, otherwise plain text.
func writeFault(w http.ResponseWriter, f *Fault) {
	if body := f.body(); body != nil {
		w.Header().Set("Content-Type", MIMEXCAPError+"; charset=utf-8")
		w.WriteHeader(f.Status)
		_, _ = w.Write(body)
		return
	}
	http.Error(w, f.Phrase, f.Status)
}

// asFault converts any error into a Fault, defaulting unrecognised
// errors to a 500 with the error text — never a substituted default
// document.
func asFault(err error) *Fault {
	if f, ok := err.(*Fault); ok {
		return f
	}
	return &Fault{Status: http.StatusInternalServerError, Phrase: err.Error()}
}
