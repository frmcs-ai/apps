// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// Key Parameters ("associated parameters") of a distributed key,
// TS 33.180 clause 5.2.4 and Annex E.6: the parameters travel in a
// MIKEY General Extension payload of type '3GPP key parameters' (IANA
// value 7, E.6.1; TS 24.481 Table 7.5.4-2) inside the signed envelope
// of the I_MESSAGE, and are themselves an MCData Protected Payload
// (clause 8.5.4) encrypted under the key the I_MESSAGE transports —
// so a receiver that cannot decrypt them rejects the key (5.2.4).

// KeyType is the E.6.11 Key Type IE value (Table E.6.11-1).
type KeyType uint8

const (
	KeyTypeGMK   KeyType = 0
	KeyTypePCK   KeyType = 1
	KeyTypeCSK   KeyType = 2
	KeyTypeSPK   KeyType = 3
	KeyTypeMKFC  KeyType = 4
	KeyTypeMSCCK KeyType = 5
	KeyTypeMuSiK KeyType = 6
)

func (k KeyType) String() string {
	switch k {
	case KeyTypeGMK:
		return "GMK"
	case KeyTypePCK:
		return "PCK"
	case KeyTypeCSK:
		return "CSK"
	case KeyTypeSPK:
		return "SPK"
	case KeyTypeMKFC:
		return "MKFC"
	case KeyTypeMSCCK:
		return "MSCCK"
	case KeyTypeMuSiK:
		return "MuSiK"
	}
	return fmt.Sprintf("KeyType(%d)", uint8(k))
}

// Valid reports whether k is assigned in Table E.6.11-1.
func (k KeyType) Valid() bool { return k <= KeyTypeMuSiK }

// hasGroupIDs reports whether the MC group IDs IE is present for this
// key type (E.6.1 NOTE, E.6.3: GMK, MKFC or MuSiK only).
func (k KeyType) hasGroupIDs() bool {
	return k == KeyTypeGMK || k == KeyTypeMKFC || k == KeyTypeMuSiK
}

// Status bits of the E.6.9 Status field (Table E.6.9-1, LSB first).
// Bit 0: '0' = key is revoked, '1' = not revoked. Bit 1: '1' = the key
// has been shared with an MC Security Gateway. Undefined bits are
// ignored on receipt.
const (
	statusNotRevoked      uint32 = 1 << 0
	statusSecurityGateway uint32 = 1 << 1
)

// KeyParameters is the decoded Key Parameters payload content
// (Table E.6.1-1).
type KeyParameters struct {
	KeyType KeyType
	// Revoked mirrors Status bit 0 = '0' (E.6.9): the key and its
	// K-ID shall not be used (5.2.4); a GMS repeats the distribution
	// with this set to revoke a security context (5.7.2).
	Revoked bool
	// SecurityGateway mirrors Status bit 1: the key is shared with an
	// MC Security Gateway (5.7.2, Annex L) and the user is to be warned.
	SecurityGateway bool
	// ActivationTime is when the key may start to be used (E.6.4).
	// Zero means "the timestamp of the received I_MESSAGE".
	ActivationTime time.Time
	// ExpiryTime is when the key shall no longer be used (E.6.10);
	// zero means the key does not expire.
	ExpiryTime time.Time
	// Text is the user-readable name of the key (E.6.5); may be empty.
	Text string
	// GroupIDs are the MC group IDs the key serves (E.6.3), present
	// only for GMK / MKFC / MuSiK. At most 255.
	GroupIDs []string
}

