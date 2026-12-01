// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttfloor

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/makemytechnology/mmt-mcx/srtp"
)

// headerLen is the portion of every RTCP APP MCPT packet — clauses
// 8.1.2 (the four-octet RTCP common header, ending in the SSRC) and
// 8.1.3 (the four-octet "MCPT" name) — that MarshalSecure/ParseSecure
// leave in the clear as SRTCP associated data (RFC 7714 §9): enough to
// route the packet to its call/binding and demultiplex it as MCPT,
// never enough to read who may talk, at what priority, or who has
// been revoked (the TS 24.380 fields, clause 8.2.3).
const headerLen = 12

var (
	// ErrNoSecurityContext is returned by MarshalSecure/ParseSecure
	// when called with a nil SRTCP context: TS 33.180 clause 7.6
	// requires floor control to be protected whenever its media is,
	// so this package never substitutes the cleartext wire format for
	// a missing key.
	ErrNoSecurityContext = errors.New("mcpttfloor: no SRTCP context: refusing to send or accept floor control in the clear")
)

// MarshalSecure renders m as an SRTCP-protected RTCP APP packet
// (TS 33.180 clause 7.6; RFC 7714 §9): the clauses 8.1.2/8.1.3 header
// stays in the clear as associated data, the clause 8.2 fields are
// AEAD-encrypted and authenticated together with it, and the AEAD
// tag, SRTCP index/E-bit and MKI are appended (RFC 3711 §3.4). ctx
// must be the SRTCP context derived from the call's media crypto
// session (TS 33.180 clause 7.4.1); a nil ctx is refused rather than
// silently falling back to MarshalBinary's cleartext form.
func (m Message) MarshalSecure(ctx *srtp.SRTCPGCM) ([]byte, error) {
	if ctx == nil {
		return nil, ErrNoSecurityContext
	}
	plain, err := m.MarshalBinary()
	if err != nil {
		return nil, err
	}
	// plain's own RTCP length field (clause 8.1.2) already describes
	// plain's own size, which is exactly the reconstructed buffer
	// ParseSecure hands to Parse after decryption — so it is left as
	// MarshalBinary computed it, not rewritten to the (larger) wire
	// size of the protected packet Protect returns.
	return ctx.Protect(plain, headerLen)
}

// ParseSecure authenticates, decrypts and parses an SRTCP-protected
// RTCP APP MCPT packet built by MarshalSecure. Fields are never
// returned from a packet that failed authentication, was replayed, or
// used the wrong MKI. ctx must be the SRTCP context derived from the
// call's media crypto session; a nil ctx is refused.
func ParseSecure(raw []byte, ctx *srtp.SRTCPGCM) (Message, error) {
	if ctx == nil {
		return Message{}, ErrNoSecurityContext
	}
	if _, ok := PeekSSRC(raw); !ok {
		return Message{}, ErrNotMCPT
	}
	plain, err := ctx.Unprotect(raw, headerLen)
	if err != nil {
		return Message{}, fmt.Errorf("mcpttfloor: SRTCP authentication failed: %w", err)
	}
	return Parse(plain)
}

// PeekSSRC reads the SSRC of a well-formed RTCP APP MCPT packet
// without requiring it to be decrypted first. This is safe because
// TS 33.180's SRTCP profile (RFC 7714 §9) leaves the RTCP header,
// SSRC included, in the clear as associated data: routing a received
// packet to the right call/binding never needs the key, only reading
// its fields does.
func PeekSSRC(raw []byte) (uint32, bool) {
	if len(raw) < headerLen || raw[0]>>6 != rtcpVersion || raw[1] != rtcpAPP || string(raw[8:12]) != appName {
		return 0, false
	}
	return binary.BigEndian.Uint32(raw[4:8]), true
}
