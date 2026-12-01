// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mikey implements the standards-defined key schedule between a
// MIKEY-SAKKE transported 3GPP MCX traffic key and SRTP. It does not parse or
// authenticate I_MESSAGE payloads; callers must verify ECCSI before using the
// recovered GMK/PCK.
package mikey

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	TrafficKeySize = 16
	KeyIDSize      = 4
	RANDMinSize    = 16

	tekConstant  uint32 = 0x2ad01c64
	saltConstant uint32 = 0x39a2c14b
)

// SRTPContext contains the AEAD_AES_128_GCM master material required by
// TS 33.180 clauses 7.4 and 7.5. The MKI is four bytes for PCK and eight bytes
// for GMK (GMK-ID || GUK-ID).
type SRTPContext struct {
	MasterKey  []byte
	MasterSalt []byte
	MKI        []byte
}

// DerivePrivate derives the SRTP master key/salt from a PCK. Valid CS-IDs are
// 0/1 for MCPTT and 2/3 for MCVideo (TS 33.180 table E.1.3-1).
func DerivePrivate(pck, pckID, rand []byte, csID byte) (SRTPContext, error) {
	if err := validateInputs(pck, pckID, rand); err != nil {
		return SRTPContext{}, err
	}
	if pckID[0]>>4 != 1 {
		return SRTPContext{}, errors.New("mikey: PCK-ID purpose tag is not 1")
	}
	if csID > 3 {
		return SRTPContext{}, fmt.Errorf("mikey: private-call CS-ID %d is not 0..3", csID)
	}
	return deriveContext(pck, pckID, rand, csID, pckID), nil
}

// DeriveGroup derives the per-transmitter GUK-ID and SRTP master material
// from a GMK. Valid CS-IDs are 4 (MCPTT) and 5 (MCVideo).
func DeriveGroup(gmk, gmkID, rand []byte, csID byte, senderMCXID string) (SRTPContext, error) {
	if err := validateInputs(gmk, gmkID, rand); err != nil {
		return SRTPContext{}, err
	}
	if gmkID[0]>>4 != 0 {
		return SRTPContext{}, errors.New("mikey: GMK-ID purpose tag is not 0")
	}
	if csID != 4 && csID != 5 {
		return SRTPContext{}, fmt.Errorf("mikey: group-call CS-ID %d is not 4 or 5", csID)
	}
	gukID, err := GUKID(gmk, gmkID, senderMCXID)
	if err != nil {
		return SRTPContext{}, err
	}
	mki := make([]byte, 0, 2*KeyIDSize)
	mki = append(mki, gmkID...)
	mki = append(mki, gukID...)
	return deriveContext(gmk, gukID, rand, csID, mki), nil
}

// GroupMKILen is the MKI length of GMK-protected SRTP: GMK-ID || GUK-ID
// (TS 33.180 clause 7.4.2; 7.5).
const GroupMKILen = 2 * KeyIDSize

// DeriveGroupReceiver derives the SRTP master material a group member
// needs to receive another member's stream, from the MKI of that
// stream (GMK-ID || GUK-ID, TS 33.180 7.4.2 / 7.5.2 step 1): the
// GMK-ID selects the GMK, the GUK-ID is the transmitter's end-point
// specific key identifier used as the MIKEY CSB ID in the key
// derivation (7.4.2), so the receiver needs no knowledge of the
// transmitter's MC service ID. Valid CS-IDs are 4 (MCPTT) and 5
// (MCVideo).
func DeriveGroupReceiver(gmk, rand []byte, csID byte, mki []byte) (SRTPContext, error) {
	if len(mki) != GroupMKILen {
		return SRTPContext{}, fmt.Errorf("mikey: group MKI is %d octets, GMK-ID || GUK-ID is %d", len(mki), GroupMKILen)
	}
	gmkID, gukID := mki[:KeyIDSize], mki[KeyIDSize:]
	if err := validateInputs(gmk, gmkID, rand); err != nil {
		return SRTPContext{}, err
	}
	if gmkID[0]>>4 != 0 || gukID[0]>>4 != 0 {
		return SRTPContext{}, errors.New("mikey: group MKI purpose tags are not GMK (TS 33.180 Annex G)")
	}
	if csID != 4 && csID != 5 {
		return SRTPContext{}, fmt.Errorf("mikey: group-call CS-ID %d is not 4 or 5", csID)
	}
	return deriveContext(gmk, gukID, rand, csID, append([]byte(nil), mki...)), nil
}