// Wire constants of the Key Parameters payload.
const (
	// keyParametersIEI is the 1-octet IEI of the type 6 Key
	// Parameters payload (E.6.1). The held text of TS 33.180 V19.4.0
	// names the IEI but assigns no value, and TS 24.282 V19.7.0 does
	// not list it; the value below is a local assignment outside the
	// IEIs TS 24.282 clause 15 occupies, checked on receipt.
	keyParametersIEI uint8 = 0xE0
	// groupIDIEI is the MCData group ID IEI, TS 24.282 clause 15.2.14
	// (type 6 TLV-E) as assigned in its deferred-list / group
	// emergency alert message tables (value 7B).
	groupIDIEI uint8 = 0x7B

	timeFieldLen = 5 // E.6.4 / E.6.10: 5 octets of seconds since 1970-01-01T00:00Z
	statusLen    = 4 // E.6.9
	maxGroupIDs  = 255

	// Protected Payload (clause 8.5.4.1, Table 8.5.4.1-1).
	//
	// ppMessageType: the Key Parameters payload has no MCData message
	// identity to inherit (E.6.1 wraps it directly; 8.5.1 defines the
	// bits 7/8 protection markers only). Bit 7 ('protected', 8.5.1) is
	// set and the message identity bits are zero; receivers check the
	// protected bit and that the identity is zero.
	ppMessageType uint8 = 0x40
	// ppAlgorithmAES128GCM is the 'Payload algorithm' field value for
	// DP_AES_128_GCM (Table 8.5.4.2-1). The held texts define the
	// algorithm by name only and assign no field coding; 1 is the
	// local coding for the first table entry (2 would be
	// DP_AES_256_GCM, Table 8.5.4.2-2, not used here).
	ppAlgorithmAES128GCM uint8 = 1
	ppIVLen                    = 16 // Table 8.5.4.2-1: IV length 128 bits
	ppTagLen                   = 16 // Table 8.5.4.2-1: AEAD tag 128 bits
	ppPayloadIEI         uint8 = 0x78 // 'Payload' IE of TS 24.282 clause 15.2.13 (type 6 TLV-E)
	ppHeaderLen                = 1 + 5 + 4 + 1 + 1 + ppIVLen + 4
	kdfFCPayloadProtection     = 0x53 // Annex F.1.5
)

// encode renders the Key Parameters payload content (Table E.6.1-1):
// Key Type V1, Status V4, Activation Time V5, Expiry Time V5, Text
// LV-E, MC Group IDs LV-E (E.6.3: 'Number of Group IDs' then one
// Group ID TLV-E each; absent unless the key type is GMK/MKFC/MuSiK).
func (p *KeyParameters) encode() ([]byte, error) {
	if !p.KeyType.Valid() {
		return nil, fmt.Errorf("mikey: key type %d is not assigned in TS 33.180 Table E.6.11-1", uint8(p.KeyType))
	}
	if len(p.Text) > 0xffff {
		return nil, errors.New("mikey: key parameters Text exceeds a two-octet length")
	}
	if len(p.GroupIDs) > maxGroupIDs {
		return nil, fmt.Errorf("mikey: %d MC group IDs, E.6.3 allows at most %d", len(p.GroupIDs), maxGroupIDs)
	}
	if !p.KeyType.hasGroupIDs() && len(p.GroupIDs) > 0 {
		return nil, fmt.Errorf("mikey: MC group IDs are only carried for GMK, MKFC or MuSiK (E.6.3), not %s", p.KeyType)
	}
	var b []byte
	b = append(b, uint8(p.KeyType))
	status := statusNotRevoked
	if p.Revoked {
		status &^= statusNotRevoked
	}
	if p.SecurityGateway {
		status |= statusSecurityGateway
	}
	b = binary.BigEndian.AppendUint32(b, status)
	act, err := encodeTime5(p.ActivationTime)
	if err != nil {
		return nil, fmt.Errorf("activation time: %w", err)
	}
	exp, err := encodeTime5(p.ExpiryTime)
	if err != nil {
		return nil, fmt.Errorf("expiry time: %w", err)
	}
	b = append(b, act...)
	b = append(b, exp...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(p.Text)))
	b = append(b, p.Text...)
	if p.KeyType.hasGroupIDs() {
		var ids []byte
		ids = append(ids, uint8(len(p.GroupIDs)))
		for _, g := range p.GroupIDs {
			if g == "" || len(g) > 0xffff {
				return nil, errors.New("mikey: MC group ID must be 1..65535 octets (TS 24.282 15.2.14)")
			}
			ids = append(ids, groupIDIEI)
			ids = binary.BigEndian.AppendUint16(ids, uint16(len(g)))
			ids = append(ids, g...)
		}
		if len(ids) > 0xffff {
			return nil, errors.New("mikey: MC group IDs IE exceeds a two-octet length")
		}
		b = binary.BigEndian.AppendUint16(b, uint16(len(ids)))
		b = append(b, ids...)
	}
	return b, nil
}

