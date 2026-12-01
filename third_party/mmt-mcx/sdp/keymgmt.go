// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdp

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Key management extension for SDP (IETF RFC 4567 §3.1):
//
//	key-mgmt-attribute = "key-mgmt" ":" 0*1SP prtcl-id SP keymgmt-data
//	prtcl-id           = KMPID            ; "mikey"
//	keymgmt-data       = base64
//
// TS 24.379 §6.2.1 requires the MIKEY-SAKKE I_MESSAGE of a private
// call with end-to-end security in an "a=key-mgmt" attribute with the
// "mikey" protocol identifier (RFC 4567 §9.3). The attribute may sit
// at session level or media level; a media-level attribute overrides
// the session-level one for that media (RFC 4567 §3.1).

// KeyMgmtAttr is the attribute name.
const KeyMgmtAttr = "key-mgmt"

// KMPIDMikey is the protocol identifier registered for MIKEY
// (RFC 4567 §9.3).
const KMPIDMikey = "mikey"

// KeyMgmtMikey renders an a=key-mgmt attribute carrying a MIKEY
// message.
func KeyMgmtMikey(mikeyMessage []byte) (Attribute, error) {
	if len(mikeyMessage) == 0 {
		return Attribute{}, errors.New("sdp: empty MIKEY message")
	}
	return Attribute{Key: KeyMgmtAttr, Value: KMPIDMikey + " " + base64.StdEncoding.EncodeToString(mikeyMessage)}, nil
}

// KeyMgmt is a parsed key-mgmt attribute.
type KeyMgmt struct {
	Protocol string
	Data     []byte
}

// ParseKeyMgmt parses the value of an a=key-mgmt attribute. The
// grammar allows at most one leading space before the protocol
// identifier and exactly one space before the base64 data.
func ParseKeyMgmt(value string) (KeyMgmt, error) {
	v := strings.TrimPrefix(value, " ")
	proto, data, ok := strings.Cut(v, " ")
	if !ok || proto == "" || data == "" {
		return KeyMgmt{}, fmt.Errorf("sdp: key-mgmt value %q is not \"prtcl-id SP keymgmt-data\" (RFC 4567 §3.1)", value)
	}
	if strings.ContainsAny(data, " \t") {
		return KeyMgmt{}, errors.New("sdp: key-mgmt data must be a single base64 token (RFC 4567 §3.1)")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return KeyMgmt{}, fmt.Errorf("sdp: key-mgmt data is not base64: %w", err)
	}
	return KeyMgmt{Protocol: proto, Data: raw}, nil
}

// FindKeyMgmt returns the key-mgmt attributes that apply to media
// index i of s: the media-level ones if any are present, otherwise
// the session-level ones (RFC 4567 §3.1). i = -1 selects session
// level only.
func FindKeyMgmt(s *Session, i int) ([]KeyMgmt, error) {
	var attrs []Attribute
	if i >= 0 && i < len(s.Media) {
		attrs = keyMgmtAttrs(s.Media[i].Attributes)
	}
	if len(attrs) == 0 {
		attrs = keyMgmtAttrs(s.Attributes)
	}
	var out []KeyMgmt
	for _, a := range attrs {
		km, err := ParseKeyMgmt(a.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, km)
	}
	return out, nil
}

func keyMgmtAttrs(attrs []Attribute) []Attribute {
	var out []Attribute
	for _, a := range attrs {
		if a.Key == KeyMgmtAttr {
			out = append(out, a)
		}
	}
	return out
}
