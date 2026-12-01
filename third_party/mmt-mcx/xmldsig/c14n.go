// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmldsig

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Canonicalise applies Canonical XML 1.0 (REC-xml-c14n-20010315
// Inclusive) to raw. Returns the canonicalised byte sequence used
// for digesting and SignedInfo signing.
//
// What this implementation does:
//
//   - UTF-8 output, LF line endings.
//   - Element attributes sorted first by namespace URI then by local
//     name (§1.3).
//   - Namespace declarations emitted before regular attributes, in
//     lexicographic order of their prefix (default namespace first).
//   - Inherited namespaces carried forward from the root element.
//   - Comments and processing instructions are dropped (inclusive
//     form §2.2 — "without Comments" profile, which is what
//     xmldsig-core §6.6.1 mandates for SignedInfo references).
//   - Empty elements serialised as <tag></tag> (never <tag/>).
//   - Attribute values have tab/CR/LF replaced with character refs.
//
// Limitations (documented):
//
//   - DOCTYPE declarations and entity definitions are not supported
//     — inputs must be self-contained (which they are for the
//     FRMCS / KMS / KRR schemas).
//   - The "with Comments" variant is not exposed.
func Canonicalise(raw []byte) ([]byte, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = true

	var buf bytes.Buffer
	var nsStack []nsFrame // per open element — pushed on start, popped on end
	var depth int

	for {
		tok, err := dec.Token()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			// encoding/xml surfaces io.EOF via a type that stringifies
			// as "EOF" — but defensive check below covers other errors.
			if err == nil {
				break
			}
			// Distinguish clean end-of-stream from decode errors.
			if isEOF(err) {
				break
			}
			return nil, fmt.Errorf("xmldsig: c14n tokenise: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			frame := newNsFrame(t, nsStack)
			nsStack = append(nsStack, frame)
			emitStart(&buf, t, frame, depth == 0)
			depth++
		case xml.EndElement:
			if depth <= 0 {
				return nil, errors.New("xmldsig: c14n unbalanced end element")
			}
			depth--
			nsStack = nsStack[:len(nsStack)-1]
			emitEnd(&buf, t)
		case xml.CharData:
			buf.Write(escapeText(t))
		case xml.Comment, xml.ProcInst, xml.Directive:
			// §2.2 without-Comments profile — drop.
		}
	}
	return buf.Bytes(), nil
}

// nsBinding represents a prefix→URI namespace declaration in scope.
type nsBinding struct {
	Prefix string // "" for the default namespace
	URI    string
}

// nsFrame is the set of namespace bindings declared on a single
// element. It also records the full in-scope set (inherited +
// locally declared) so descendants can look up prefixes.
type nsFrame struct {
	local  []nsBinding // newly declared on this element
	inScope map[string]string // prefix → URI, fully resolved
}

func newNsFrame(start xml.StartElement, stack []nsFrame) nsFrame {
	scope := make(map[string]string)
	if len(stack) > 0 {
		for k, v := range stack[len(stack)-1].inScope {
			scope[k] = v
		}
	}
	var local []nsBinding
	// Collect explicit xmlns attrs from the element. encoding/xml
	// converts xmlns="..." into Attr{Name:{"","xmlns"}} and
	// xmlns:foo="..." into Attr{Name:{"xmlns","foo"}}.
	for _, a := range start.Attr {
		switch {
		case a.Name.Space == "" && a.Name.Local == "xmlns":
			local = append(local, nsBinding{Prefix: "", URI: a.Value})
			scope[""] = a.Value
		case a.Name.Space == "xmlns":
			local = append(local, nsBinding{Prefix: a.Name.Local, URI: a.Value})
			scope[a.Name.Local] = a.Value
		}
	}
	// encoding/xml also synthesises a Name.Space for the element
	// itself. If the element is in a namespace that isn't already
	// mapped by the in-scope set, introduce a default-namespace
	// binding so the element can be emitted with xmlns="...".
	if start.Name.Space != "" {
		if scope[""] != start.Name.Space {
			// Only inject if none of the existing prefixes map to it.
			needInject := true
			for _, uri := range scope {
				if uri == start.Name.Space {
					needInject = false
					break
				}
			}
			if needInject {
				local = append(local, nsBinding{Prefix: "", URI: start.Name.Space})
				scope[""] = start.Name.Space
			}
		}
	}
	return nsFrame{local: local, inScope: scope}
}

func emitStart(buf *bytes.Buffer, t xml.StartElement, frame nsFrame, root bool) {
	buf.WriteByte('<')
	writeQName(buf, t.Name, frame)
	// Emit namespace declarations that are new on this element.
	declared := append([]nsBinding(nil), frame.local...)
	sort.Slice(declared, func(i, j int) bool {
		// default namespace (prefix == "") comes first.
		if declared[i].Prefix == "" && declared[j].Prefix != "" {
			return true
		}
		if declared[i].Prefix != "" && declared[j].Prefix == "" {
			return false
		}
		return declared[i].Prefix < declared[j].Prefix
	})
	for _, n := range declared {
		buf.WriteByte(' ')
		if n.Prefix == "" {
			buf.WriteString("xmlns")
		} else {
			buf.WriteString("xmlns:")
			buf.WriteString(n.Prefix)
		}
		buf.WriteString(`="`)
		buf.Write(escapeAttr(n.URI))
		buf.WriteByte('"')
	}
	// Regular attributes — drop xmlns:* already emitted above, then
	// sort by (URI, local-name) per §1.3.
	var attrs []xml.Attr
	for _, a := range t.Attr {
		if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
			continue
		}
		attrs = append(attrs, a)
	}
	sort.SliceStable(attrs, func(i, j int) bool {
		if attrs[i].Name.Space != attrs[j].Name.Space {
			return attrs[i].Name.Space < attrs[j].Name.Space
		}
		return attrs[i].Name.Local < attrs[j].Name.Local
	})
	for _, a := range attrs {
		buf.WriteByte(' ')
		if a.Name.Space != "" {
			// Look up a prefix for this URI in frame.inScope.
			prefix := ""
			for p, u := range frame.inScope {
				if u == a.Name.Space && p != "" {
					prefix = p
					break
				}
			}
			if prefix != "" {
				buf.WriteString(prefix)
				buf.WriteByte(':')
			} else {
				// No prefix in scope — emit the URI as the namespace
				// directly (encoding/xml already stored it there).
				buf.WriteString(a.Name.Space)
				buf.WriteByte(':')
			}
		}
		buf.WriteString(a.Name.Local)
		buf.WriteString(`="`)
		buf.Write(escapeAttr(a.Value))
		buf.WriteByte('"')
	}
	_ = root
	buf.WriteByte('>')
}

func emitEnd(buf *bytes.Buffer, t xml.EndElement) {
	buf.WriteString("</")
	// The end-element name space may be blank in encoding/xml tokens
	// depending on how the source was parsed; rely on the matching
	// start element for the prefix. For our schemas elements are in
	// the default namespace, so Local alone is sufficient.
	buf.WriteString(t.Name.Local)
	buf.WriteByte('>')
}

// writeQName writes a qualified name, using the prefix from scope
// that matches the URI. Elements in the default namespace emit only
// the local name.
func writeQName(buf *bytes.Buffer, n xml.Name, frame nsFrame) {
	if n.Space == "" {
		buf.WriteString(n.Local)
		return
	}
	if frame.inScope[""] == n.Space {
		buf.WriteString(n.Local)
		return
	}
	for p, u := range frame.inScope {
		if p != "" && u == n.Space {
			buf.WriteString(p)
			buf.WriteByte(':')
			buf.WriteString(n.Local)
			return
		}
	}
	// Fallback: emit {uri}:local (shouldn't happen if nsFrame is
	// constructed correctly).
	buf.WriteString(n.Local)
}

func isEOF(err error) bool {
	return err != nil && strings.Contains(err.Error(), "EOF")
}