// decodeKeyParameters parses the Key Parameters payload content.
func decodeKeyParameters(b []byte) (*KeyParameters, error) {
	r := &reader{b: b}
	kt, err := r.u8()
	if err != nil {
		return nil, errors.New("mikey: key parameters: missing Key Type")
	}
	p := &KeyParameters{KeyType: KeyType(kt)}
	if !p.KeyType.Valid() {
		return nil, fmt.Errorf("mikey: key parameters: key type %d is not assigned in Table E.6.11-1", kt)
	}
	status, err := r.u32()
	if err != nil {
		return nil, errors.New("mikey: key parameters: missing Status")
	}
	p.Revoked = status&statusNotRevoked == 0
	p.SecurityGateway = status&statusSecurityGateway != 0
	act, err := r.bytes(timeFieldLen)
	if err != nil {
		return nil, errors.New("mikey: key parameters: missing Activation Time")
	}
	exp, err := r.bytes(timeFieldLen)
	if err != nil {
		return nil, errors.New("mikey: key parameters: missing Expiry Time")
	}
	p.ActivationTime = decodeTime5(act)
	p.ExpiryTime = decodeTime5(exp)
	tl, err := r.u16()
	if err != nil {
		return nil, errors.New("mikey: key parameters: missing Text length")
	}
	text, err := r.bytes(int(tl))
	if err != nil {
		return nil, errors.New("mikey: key parameters: truncated Text")
	}
	p.Text = string(text)
	if p.KeyType.hasGroupIDs() {
		gl, err := r.u16()
		if err != nil {
			return nil, fmt.Errorf("mikey: key parameters: %s without the MC group IDs IE (E.6.3)", p.KeyType)
		}
		body, err := r.bytes(int(gl))
		if err != nil {
			return nil, errors.New("mikey: key parameters: truncated MC group IDs")
		}
		gr := &reader{b: body}
		n, err := gr.u8()
		if err != nil {
			return nil, errors.New("mikey: key parameters: MC group IDs without 'Number of Group IDs'")
		}
		for i := 0; i < int(n); i++ {
			iei, err := gr.u8()
			if err != nil || iei != groupIDIEI {
				return nil, fmt.Errorf("mikey: key parameters: group ID %d is not an MCData group ID TLV-E (IEI %02X, TS 24.282 15.2.14)", i+1, groupIDIEI)
			}
			l, err := gr.u16()
			if err != nil {
				return nil, errors.New("mikey: key parameters: group ID without length")
			}
			v, err := gr.bytes(int(l))
			if err != nil || l == 0 {
				return nil, errors.New("mikey: key parameters: truncated or empty group ID")
			}
			p.GroupIDs = append(p.GroupIDs, string(v))
		}
		if gr.remaining() != 0 {
			return nil, errors.New("mikey: key parameters: MC group IDs carries more than 'Number of Group IDs' announces")
		}
	}
	// A Reserved IE (E.6.6, optional TLV-E) may follow; its coding is
	// outside the specification and it is ignored, as are further
	// octets, which is the MONP rule for unknown trailing IEs.
	return p, nil
}

func encodeTime5(t time.Time) ([]byte, error) {
	if t.IsZero() {
		return make([]byte, timeFieldLen), nil
	}
	s := t.Unix()
	if s < 0 || s >= 1<<40 {
		return nil, fmt.Errorf("time %s does not fit five octets of seconds since 1970", t.UTC().Format(time.RFC3339))
	}
	out := make([]byte, timeFieldLen)
	for i := timeFieldLen - 1; i >= 0; i-- {
		out[i] = byte(s)
		s >>= 8
	}
	return out, nil
}

