// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmldsig

import (
	"bytes"
	"encoding/xml"
	"fmt"
)

// CanonicalElement returns the Canonical XML 1.0 form of v's
// encoding/xml marshalled output, suitable as the byte sequence
// signed or digested by a <ds:Signature>. Delegates to Canonicalise
// (see c14n.go), which implements REC-xml-c14n-20010315 inclusive
// (without Comments) per xmldsig-core §6.6.1.
func CanonicalElement(v any) ([]byte, error) {
	raw, err := xml.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("xmldsig: marshal: %w", err)
	}
	return Canonicalise(raw)
}

// escapeText XML-escapes character data for the canonical output
// (text nodes).
func escapeText(in []byte) []byte {
	var buf bytes.Buffer
	for _, b := range in {
		switch b {
		case '<':
			buf.WriteString("&lt;")
		case '>':
			buf.WriteString("&gt;")
		case '&':
			buf.WriteString("&amp;")
		case '\r':
			buf.WriteString("&#xD;")
		default:
			buf.WriteByte(b)
		}
	}
	return buf.Bytes()
}

// escapeAttr XML-escapes an attribute value per REC-xml-c14n §2.3.
func escapeAttr(in string) []byte {
	var buf bytes.Buffer
	for i := 0; i < len(in); i++ {
		b := in[i]
		switch b {
		case '<':
			buf.WriteString("&lt;")
		case '&':
			buf.WriteString("&amp;")
		case '"':
			buf.WriteString("&quot;")
		case '\t':
			buf.WriteString("&#x9;")
		case '\n':
			buf.WriteString("&#xA;")
		case '\r':
			buf.WriteString("&#xD;")
		default:
			buf.WriteByte(b)
		}
	}
	return buf.Bytes()
}
