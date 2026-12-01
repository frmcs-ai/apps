// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
)

// Purpose is the 4-bit 'purpose tag' carried in the most significant
// bits of a 32-bit MC key identifier (TS 33.180 Annex G, Table G-1).
type Purpose uint8

// Purpose tags of TS 33.180 Table G-1. Values 7–15 are not defined.
const (
	PurposeGMK   Purpose = 0 // group communications (key diversity via UK-ID)
	PurposePCK   Purpose = 1 // private call
	PurposeCSK   Purpose = 2 // client ↔ MC domain signalling (XML and SRTCP)
	PurposeSPK   Purpose = 3 // server ↔ server signalling
	PurposeMKFC  Purpose = 4 // Annex H legacy multicast key
	PurposeMSCCK Purpose = 5 // Annex H
	PurposeMuSiK Purpose = 6 // multicast signalling MCX server → client
)

// String names the purpose for diagnostics.
func (p Purpose) String() string {
	switch p {
	case PurposeGMK:
		return "GMK"
	case PurposePCK:
		return "PCK"
	case PurposeCSK:
		return "CSK"
	case PurposeSPK:
		return "SPK"
	case PurposeMKFC:
		return "MKFC"
	case PurposeMSCCK:
		return "MSCCK"
	case PurposeMuSiK:
		return "MuSiK"
	}
	return fmt.Sprintf("purpose(%d)", uint8(p))
}

// Valid reports whether p is one of the tags defined in Table G-1.
func (p Purpose) Valid() bool { return p <= PurposeMuSiK }

// KeyID is a 32-bit MC key identifier (K-ID): the 4 most significant
// bits are the purpose tag, the 28 least significant bits a random
// value (TS 33.180 clause 5.2.2). It is carried in the CSB ID field
// of the MIKEY common header (Annex E.2/E.3/E.4) and, for a PCK, is
// the SRTP MKI (clause 7.4.1).
type KeyID uint32

// NewKeyID generates a K-ID with the given purpose tag and a fresh
// 28-bit random value. rng defaults to crypto/rand.
func NewKeyID(p Purpose, rng io.Reader) (KeyID, error) {
	if !p.Valid() {
		return 0, fmt.Errorf("mikey: %s is not a TS 33.180 Table G-1 purpose tag", p)
	}
	if rng == nil {
		rng = rand.Reader
	}
	var b [4]byte
	if _, err := io.ReadFull(rng, b[:]); err != nil {
		return 0, fmt.Errorf("mikey: key identifier randomness: %w", err)
	}
	return KeyID(uint32(p)<<28 | binary.BigEndian.Uint32(b[:])&0x0fffffff), nil
}

// Purpose extracts the purpose tag.
func (k KeyID) Purpose() Purpose { return Purpose(uint32(k) >> 28) }

// Random extracts the 28-bit random part.
func (k KeyID) Random() uint32 { return uint32(k) & 0x0fffffff }

// Bytes renders the K-ID as its four big-endian octets — the form used
// as the MKI (clause 7.4.1) and as input to the MIKEY key derivation
// (CSB ID).
func (k KeyID) Bytes() []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(k))
	return b[:]
}

// KeyIDFromBytes parses four big-endian octets.
func KeyIDFromBytes(b []byte) (KeyID, error) {
	if len(b) != 4 {
		return 0, fmt.Errorf("mikey: key identifier must be 4 octets, got %d", len(b))
	}
	return KeyID(binary.BigEndian.Uint32(b)), nil
}