// GUKID implements TS 33.180 Annex F.1.3 and clause 7.4.2. The User Salt is
// the 28 least-significant bits of HMAC-SHA-256(GMK, 0x50 || ID || len(ID));
// GUK-ID is GMK-ID XOR User Salt.
func GUKID(gmk, gmkID []byte, senderMCXID string) ([]byte, error) {
	if len(gmk) != TrafficKeySize {
		return nil, fmt.Errorf("mikey: GMK is %d bytes, want %d", len(gmk), TrafficKeySize)
	}
	if len(gmkID) != KeyIDSize {
		return nil, fmt.Errorf("mikey: GMK-ID is %d bytes, want %d", len(gmkID), KeyIDSize)
	}
	id := []byte(senderMCXID)
	if len(id) == 0 || len(id) > 65535 {
		return nil, errors.New("mikey: sender MCX ID must be 1..65535 UTF-8 bytes")
	}
	s := make([]byte, 1+len(id)+2)
	s[0] = 0x50
	copy(s[1:], id)
	binary.BigEndian.PutUint16(s[1+len(id):], uint16(len(id)))
	m := hmac.New(sha256.New, gmk)
	_, _ = m.Write(s)
	sum := m.Sum(nil)
	userSalt := append([]byte(nil), sum[len(sum)-KeyIDSize:]...)
	userSalt[0] &= 0x0f
	gukID := make([]byte, KeyIDSize)
	for i := range gukID {
		gukID[i] = gmkID[i] ^ userSalt[i]
	}
	return gukID, nil
}

func validateInputs(trafficKey, keyID, rand []byte) error {
	if len(trafficKey) != TrafficKeySize {
		return fmt.Errorf("mikey: traffic key is %d bytes, want %d", len(trafficKey), TrafficKeySize)
	}
	if len(keyID) != KeyIDSize {
		return fmt.Errorf("mikey: key ID is %d bytes, want %d", len(keyID), KeyIDSize)
	}
	if len(rand) < RANDMinSize || len(rand) > 255 {
		return fmt.Errorf("mikey: RAND is %d bytes, want %d..255", len(rand), RANDMinSize)
	}
	return nil
}

func deriveContext(tgk, csbID, rand []byte, csID byte, mki []byte) SRTPContext {
	return SRTPContext{
		MasterKey:  deriveTGK(tgk, tekConstant, csID, csbID, rand, 16),
		MasterSalt: deriveTGK(tgk, saltConstant, csID, csbID, rand, 12),
		MKI:        append([]byte(nil), mki...),
	}
}

// deriveTGK applies RFC 3830 section 4.1.3 with PRF-HMAC-SHA-256 from
// RFC 6043 section 6.1: label = constant || cs_id || csb_id || RAND.
func deriveTGK(tgk []byte, constant uint32, csID byte, csbID, rand []byte, outLen int) []byte {
	label := make([]byte, 0, 4+1+len(csbID)+len(rand))
	var c [4]byte
	binary.BigEndian.PutUint32(c[:], constant)
	label = append(label, c[:]...)
	label = append(label, csID)
	label = append(label, csbID...)
	label = append(label, rand...)
	return prfHMACSHA256(tgk, label, outLen)
}

func prfHMACSHA256(inputKey, label []byte, outLen int) []byte {
	const splitSize = 32 // half the SHA-256 compression-block size
	blocks := (len(inputKey) + splitSize - 1) / splitSize
	out := make([]byte, outLen)
	for i := 0; i < blocks; i++ {
		end := (i + 1) * splitSize
		if end > len(inputKey) {
			end = len(inputKey)
		}
		p := pHashSHA256(inputKey[i*splitSize:end], label, outLen)
		for j := range out {
			out[j] ^= p[j]
		}
	}
	return out
}

func pHashSHA256(key, label []byte, outLen int) []byte {
	a := append([]byte(nil), label...)
	out := make([]byte, 0, outLen+sha256.Size)
	for len(out) < outLen {
		m := hmac.New(sha256.New, key)
		_, _ = m.Write(a)
		a = m.Sum(nil)
		m = hmac.New(sha256.New, key)
		_, _ = m.Write(a)
		_, _ = m.Write(label)
		out = append(out, m.Sum(nil)...)
	}
	return out[:outLen]
}