func decodeTime5(b []byte) time.Time {
	var s int64
	for _, x := range b {
		s = s<<8 | int64(x)
	}
	if s == 0 {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC()
}

// dpck derives the MCData Payload Cipher Key from the DPPK (here the
// transported key) per Annex F.1.5: the TS 33.220 Annex B KDF with
// FC = 0x53, P0 = DPPK-ID and L0 its length; for a 128-bit DPPK the
// 128 least significant bits of the 256-bit output are the DPCK.
//
// Text discrepancy recorded: F.1.5 says "L0 = length of above ...
// (i.e. 0x00 0x17)" while defining P0 as the four-octet DPPK-ID; the
// implementation follows the definition (L0 = 0x00 0x04), which is the
// TS 33.220 B.2 rule, not the parenthetical example.
func dpck(dppk, dppkID []byte) ([]byte, error) {
	if len(dppk) != MCKeySize {
		return nil, fmt.Errorf("mikey: DPPK is %d octets, MC keys are %d", len(dppk), MCKeySize)
	}
	if len(dppkID) != KeyIDSize {
		return nil, fmt.Errorf("mikey: DPPK-ID is %d octets, want %d", len(dppkID), KeyIDSize)
	}
	s := []byte{kdfFCPayloadProtection}
	s = appendParam(s, dppkID)
	m := hmac.New(sha256.New, dppk)
	_, _ = m.Write(s)
	out := m.Sum(nil)
	return out[len(out)-MCKeySize:], nil
}

// protectKeyParameters wraps the Key Parameters payload in an MCData
// Protected Payload (Table 8.5.4.1-1) under key with DPPK-ID = csbID:
// Message Type, Date and Time (TS 24.282 15.2.8 coding), Payload ID 0
// and Payload sequence number 0 (E.6.1), Payload algorithm
// DP_AES_128_GCM, IV, DPPK-ID, then the ciphertext as a Payload
// TLV-E. The associated data is every header field (8.5.4.2).
func protectKeyParameters(p *KeyParameters, key []byte, csbID uint32, now time.Time, rng io.Reader) ([]byte, error) {
	content, err := p.encode()
	if err != nil {
		return nil, err
	}
	plain := []byte{keyParametersIEI}
	plain = binary.BigEndian.AppendUint16(plain, uint16(len(content)))
	plain = append(plain, content...)
	id := binary.BigEndian.AppendUint32(nil, csbID)
	ck, err := dpck(key, id)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(ck)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ts, err := encodeTime5(now)
	if err != nil {
		return nil, fmt.Errorf("mikey: protected payload date and time: %w", err)
	}
	if now.IsZero() {
		return nil, errors.New("mikey: protected payload needs the creation time (Table 8.5.4.1-1)")
	}
	hdr := make([]byte, 0, ppHeaderLen)
	hdr = append(hdr, ppMessageType)
	hdr = append(hdr, ts...)
	hdr = append(hdr, 0, 0, 0, 0) // Payload ID = 0 (E.6.1)
	hdr = append(hdr, 0)          // Payload sequence number = 0 (E.6.1)
	hdr = append(hdr, ppAlgorithmAES128GCM)
	iv := make([]byte, ppIVLen)
	if _, err := io.ReadFull(rng, iv); err != nil {
		return nil, fmt.Errorf("mikey: protected payload IV: %w", err)
	}
	hdr = append(hdr, iv...)
	hdr = append(hdr, id...)
	// AEAD_AES_128_GCM (RFC 5116) takes a 12-octet nonce; the 16-octet
	// IV of Table 8.5.4.2-1 is carried whole and the nonce is its
	// first 12 octets, the AES-GCM standard nonce length.
	ct := aead.Seal(nil, iv[:12], plain, hdr)
	if len(ct) > 0xffff {
		return nil, errors.New("mikey: protected key parameters exceed a two-octet length")
	}
	out := append([]byte(nil), hdr...)
	out = append(out, ppPayloadIEI)
	out = binary.BigEndian.AppendUint16(out, uint16(len(ct)))
	out = append(out, ct...)
	return out, nil
}

// unprotectKeyParameters reverses protectKeyParameters. It fails when
// the DPPK-ID differs from csbID (E.6.1), the algorithm is not
// DP_AES_128_GCM, or authentication fails.
func unprotectKeyParameters(wire, key []byte, csbID uint32) (*KeyParameters, time.Time, error) {
	if len(wire) < ppHeaderLen+3 {
		return nil, time.Time{}, errors.New("mikey: protected key parameters shorter than the Table 8.5.4.1-1 header")
	}
	hdr := wire[:ppHeaderLen]
	if hdr[0]&0x40 == 0 || hdr[0]&0x3f != 0 {
		return nil, time.Time{}, fmt.Errorf("mikey: protected key parameters message type %02X: bit 7 'protected' must be set with a zero message identity (8.5.1)", hdr[0])
	}
	created := decodeTime5(hdr[1:6])
	// hdr[6:11] are Payload ID and Payload sequence number: set to 0
	// by the sender and ignored by the receiver (E.6.1).
	if hdr[11] != ppAlgorithmAES128GCM {
		return nil, time.Time{}, fmt.Errorf("mikey: protected key parameters algorithm %d is not DP_AES_128_GCM", hdr[11])
	}
	iv := hdr[12 : 12+ppIVLen]
	id := hdr[12+ppIVLen : ppHeaderLen]
	if binary.BigEndian.Uint32(id) != csbID {
		return nil, time.Time{}, fmt.Errorf("mikey: protected key parameters DPPK-ID %08x is not the CSB-ID %08x (E.6.1)", binary.BigEndian.Uint32(id), csbID)
	}
	r := &reader{b: wire[ppHeaderLen:]}
	iei, err := r.u8()
	if err != nil || iei != ppPayloadIEI {
		return nil, time.Time{}, fmt.Errorf("mikey: protected key parameters carry no Payload TLV-E (IEI %02X)", ppPayloadIEI)
	}
	l, err := r.u16()
	if err != nil {
		return nil, time.Time{}, errors.New("mikey: protected key parameters Payload without length")
	}
	ct, err := r.bytes(int(l))
	if err != nil {
		return nil, time.Time{}, errors.New("mikey: protected key parameters Payload truncated")
	}
	ck, err := dpck(key, id)
	if err != nil {
		return nil, time.Time{}, err
	}
	block, err := aes.NewCipher(ck)
	if err != nil {
		return nil, time.Time{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, time.Time{}, err
	}
	plain, err := aead.Open(nil, iv[:12], ct, hdr)
	if err != nil {
		return nil, time.Time{}, errors.New("mikey: associated parameters do not decrypt under the transported key; the key is rejected (TS 33.180 5.2.4)")
	}
	pr := &reader{b: plain}
	kp, err := pr.u8()
	if err != nil || kp != keyParametersIEI {
		return nil, time.Time{}, fmt.Errorf("mikey: decrypted payload is not a Key Parameters IE (IEI %02X)", keyParametersIEI)
	}
	cl, err := pr.u16()
	if err != nil {
		return nil, time.Time{}, errors.New("mikey: Key Parameters IE without length")
	}
	content, err := pr.bytes(int(cl))
	if err != nil {
		return nil, time.Time{}, errors.New("mikey: Key Parameters IE truncated")
	}
	p, err := decodeKeyParameters(content)
	if err != nil {
		return nil, time.Time{}, err
	}
	return p, created, nil
}

// KeyParametersExtension renders p as the '3GPP key parameters'
// General Extension payload (E.6.1) for a key with the given CSB-ID.
func KeyParametersExtension(p *KeyParameters, key []byte, csbID uint32, now time.Time, rng io.Reader) (GeneralExtension, error) {
	if p == nil {
		return GeneralExtension{}, errors.New("mikey: nil key parameters")
	}
	data, err := protectKeyParameters(p, key, csbID, now, rng)
	if err != nil {
		return GeneralExtension{}, err
	}
	return GeneralExtension{Type: genExtKeyParameters, Data: data}, nil
}
