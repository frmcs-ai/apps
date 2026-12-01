// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/sakke"
)

// This file implements the MIKEY-SAKKE I_MESSAGE (IETF RFC 6509 §2.1,
// Figure 1) as profiled for mission-critical services by 3GPP TS 33.180
// Annex E:
//
//	I_MESSAGE = HDR, T, RAND, IDRi, IDRr, IDRkmsi, IDRkmsr, {SP},
//	            [General Extensions], SAKKE, SIGN
//
// Payload encodings follow RFC 3830 §6 (HDR, T, SP, RAND, General
// Extension, SIGN), RFC 6043 §6.1.1 (GENERIC-ID map) and §6.6 (IDR),
// and RFC 6509 §4 (SAKKE payload, ECCSI S type, KMS ID roles). Every
// constant below cites the table it comes from. Nothing is defaulted
// on the wire: a message that omits a mandatory payload, uses an
// unsupported value or fails its signature is rejected.

// Payload type codes ("next payload" values).
const (
	npLast   = 0  // RFC 3830 Table 6.1.b
	npSIGN   = 4  // RFC 3830 Table 6.1.b
	npT      = 5  // RFC 3830 Table 6.1.b
	npID     = 6  // RFC 3830 Table 6.1.b (ID; not used by MIKEY-SAKKE, which uses IDR)
	npSP     = 10 // RFC 3830 Table 6.1.b
	npRAND   = 11 // RFC 3830 Table 6.1.b
	npIDR    = 14 // RFC 6043 Table 6.2
	npGenExt = 21 // RFC 3830 Table 6.1.b
	npSAKKE  = 26 // RFC 6509 Table 2
)

// Common header values.
const (
	mikeyVersion      = 1  // RFC 3830 §6.1
	dataTypeSAKKE     = 26 // RFC 6509 Table 1
	prfFuncHMACSHA256 = 1  // RFC 6043 Table 6.3; TS 33.180 E.1.2 (the only mandatory PRF)
	csIDMapEmpty      = 1  // TS 33.180 E.1.2: CS# = 0 ⇒ map type 1 (empty map), info length 0
	csIDMapGenericID  = 2  // RFC 6043 Table 6.4; TS 33.180 E.1.2 for CS# > 0
	tsTypeNTPUTC      = 0  // RFC 3830 Table 6.6; TS 33.180 E.1.2
	protTypeSRTP      = 0  // RFC 3830 Table 6.10
)

// IDRole is the ID Role of an IDR payload (RFC 6043 Table 6.11,
// RFC 6509 Table 7, TS 33.180 E.7).
type IDRole uint8

const (
	RoleInitiator         IDRole = 1 // IDRi  (RFC 6043)
	RoleResponder         IDRole = 2 // IDRr  (RFC 6043)
	RoleKMS               IDRole = 3 // IDRkms (RFC 6043)
	RolePSK               IDRole = 4 // RFC 6043
	RoleApp               IDRole = 5 // RFC 6043
	RoleKMSInitiator      IDRole = 6 // IDRkmsi (RFC 6509 Table 7)
	RoleKMSResponder      IDRole = 7 // IDRkmsr (RFC 6509 Table 7)
	RoleHashedInitiator   IDRole = 8 // IDRuidi (TS 33.180 E.7)
	RoleHashedResponder   IDRole = 9 // IDRuidr (TS 33.180 E.7)
	idTypeURI             uint8  = 1 // RFC 3830 Table 6.7.a
	sakkeParamSet1        uint8  = 1 // RFC 6509 Table 4
	idScheme3GPPHashedUID uint8  = 2 // TS 33.180 E.1.2 ('3GPP MCX hashed UID', IANA value 2)
	sTypeECCSI            uint8  = 2 // RFC 6509 Table 6
	genExtSAKKEToSelf     uint8  = 6 // TS 33.180 E.5 (IANA value 6)
	genExtKeyParameters   uint8  = 7 // TS 33.180 E.6.1 (IANA value 7)
)

// MC key sizes: "The GMK, PCK, CSK and MuSiK shall be 16 octets in
// length" (TS 33.180 E.1.1). RAND is at least 16 octets (RFC 3830
// §6.11) — the package's RANDMinSize.
const MCKeySize = TrafficKeySize

// SAKKE Parameter Set 1 (RFC 6509 Appendix A: n = 128, p a 1024-bit
// prime ⇒ L = 128): a point is 2L+1 octets and the Encapsulated Data
// R || H is 2L + n/8 + 1 octets (RFC 6508 §4).
const (
	sakkePointSize        = 2*128 + 1
	sakkeHintSize         = 128 / 8
	sakkeEncapsulatedSize = sakkePointSize + sakkeHintSize
)

// ECCSI over P-256: N = 32, signature r || s || PVT = 4N+1 octets
// (RFC 6507 §3.3). NOTE: TS 33.180 E.1.2 says the SIGN 'Signature
// length' field "shall be 32"; an ECCSI signature cannot be 32 octets
// and the MIKEY parser needs the true length to delimit the payload
// (RFC 3830 §6.5), so this implementation carries the RFC 6507 length
// and documents the discrepancy rather than emitting an unparseable
// message.
const eccsiSignatureSize = 4*32 + 1

// Identity is an IDR payload (RFC 6043 §6.6).
type Identity struct {
	Role IDRole
	Type uint8 // RFC 3830 Table 6.7.a; URI (1) for MC service IDs and KMS URIs
	Data []byte
}

// URIIdentity builds a URI-typed IDR.
func URIIdentity(role IDRole, uri string) Identity {
	return Identity{Role: role, Type: idTypeURI, Data: []byte(uri)}
}

// PolicyParam is one Type/Length/Value of an SP payload's policy
// parameters (RFC 3830 §6.10).
type PolicyParam struct {
	Type  uint8
	Value []byte
}

// SecurityPolicy is an SP payload (RFC 3830 §6.10).
type SecurityPolicy struct {
	PolicyNo uint8
	ProtType uint8
	Params   []PolicyParam
}

// CryptoSession is one GENERIC-ID block of the CS ID map info
// (RFC 6043 §6.1.1).
type CryptoSession struct {
	CSID        uint8
	ProtType    uint8
	SFlag       bool // Session Data carries ROC and SEQ
	PolicyNos   []uint8
	SessionData []byte
	SPI         []byte // MKI for the crypto session
}

// SAKKEPayload is the SAKKE payload of RFC 6509 §4.2. Data is the
// RFC 6508 Encapsulated Data R || H.
type SAKKEPayload struct {
	Params   uint8
	IDScheme uint8
	Data     []byte
}

// GeneralExtension is an RFC 3830 §6.15 general extension payload
// other than SAKKE-to-self, kept verbatim (it is inside the signed
// envelope, so integrity is preserved even when the type is not
// interpreted here).
type GeneralExtension struct {
	Type uint8
	Data []byte
}

// Message is a decoded MIKEY-SAKKE I_MESSAGE.
type Message struct {
	// CSBID is the K-ID (PCK/CSK/MuSiK) or UK-ID (GMK) of the
	// transported key (TS 33.180 E.2.1, E.3.1, E.4.1).
	CSBID uint32
	// CryptoSessions is the GENERIC-ID map; empty means CS# = 0 and
	// the Annex E default security profile applies.
	CryptoSessions []CryptoSession
	// Timestamp is the 64-bit NTP-UTC value of the T payload.
	Timestamp uint64
	RAND      []byte
	// The four identity payloads TS 33.180 E.1.2 requires.
	IDRi, IDRr, IDRkmsi, IDRkmsr Identity
	Policies                     []SecurityPolicy
	Extensions                   []GeneralExtension
	SAKKE                        SAKKEPayload
	SAKKEToSelf                  *SAKKEPayload
	// Signature is the raw ECCSI signature (r || s || PVT).
	Signature []byte
}

// Time converts the NTP-UTC timestamp.
func (m *Message) Time() time.Time { return NTPTimestampTime(m.Timestamp) }

// ── encoding ────────────────────────────────────────────────────────────

// Encode renders the message without its signature. The SIGN payload
// header (S type, signature length) is appended so that the returned
// bytes are exactly what the ECCSI signature covers (RFC 3830 §5.2;
// TS 33.180 E.1.2).
func (m *Message) encodeForSigning() ([]byte, error) {
	if err := m.validateForEncode(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer

	// HDR (RFC 3830 §6.1 with RFC 6509 §4.1 / RFC 6043 §6.1 additions).
	buf.WriteByte(mikeyVersion)
	buf.WriteByte(dataTypeSAKKE)
	buf.WriteByte(npT)
	buf.WriteByte(prfFuncHMACSHA256) // V = 0 (RFC 6509 §4.1), PRF func = 1
	binary.Write(&buf, binary.BigEndian, m.CSBID)
	buf.WriteByte(uint8(len(m.CryptoSessions)))
	if len(m.CryptoSessions) == 0 {
		buf.WriteByte(csIDMapEmpty)
	} else {
		buf.WriteByte(csIDMapGenericID)
		for _, cs := range m.CryptoSessions {
			buf.WriteByte(cs.CSID)
			buf.WriteByte(cs.ProtType)
			sp := uint8(len(cs.PolicyNos))
			if cs.SFlag {
				sp |= 0x80
			}
			buf.WriteByte(sp)
			buf.Write(cs.PolicyNos)
			binary.Write(&buf, binary.BigEndian, uint16(len(cs.SessionData)))
			buf.Write(cs.SessionData)
			buf.WriteByte(uint8(len(cs.SPI)))
			buf.Write(cs.SPI)
		}
	}

	// T (RFC 3830 §6.6): NTP-UTC.
	buf.WriteByte(npRAND)
	buf.WriteByte(tsTypeNTPUTC)
	binary.Write(&buf, binary.BigEndian, m.Timestamp)

	// RAND (RFC 3830 §6.11).
	buf.WriteByte(npIDR)
	buf.WriteByte(uint8(len(m.RAND)))
	buf.Write(m.RAND)

	// IDRi, IDRr, IDRkmsi, IDRkmsr (RFC 6043 §6.6, RFC 6509 §4.4).
	ids := []Identity{m.IDRi, m.IDRr, m.IDRkmsi, m.IDRkmsr}
	for i, id := range ids {
		next := uint8(npIDR)
		if i == len(ids)-1 {
			next = m.nextAfterIdentities()
		}
		buf.WriteByte(next)
		buf.WriteByte(uint8(id.Role))
		buf.WriteByte(id.Type)
		binary.Write(&buf, binary.BigEndian, uint16(len(id.Data)))
		buf.Write(id.Data)
	}

	// SP payloads (RFC 3830 §6.10).
	for i, p := range m.Policies {
		next := uint8(npSP)
		if i == len(m.Policies)-1 {
			next = m.nextAfterPolicies()
		}
		params := encodePolicyParams(p.Params)
		buf.WriteByte(next)
		buf.WriteByte(p.PolicyNo)
		buf.WriteByte(p.ProtType)
		binary.Write(&buf, binary.BigEndian, uint16(len(params)))
		buf.Write(params)
	}

	// General extensions (RFC 3830 §6.15): SAKKE-to-self (TS 33.180
	// E.5) first, then the others verbatim.
	exts := m.allExtensions()
	for i, e := range exts {
		next := uint8(npGenExt)
		if i == len(exts)-1 {
			next = npSAKKE
		}
		buf.WriteByte(next)
		buf.WriteByte(e.Type)
		binary.Write(&buf, binary.BigEndian, uint16(len(e.Data)))
		buf.Write(e.Data)
	}

	// SAKKE (RFC 6509 §4.2) — the last payload before SIGN.
	buf.WriteByte(npSIGN)
	buf.WriteByte(m.SAKKE.Params)
	buf.WriteByte(m.SAKKE.IDScheme)
	binary.Write(&buf, binary.BigEndian, uint16(len(m.SAKKE.Data)))
	buf.Write(m.SAKKE.Data)

	// SIGN header (RFC 3830 §6.5): S type (4 bits) | length (12 bits).
	buf.WriteByte(sTypeECCSI<<4 | uint8(eccsiSignatureSize>>8)&0x0f)
	buf.WriteByte(uint8(eccsiSignatureSize))
	return buf.Bytes(), nil
}

func (m *Message) nextAfterIdentities() uint8 {
	switch {
	case len(m.Policies) > 0:
		return npSP
	case len(m.allExtensions()) > 0:
		return npGenExt
	}
	return npSAKKE
}

func (m *Message) nextAfterPolicies() uint8 {
	if len(m.allExtensions()) > 0 {
		return npGenExt
	}
	return npSAKKE
}

// allExtensions returns the general extension payloads in wire order:
// SAKKE-to-self (E.5) encoded as a full SAKKE payload whose own next
// payload octet is zero, then the opaque extensions.
func (m *Message) allExtensions() []GeneralExtension {
	var out []GeneralExtension
	if m.SAKKEToSelf != nil {
		d := make([]byte, 0, 5+len(m.SAKKEToSelf.Data))
		d = append(d, npLast, m.SAKKEToSelf.Params, m.SAKKEToSelf.IDScheme,
			byte(len(m.SAKKEToSelf.Data)>>8), byte(len(m.SAKKEToSelf.Data)))
		d = append(d, m.SAKKEToSelf.Data...)
		out = append(out, GeneralExtension{Type: genExtSAKKEToSelf, Data: d})
	}
	return append(out, m.Extensions...)
}

func encodePolicyParams(params []PolicyParam) []byte {
	var b []byte
	for _, p := range params {
		b = append(b, p.Type, uint8(len(p.Value)))
		b = append(b, p.Value...)
	}
	return b
}

// validateForEncode enforces the TS 33.180 E.1.2 mandatory payload set
// and field sizes before anything is put on the wire.
func (m *Message) validateForEncode() error {
	if len(m.CryptoSessions) > 255 {
		return errors.New("mikey: more than 255 crypto sessions")
	}
	for _, cs := range m.CryptoSessions {
		if len(cs.PolicyNos) > 127 || len(cs.SessionData) > 0xffff || len(cs.SPI) > 255 {
			return fmt.Errorf("mikey: crypto session %d field exceeds its length field", cs.CSID)
		}
	}
	if len(m.RAND) < RANDMinSize || len(m.RAND) > 255 {
		return fmt.Errorf("mikey: RAND must be %d..255 octets (RFC 3830 §6.11), got %d", RANDMinSize, len(m.RAND))
	}
	for _, id := range []struct {
		name string
		id   Identity
		want []IDRole
	}{
		{"IDRi", m.IDRi, []IDRole{RoleInitiator, RoleHashedInitiator}},
		{"IDRr", m.IDRr, []IDRole{RoleResponder, RoleHashedResponder}},
		{"IDRkmsi", m.IDRkmsi, []IDRole{RoleKMSInitiator}},
		{"IDRkmsr", m.IDRkmsr, []IDRole{RoleKMSResponder}},
	} {
		if !roleIn(id.id.Role, id.want) {
			return fmt.Errorf("mikey: %s has ID role %d (TS 33.180 E.1.2 / E.7)", id.name, id.id.Role)
		}
		if len(id.id.Data) == 0 || len(id.id.Data) > 0xffff {
			return fmt.Errorf("mikey: %s ID data length %d", id.name, len(id.id.Data))
		}
	}
	for _, p := range m.Policies {
		if len(encodePolicyParams(p.Params)) > 0xffff {
			return errors.New("mikey: SP policy parameters exceed 65535 octets")
		}
		for _, pp := range p.Params {
			if len(pp.Value) > 255 {
				return errors.New("mikey: SP policy parameter value exceeds 255 octets")
			}
		}
	}
	for _, e := range m.Extensions {
		if e.Type == genExtSAKKEToSelf {
			return errors.New("mikey: SAKKE-to-self must be set via SAKKEToSelf, not Extensions")
		}
		if len(e.Data) > 0xffff {
			return errors.New("mikey: general extension data exceeds 65535 octets")
		}
	}
	if err := validateSAKKEPayload(m.SAKKE); err != nil {
		return err
	}
	if m.SAKKEToSelf != nil {
		if err := validateSAKKEPayload(*m.SAKKEToSelf); err != nil {
			return fmt.Errorf("SAKKE-to-self: %w", err)
		}
	}
	return nil
}

func validateSAKKEPayload(p SAKKEPayload) error {
	if p.Params != sakkeParamSet1 {
		return fmt.Errorf("mikey: SAKKE params %d, only Parameter Set 1 is defined (RFC 6509 Table 4)", p.Params)
	}
	if p.IDScheme != idScheme3GPPHashedUID {
		return fmt.Errorf("mikey: SAKKE ID scheme %d, MC requires '3GPP MCX hashed UID' = 2 (TS 33.180 E.1.2)", p.IDScheme)
	}
	if len(p.Data) != sakkeEncapsulatedSize {
		return fmt.Errorf("mikey: SAKKE data is %d octets, Parameter Set 1 Encapsulated Data is %d (RFC 6508 §4)", len(p.Data), sakkeEncapsulatedSize)
	}
	return nil
}

func roleIn(r IDRole, set []IDRole) bool {
	for _, s := range set {
		if r == s {
			return true
		}
	}
	return false
}

// Sign encodes the message and signs it with the initiator's ECCSI
// key pair (RFC 6507 §5.2.1) under the initiator KMS's KPAK. The
// signature covers the whole message including the S type and length
// fields of the SIGN payload (RFC 3830 §5.2; TS 33.180 E.1.2). rng
// defaults to crypto/rand.
func (m *Message) Sign(signer *eccsi.UserKeyPair, kpak eccsi.Point, rng io.Reader) ([]byte, error) {
	if signer == nil {
		return nil, errors.New("mikey: nil ECCSI signer")
	}
	body, err := m.encodeForSigning()
	if err != nil {
		return nil, err
	}
	sig, err := eccsi.Sign(signer, kpak, body, rng)
	if err != nil {
		return nil, fmt.Errorf("mikey: ECCSI sign: %w", err)
	}
	m.Signature = encodeECCSISignature(sig)
	return append(body, m.Signature...), nil
}

// encodeECCSISignature renders r || s || PVT per RFC 6507 §3.3.
func encodeECCSISignature(sig eccsi.Signature) []byte {
	out := make([]byte, 0, eccsiSignatureSize)
	var r, s [32]byte
	sig.R.FillBytes(r[:])
	sig.S.FillBytes(s[:])
	out = append(out, r[:]...)
	out = append(out, s[:]...)
	return append(out, sig.PVT.Bytes()...)
}

func decodeECCSISignature(b []byte) (eccsi.Signature, error) {
	if len(b) != eccsiSignatureSize {
		return eccsi.Signature{}, fmt.Errorf("mikey: ECCSI signature is %d octets, want %d (RFC 6507 §3.3)", len(b), eccsiSignatureSize)
	}
	pvt, err := eccsi.ParsePoint(b[64:])
	if err != nil {
		return eccsi.Signature{}, fmt.Errorf("mikey: ECCSI PVT: %w", err)
	}
	return eccsi.Signature{
		R:   new(big.Int).SetBytes(b[:32]),
		S:   new(big.Int).SetBytes(b[32:64]),
		PVT: pvt,
	}, nil
}

// ── decoding ────────────────────────────────────────────────────────────

// Parse decodes a MIKEY-SAKKE I_MESSAGE. It does not verify the
// signature; see Verify and Receiver. Structural violations of
// RFC 3830/6043/6509 or of the TS 33.180 E.1.2 profile are errors.
func Parse(wire []byte) (*Message, error) {
	m := &Message{}
	r := &reader{b: wire}

	// HDR
	version, _ := r.u8()
	dataType, _ := r.u8()
	next, _ := r.u8()
	vprf, _ := r.u8()
	csbID, _ := r.u32()
	numCS, _ := r.u8()
	mapType, err := r.u8()
	if err != nil {
		return nil, errors.New("mikey: truncated common header (RFC 3830 §6.1)")
	}
	if version != mikeyVersion {
		return nil, fmt.Errorf("mikey: version %d, want %d (RFC 3830 §6.1)", version, mikeyVersion)
	}
	if dataType != dataTypeSAKKE {
		return nil, fmt.Errorf("mikey: data type %d is not a MIKEY-SAKKE message (RFC 6509 Table 1: 26)", dataType)
	}
	// V bit: MUST be 0 and ignored by the Responder (RFC 6509 §4.1).
	if prf := vprf & 0x7f; prf != prfFuncHMACSHA256 {
		return nil, fmt.Errorf("mikey: PRF func %d; MC key derivation requires PRF-HMAC-SHA-256 = 1 (TS 33.180 E.1.2, 7.4.1)", prf)
	}
	m.CSBID = csbID
	switch {
	case numCS == 0 && mapType == csIDMapEmpty:
		// CS ID map info has length 0 (TS 33.180 E.1.2).
	case numCS > 0 && mapType == csIDMapGenericID:
		for i := 0; i < int(numCS); i++ {
			cs, err := r.genericID()
			if err != nil {
				return nil, err
			}
			m.CryptoSessions = append(m.CryptoSessions, cs)
		}
	default:
		return nil, fmt.Errorf("mikey: CS# %d with CS ID map type %d (TS 33.180 E.1.2: 0 ⇒ empty map 1, >0 ⇒ GENERIC-ID 2)", numCS, mapType)
	}

	var seen = map[uint8]int{}
	var haveSign bool
	for next != npLast {
		switch next {
		case npT:
			// RFC 3830 §6.6: next payload, TS type, TS value.
			n, _ := r.u8()
			tsType, err := r.u8()
			if err != nil {
				return nil, errors.New("mikey: truncated T payload")
			}
			if tsType != tsTypeNTPUTC {
				return nil, fmt.Errorf("mikey: TS type %d, MC requires NTP-UTC = 0 (TS 33.180 E.1.2)", tsType)
			}
			ts, err := r.u64()
			if err != nil {
				return nil, errors.New("mikey: truncated T payload")
			}
			m.Timestamp = ts
			seen[npT]++
			next = n
		case npRAND:
			n, _ := r.u8()
			l, err := r.u8()
			if err != nil {
				return nil, err
			}
			data, err := r.bytes(int(l))
			if err != nil {
				return nil, errors.New("mikey: truncated RAND payload")
			}
			if l < RANDMinSize {
				return nil, fmt.Errorf("mikey: RAND is %d octets, at least %d required (RFC 3830 §6.11)", l, RANDMinSize)
			}
			m.RAND = data
			seen[npRAND]++
			next = n
		case npIDR:
			n, _ := r.u8()
			role, _ := r.u8()
			typ, _ := r.u8()
			l, err := r.u16()
			if err != nil {
				return nil, err
			}
			data, err := r.bytes(int(l))
			if err != nil {
				return nil, errors.New("mikey: truncated IDR payload")
			}
			id := Identity{Role: IDRole(role), Type: typ, Data: data}
			if err := m.placeIdentity(id); err != nil {
				return nil, err
			}
			next = n
		case npID:
			return nil, errors.New("mikey: ID payload present; MIKEY-SAKKE for MC uses IDR payloads (TS 33.180 E.2.1)")
		case npSP:
			n, _ := r.u8()
			policyNo, _ := r.u8()
			protType, _ := r.u8()
			l, err := r.u16()
			if err != nil {
				return nil, err
			}
			raw, err := r.bytes(int(l))
			if err != nil {
				return nil, errors.New("mikey: truncated SP payload")
			}
			params, err := parsePolicyParams(raw)
			if err != nil {
				return nil, err
			}
			m.Policies = append(m.Policies, SecurityPolicy{PolicyNo: policyNo, ProtType: protType, Params: params})
			next = n
		case npGenExt:
			n, _ := r.u8()
			typ, _ := r.u8()
			l, err := r.u16()
			if err != nil {
				return nil, err
			}
			data, err := r.bytes(int(l))
			if err != nil {
				return nil, errors.New("mikey: truncated general extension payload")
			}
			if typ == genExtSAKKEToSelf {
				if m.SAKKEToSelf != nil {
					return nil, errors.New("mikey: more than one SAKKE-to-self payload (TS 33.180 E.5)")
				}
				p, err := parseSAKKEPayloadBody(data)
				if err != nil {
					return nil, fmt.Errorf("SAKKE-to-self: %w", err)
				}
				m.SAKKEToSelf = &p
			} else {
				m.Extensions = append(m.Extensions, GeneralExtension{Type: typ, Data: data})
			}
			next = n
		case npSAKKE:
			n, _ := r.u8()
			body, err := r.sakkeBody()
			if err != nil {
				return nil, err
			}
			p, err := parseSAKKEPayloadBody(body)
			if err != nil {
				return nil, err
			}
			m.SAKKE = p
			seen[npSAKKE]++
			next = n
		case npSIGN:
			h1, _ := r.u8()
			h2, err := r.u8()
			if err != nil {
				return nil, errors.New("mikey: truncated SIGN payload")
			}
			sType := h1 >> 4
			sigLen := int(h1&0x0f)<<8 | int(h2)
			if sType != sTypeECCSI {
				return nil, fmt.Errorf("mikey: S type %d, MC requires ECCSI = 2 (TS 33.180 E.1.2, RFC 6509 Table 6)", sType)
			}
			sig, err := r.bytes(sigLen)
			if err != nil {
				return nil, errors.New("mikey: truncated signature")
			}
			if len(sig) != eccsiSignatureSize {
				return nil, fmt.Errorf("mikey: signature length %d, ECCSI over P-256 is %d (RFC 6507 §3.3)", sigLen, eccsiSignatureSize)
			}
			m.Signature = sig
			haveSign = true
			next = npLast // SIGN is always the last payload (RFC 3830 §6.5)
		default:
			return nil, fmt.Errorf("mikey: payload type %d is not part of a MIKEY-SAKKE I_MESSAGE", next)
		}
	}
	if r.remaining() != 0 {
		return nil, fmt.Errorf("mikey: %d trailing octets after the SIGN payload", r.remaining())
	}
	if !haveSign {
		return nil, errors.New("mikey: SIGN payload missing (TS 33.180 E.1.2)")
	}
	if seen[npT] != 1 || seen[npRAND] != 1 || seen[npSAKKE] != 1 {
		return nil, fmt.Errorf("mikey: T/RAND/SAKKE must each appear exactly once (T=%d RAND=%d SAKKE=%d)", seen[npT], seen[npRAND], seen[npSAKKE])
	}
	for _, need := range []struct {
		name string
		id   Identity
	}{{"IDRi", m.IDRi}, {"IDRr", m.IDRr}, {"IDRkmsi", m.IDRkmsi}, {"IDRkmsr", m.IDRkmsr}} {
		if need.id.Role == 0 {
			return nil, fmt.Errorf("mikey: %s payload missing (TS 33.180 E.1.2)", need.name)
		}
	}
	return m, nil
}

func (m *Message) placeIdentity(id Identity) error {
	var slot *Identity
	var name string
	switch id.Role {
	case RoleInitiator, RoleHashedInitiator:
		slot, name = &m.IDRi, "IDRi"
	case RoleResponder, RoleHashedResponder:
		slot, name = &m.IDRr, "IDRr"
	case RoleKMSInitiator:
		slot, name = &m.IDRkmsi, "IDRkmsi"
	case RoleKMSResponder:
		slot, name = &m.IDRkmsr, "IDRkmsr"
	default:
		return fmt.Errorf("mikey: IDR role %d has no place in an MC I_MESSAGE (TS 33.180 E.1.2, E.7)", id.Role)
	}
	if slot.Role != 0 {
		return fmt.Errorf("mikey: duplicate %s payload", name)
	}
	if len(id.Data) == 0 {
		return fmt.Errorf("mikey: empty %s", name)
	}
	*slot = id
	return nil
}

func parsePolicyParams(raw []byte) ([]PolicyParam, error) {
	var out []PolicyParam
	for len(raw) > 0 {
		if len(raw) < 2 {
			return nil, errors.New("mikey: truncated SP policy parameter")
		}
		t, l := raw[0], int(raw[1])
		if len(raw) < 2+l {
			return nil, errors.New("mikey: truncated SP policy parameter value")
		}
		out = append(out, PolicyParam{Type: t, Value: append([]byte(nil), raw[2:2+l]...)})
		raw = raw[2+l:]
	}
	return out, nil
}

// parseSAKKEPayloadBody parses "params, ID scheme, length, data" —
// the SAKKE payload minus its next-payload octet (RFC 6509 §4.2).
func parseSAKKEPayloadBody(b []byte) (SAKKEPayload, error) {
	if len(b) < 4 {
		return SAKKEPayload{}, errors.New("mikey: truncated SAKKE payload")
	}
	// For SAKKE-to-self the body starts with the inner next-payload
	// octet (TS 33.180 E.5); callers pass either form: detect by the
	// extra leading octet when the declared length does not fit.
	p := SAKKEPayload{Params: b[0], IDScheme: b[1]}
	l := int(binary.BigEndian.Uint16(b[2:4]))
	rest := b[4:]
	if len(rest) != l && len(b) >= 5 {
		// try the E.5 form: next(ignored), params, scheme, len, data
		p = SAKKEPayload{Params: b[1], IDScheme: b[2]}
		l = int(binary.BigEndian.Uint16(b[3:5]))
		rest = b[5:]
	}
	if len(rest) != l {
		return SAKKEPayload{}, fmt.Errorf("mikey: SAKKE data length %d does not match payload (%d octets)", l, len(rest))
	}
	p.Data = append([]byte(nil), rest...)
	if err := validateSAKKEPayload(p); err != nil {
		return SAKKEPayload{}, err
	}
	return p, nil
}

type reader struct {
	b   []byte
	off int
}

func (r *reader) remaining() int { return len(r.b) - r.off }
func (r *reader) u8() (uint8, error) {
	if r.off+1 > len(r.b) {
		return 0, io.ErrUnexpectedEOF
	}
	v := r.b[r.off]
	r.off++
	return v, nil
}
func (r *reader) u16() (uint16, error) {
	if r.off+2 > len(r.b) {
		return 0, io.ErrUnexpectedEOF
	}
	v := binary.BigEndian.Uint16(r.b[r.off:])
	r.off += 2
	return v, nil
}
func (r *reader) u32() (uint32, error) {
	if r.off+4 > len(r.b) {
		return 0, io.ErrUnexpectedEOF
	}
	v := binary.BigEndian.Uint32(r.b[r.off:])
	r.off += 4
	return v, nil
}
func (r *reader) u64() (uint64, error) {
	if r.off+8 > len(r.b) {
		return 0, io.ErrUnexpectedEOF
	}
	v := binary.BigEndian.Uint64(r.b[r.off:])
	r.off += 8
	return v, nil
}
func (r *reader) bytes(n int) ([]byte, error) {
	if r.off+n > len(r.b) {
		return nil, io.ErrUnexpectedEOF
	}
	v := append([]byte(nil), r.b[r.off:r.off+n]...)
	r.off += n
	return v, nil
}

// sakkeBody reads "params, scheme, len, data" (the next-payload octet
// having been consumed by the caller) and returns those bytes.
func (r *reader) sakkeBody() ([]byte, error) {
	start := r.off
	if _, err := r.u8(); err != nil {
		return nil, errors.New("mikey: truncated SAKKE payload")
	}
	if _, err := r.u8(); err != nil {
		return nil, errors.New("mikey: truncated SAKKE payload")
	}
	l, err := r.u16()
	if err != nil {
		return nil, errors.New("mikey: truncated SAKKE payload")
	}
	if _, err := r.bytes(int(l)); err != nil {
		return nil, errors.New("mikey: truncated SAKKE data")
	}
	return r.b[start:r.off], nil
}

func (r *reader) genericID() (CryptoSession, error) {
	var cs CryptoSession
	var err error
	if cs.CSID, err = r.u8(); err != nil {
		return cs, errors.New("mikey: truncated GENERIC-ID map (RFC 6043 §6.1.1)")
	}
	if cs.ProtType, err = r.u8(); err != nil {
		return cs, errors.New("mikey: truncated GENERIC-ID map")
	}
	sp, err := r.u8()
	if err != nil {
		return cs, errors.New("mikey: truncated GENERIC-ID map")
	}
	cs.SFlag = sp&0x80 != 0
	if cs.PolicyNos, err = r.bytes(int(sp & 0x7f)); err != nil {
		return cs, errors.New("mikey: truncated GENERIC-ID policy list")
	}
	l, err := r.u16()
	if err != nil {
		return cs, errors.New("mikey: truncated GENERIC-ID session data length")
	}
	if cs.SessionData, err = r.bytes(int(l)); err != nil {
		return cs, errors.New("mikey: truncated GENERIC-ID session data")
	}
	sl, err := r.u8()
	if err != nil {
		return cs, errors.New("mikey: truncated GENERIC-ID SPI length")
	}
	if cs.SPI, err = r.bytes(int(sl)); err != nil {
		return cs, errors.New("mikey: truncated GENERIC-ID SPI")
	}
	return cs, nil
}

// signedPortion returns the bytes an ECCSI signature covers: the whole
// wire message up to and including the SIGN payload's S type and
// length fields (RFC 3830 §5.2; TS 33.180 E.1.2).
func signedPortion(wire []byte) []byte {
	return wire[:len(wire)-eccsiSignatureSize]
}

// Verify parses wire and checks its ECCSI signature against the
// initiator's UID under the initiator KMS's KPAK (RFC 6507 §5.2.2).
func Verify(wire []byte, initiatorUID []byte, kpak eccsi.Point) (*Message, error) {
	m, err := Parse(wire)
	if err != nil {
		return nil, err
	}
	sig, err := decodeECCSISignature(m.Signature)
	if err != nil {
		return nil, err
	}
	if err := eccsi.Verify(initiatorUID, kpak, signedPortion(wire), sig); err != nil {
		return nil, fmt.Errorf("mikey: I_MESSAGE authentication failed (TS 24.379 reason 136): %w", err)
	}
	return m, nil
}

// ── security profiles (TS 33.180 Annex E) ────────────────────────────────

// SRTP policy parameter types (RFC 3830 Table 6.10.1.a; types 13, 18,
// 19 and 20 as used by TS 33.180 Tables E.2.2-1/E.3.2-1/E.4.2-1, the
// AEAD types coming from RFC 7714 §14).
const (
	spEncAlg        uint8 = 0
	spEncKeyLen     uint8 = 1
	spAuthAlg       uint8 = 2
	spSaltLen       uint8 = 4
	spPRF           uint8 = 5
	spKeyDerivRate  uint8 = 6
	spROCTxRate     uint8 = 13
	spSRTPAuthTag   uint8 = 18
	spSRTCPAuthTag  uint8 = 19
	spAEADAuthTag   uint8 = 20
	spValueAESGCM   uint8 = 6 // TS 33.180 Table E.2.2-1 (RFC 7714 §14)
	spValueRCCm3    uint8 = 4 // TS 33.180 Table E.2.2-1 (RFC 4771 mode 3)
	spValueAESCMPRF uint8 = 0
)

// defaultProfile lists the Type→Value pairs of the Annex E default
// SRTP profiles. A provided SP payload must not contradict them:
// this implementation supports exactly the mandatory-to-support
// profile, so a policy asking for anything else is refused.
func defaultProfile(p Purpose) map[uint8]uint8 {
	base := map[uint8]uint8{
		spEncAlg: spValueAESGCM, spEncKeyLen: 16, spSaltLen: 12,
		spPRF: spValueAESCMPRF, spKeyDerivRate: 0, spAEADAuthTag: 16,
	}
	if p == PurposeGMK { // Table E.2.2-1 adds the ROC-carrying settings
		base[spAuthAlg] = spValueRCCm3
		base[spROCTxRate] = 1
		base[spSRTPAuthTag] = 4
		base[spSRTCPAuthTag] = 0
	}
	return base
}

// ValidatePolicies checks any SP payloads and GENERIC-ID sessions of
// the message against the Annex E profile for the key's purpose:
// every referenced policy must exist, be SRTP, and carry only values
// of the mandatory profile (E.2.2 / E.3.2 / E.4.2). CS-IDs must be the
// ones Table E.1.3-1 assigns to the purpose.
func (m *Message) ValidatePolicies(p Purpose) error {
	byNo := map[uint8]SecurityPolicy{}
	for _, sp := range m.Policies {
		if sp.ProtType != protTypeSRTP {
			return fmt.Errorf("mikey: SP %d Prot type %d, MC media security is SRTP = 0 (TS 33.180 E.2.2)", sp.PolicyNo, sp.ProtType)
		}
		if _, dup := byNo[sp.PolicyNo]; dup {
			return fmt.Errorf("mikey: duplicate SP policy number %d", sp.PolicyNo)
		}
		want := defaultProfile(p)
		for _, pp := range sp.Params {
			v, known := want[pp.Type]
			if !known {
				return fmt.Errorf("mikey: SP %d parameter type %d is outside the supported Annex E profile", sp.PolicyNo, pp.Type)
			}
			if len(pp.Value) != 1 || pp.Value[0] != v {
				return fmt.Errorf("mikey: SP %d parameter type %d value %x, the mandatory profile requires %d (TS 33.180 Annex E)", sp.PolicyNo, pp.Type, pp.Value, v)
			}
		}
		byNo[sp.PolicyNo] = sp
	}
	allowed := allowedCSIDs(p)
	for _, cs := range m.CryptoSessions {
		if cs.ProtType != protTypeSRTP {
			return fmt.Errorf("mikey: crypto session %d Prot type %d, want SRTP = 0", cs.CSID, cs.ProtType)
		}
		if !allowed[cs.CSID] {
			return fmt.Errorf("mikey: CS-ID %d is not assigned to %s use (TS 33.180 Table E.1.3-1)", cs.CSID, p)
		}
		if len(cs.PolicyNos) != 1 {
			return fmt.Errorf("mikey: crypto session %d references %d policies, Annex E requires exactly one (#P = 1)", cs.CSID, len(cs.PolicyNos))
		}
		if _, ok := byNo[cs.PolicyNos[0]]; !ok {
			return fmt.Errorf("mikey: crypto session %d references SP %d which is not present", cs.CSID, cs.PolicyNos[0])
		}
	}
	return nil
}

// allowedCSIDs is Table E.1.3-1 by key purpose.
func allowedCSIDs(p Purpose) map[uint8]bool {
	switch p {
	case PurposePCK:
		return map[uint8]bool{0: true, 1: true, 2: true, 3: true}
	case PurposeGMK:
		return map[uint8]bool{4: true, 5: true}
	case PurposeCSK:
		return map[uint8]bool{6: true, 8: true}
	case PurposeMuSiK:
		return map[uint8]bool{7: true, 9: true}
	}
	return map[uint8]bool{}
}

// ── replay cache (RFC 3830 §5.4) ────────────────────────────────────────

// ReplayCache remembers the hashes of successfully authenticated
// messages for the configured clock-skew window so a replayed
// I_MESSAGE is rejected (RFC 3830 §5.4). It is safe for concurrent
// use.
type ReplayCache struct {
	mu     sync.Mutex
	window time.Duration
	seen   map[[32]byte]time.Time
}

// NewReplayCache creates a cache holding entries for window, which
// must equal the receiver's allowed clock skew.
func NewReplayCache(window time.Duration) (*ReplayCache, error) {
	if window <= 0 {
		return nil, errors.New("mikey: replay cache window must be positive")
	}
	return &ReplayCache{window: window, seen: map[[32]byte]time.Time{}}, nil
}

// remember records the message hash; it reports false when the
// message was already present (a replay).
func (c *ReplayCache) remember(wire []byte, now time.Time) bool {
	h := sha256.Sum256(wire)
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, t := range c.seen {
		if now.Sub(t) > c.window {
			delete(c.seen, k)
		}
	}
	if _, dup := c.seen[h]; dup {
		return false
	}
	c.seen[h] = now
	return true
}

// ── KMS parameters ──────────────────────────────────────────────────────

// KMSParams are the public parameters of a KMS as published in its
// KmsCertificate (TS 33.180 Table D.3.2.2-1): the KMS URI (P2 of the
// UID), the ECCSI KPAK (PubAuthKey), the SAKKE Z (PubEncKey), and the
// key period length/offset (UserKeyPeriod/UserKeyOffset).
type KMSParams struct {
	URI       string
	KPAK      eccsi.Point
	Z         []byte
	KeyPeriod uint32
	KeyOffset uint32
}

func (k KMSParams) validate() error {
	if k.URI == "" {
		return errors.New("mikey: KMS URI is empty")
	}
	if k.KPAK.X == nil || k.KPAK.Y == nil {
		return errors.New("mikey: KMS KPAK is not set")
	}
	if len(k.Z) != sakkePointSize {
		return fmt.Errorf("mikey: KMS SAKKE public key Z is %d octets, Parameter Set 1 points are %d", len(k.Z), sakkePointSize)
	}
	if _, err := KeyPeriodNo(k.KeyPeriod, k.KeyOffset, uint64(k.KeyOffset)); err != nil {
		return err
	}
	return nil
}

// UIDAt computes the UID of identifier under this KMS at NTP time
// ntpSeconds (TS 33.180 F.2.1.1).
func (k KMSParams) UIDAt(identifier string, ntpSeconds uint64) ([UIDSize]byte, error) {
	return UID(identifier, k.URI, k.KeyPeriod, k.KeyOffset, ntpSeconds)
}

// ── sender ──────────────────────────────────────────────────────────────

// Sender builds MIKEY-SAKKE I_MESSAGEs on behalf of an MC entity
// (TS 33.180 clause 5.2.2). Every field is required.
type Sender struct {
	// URI is the initiating entity's MC service ID (IDRi).
	URI string
	// KMS is the initiator's KMS (IDRkmsi) whose KPAK signs and, for
	// SAKKE-to-self, whose Z encrypts.
	KMS KMSParams
	// Signer is the ECCSI key pair the KMS issued for the initiator's
	// UID in the current key period; its Identifier must equal that
	// UID or Build refuses.
	Signer *eccsi.UserKeyPair
	KEM    sakke.KEM
	RNG    io.Reader
	Now    func() time.Time
}

// KeyMaterial is what the initiator keeps after building a message.
type KeyMaterial struct {
	Key       []byte
	KeyID     KeyID  // K-ID (for a GMK: the GMK-ID, not the UK-ID in the CSB ID)
	CSBID     uint32 // what went on the wire
	RAND      []byte
	Timestamp time.Time
}

// Build creates, signs and encodes an I_MESSAGE transporting a fresh
// 16-octet key of the given purpose to receiverURI, encrypted to the
// receiver's UID under receiverKMS (IDRkmsr). For a GMK the CSB ID is
// the receiver's GUK-ID (TS 33.180 E.2.1, 5.2.3); otherwise it is the
// K-ID (E.3.1, E.4.1). toSelf adds a SAKKE-to-self payload (E.5).
// CS# is 0, so the Annex E default profile applies.
func (s *Sender) Build(ctx context.Context, receiverURI string, receiverKMS KMSParams, purpose Purpose, toSelf bool) ([]byte, *Message, KeyMaterial, error) {
	if err := s.validate(); err != nil {
		return nil, nil, KeyMaterial{}, err
	}
	if !purpose.Valid() {
		return nil, nil, KeyMaterial{}, fmt.Errorf("mikey: %s is not a TS 33.180 Table G-1 purpose tag", purpose)
	}
	key := make([]byte, MCKeySize)
	if _, err := io.ReadFull(s.RNG, key); err != nil {
		return nil, nil, KeyMaterial{}, fmt.Errorf("mikey: key randomness: %w", err)
	}
	keyID, err := NewKeyID(purpose, s.RNG)
	if err != nil {
		return nil, nil, KeyMaterial{}, err
	}
	rnd := make([]byte, RANDMinSize)
	if _, err := io.ReadFull(s.RNG, rnd); err != nil {
		return nil, nil, KeyMaterial{}, fmt.Errorf("mikey: RAND randomness: %w", err)
	}
	return s.build(ctx, receiverURI, receiverKMS, key, keyID, rnd, nil, toSelf)
}

// BuildGroup creates, signs and encodes the group key transport
// payload of TS 24.481 clause 7.4.2 / TS 33.180 E.2: an I_MESSAGE
// transporting an EXISTING GMK (the same GMK and RAND go to every
// member of the group, E.2.1) to one member, with the CSB ID set to
// that member's GUK-ID (5.2.3) and the Key Parameters of Annex E.6
// (key type, status, activation time, group IDs, text) encrypted under
// the GMK in the '3GPP key parameters' general extension (5.2.4).
func (s *Sender) BuildGroup(ctx context.Context, receiverURI string, receiverKMS KMSParams, gmk []byte, gmkID KeyID, rnd []byte, params *KeyParameters, toSelf bool) ([]byte, *Message, KeyMaterial, error) {
	if err := s.validate(); err != nil {
		return nil, nil, KeyMaterial{}, err
	}
	if gmkID.Purpose() != PurposeGMK {
		return nil, nil, KeyMaterial{}, fmt.Errorf("mikey: key ID purpose tag is %s, a GMK-ID carries %s (TS 33.180 Annex G)", gmkID.Purpose(), PurposeGMK)
	}
	if err := validateInputs(gmk, gmkID.Bytes(), rnd); err != nil {
		return nil, nil, KeyMaterial{}, err
	}
	if params == nil {
		return nil, nil, KeyMaterial{}, errors.New("mikey: group key transport needs the Key Parameters payload (TS 24.481 7.4.2 item m)")
	}
	if params.KeyType != KeyTypeGMK {
		return nil, nil, KeyMaterial{}, fmt.Errorf("mikey: key parameters name %s, the transported key is a GMK", params.KeyType)
	}
	return s.build(ctx, receiverURI, receiverKMS, gmk, gmkID, rnd, params, toSelf)
}

// build is the common I_MESSAGE construction behind Build and
// BuildGroup.
func (s *Sender) build(ctx context.Context, receiverURI string, receiverKMS KMSParams, key []byte, keyID KeyID, rnd []byte, params *KeyParameters, toSelf bool) ([]byte, *Message, KeyMaterial, error) {
	var km KeyMaterial
	purpose := keyID.Purpose()
	if err := receiverKMS.validate(); err != nil {
		return nil, nil, km, fmt.Errorf("receiver KMS: %w", err)
	}
	if receiverURI == "" {
		return nil, nil, km, errors.New("mikey: receiver URI is empty")
	}
	now := s.Now().UTC()
	ntp := NTPSeconds(now)

	initiatorUID, err := s.KMS.UIDAt(s.URI, ntp)
	if err != nil {
		return nil, nil, km, err
	}
	if !bytes.Equal(s.Signer.Identifier, initiatorUID[:]) {
		return nil, nil, km, errors.New("mikey: signer key pair is not issued for the initiator's UID of the current key period (TS 33.180 F.2.1.1)")
	}
	receiverUID, err := receiverKMS.UIDAt(receiverURI, ntp)
	if err != nil {
		return nil, nil, km, err
	}
	csbID := uint32(keyID)
	if purpose == PurposeGMK {
		guk, err := GUKID(key, keyID.Bytes(), receiverURI)
		if err != nil {
			return nil, nil, km, err
		}
		csbID = binary.BigEndian.Uint32(guk)
	}

	enc, err := s.KEM.Encapsulate(ctx, receiverKMS.Z, receiverUID[:], key)
	if err != nil {
		return nil, nil, km, fmt.Errorf("mikey: SAKKE encapsulate: %w", err)
	}
	m := &Message{
		CSBID:     csbID,
		Timestamp: NTPTimestamp(now),
		RAND:      rnd,
		IDRi:      URIIdentity(RoleInitiator, s.URI),
		IDRr:      URIIdentity(RoleResponder, receiverURI),
		IDRkmsi:   URIIdentity(RoleKMSInitiator, s.KMS.URI),
		IDRkmsr:   URIIdentity(RoleKMSResponder, receiverKMS.URI),
		SAKKE:     SAKKEPayload{Params: sakkeParamSet1, IDScheme: idScheme3GPPHashedUID, Data: encapsulatedData(enc)},
	}
	if toSelf {
		self, err := s.KEM.Encapsulate(ctx, s.KMS.Z, initiatorUID[:], key)
		if err != nil {
			return nil, nil, km, fmt.Errorf("mikey: SAKKE-to-self encapsulate: %w", err)
		}
		m.SAKKEToSelf = &SAKKEPayload{Params: sakkeParamSet1, IDScheme: idScheme3GPPHashedUID, Data: encapsulatedData(self)}
	}
	if params != nil {
		ext, err := KeyParametersExtension(params, key, csbID, now, s.RNG)
		if err != nil {
			return nil, nil, km, err
		}
		m.Extensions = append(m.Extensions, ext)
	}
	wire, err := m.Sign(s.Signer, s.KMS.KPAK, s.RNG)
	if err != nil {
		return nil, nil, km, err
	}
	km = KeyMaterial{Key: key, KeyID: keyID, CSBID: csbID, RAND: rnd, Timestamp: now}
	return wire, m, km, nil
}

func (s *Sender) validate() error {
	if s.URI == "" {
		return errors.New("mikey: sender URI is empty")
	}
	if err := s.KMS.validate(); err != nil {
		return fmt.Errorf("sender KMS: %w", err)
	}
	if s.Signer == nil || s.Signer.SSK == nil {
		return errors.New("mikey: sender has no ECCSI signing key")
	}
	if s.KEM == nil {
		return errors.New("mikey: sender has no SAKKE KEM")
	}
	if s.RNG == nil {
		return errors.New("mikey: sender has no random source")
	}
	if s.Now == nil {
		return errors.New("mikey: sender has no clock")
	}
	return nil
}

// encapsulatedData renders RFC 6508 Encapsulated Data R || H from the
// KEM's result (Auth is the point R_(b,S), EncryptedSSV the hint H).
func encapsulatedData(e sakke.Encapsulation) []byte {
	out := make([]byte, 0, sakkeEncapsulatedSize)
	out = append(out, e.Auth...)
	return append(out, e.EncryptedSSV...)
}

func splitEncapsulatedData(d []byte) (sakke.Encapsulation, error) {
	if len(d) != sakkeEncapsulatedSize {
		return sakke.Encapsulation{}, fmt.Errorf("mikey: Encapsulated Data is %d octets, want %d (RFC 6508 §4)", len(d), sakkeEncapsulatedSize)
	}
	return sakke.Encapsulation{Auth: d[:sakkePointSize], EncryptedSSV: d[sakkePointSize:]}, nil
}

// ── receiver ────────────────────────────────────────────────────────────

// Receiver processes I_MESSAGEs addressed to one MC entity
// (RFC 6509 §2.2.2; TS 33.180 clause 5.2.2). Every field is required.
type Receiver struct {
	// URI is this entity's MC service ID; IDRr must name it.
	URI string
	// KMS is this entity's KMS; IDRkmsr must name it, and its Z is
	// the public key the RSK belongs to.
	KMS KMSParams
	// RSK is the SAKKE Receiver Secret Key issued for this entity's
	// UID in key period RSKPeriod (TS 33.180 D.3.3).
	RSK       []byte
	RSKPeriod uint64
	KEM       sakke.KEM
	// ResolveKMS returns the parameters of the initiator's KMS named
	// in IDRkmsi. It may return this entity's own KMS for a single
	// domain; a KMS it does not know is an error.
	ResolveKMS func(kmsURI string) (KMSParams, error)
	Now        func() time.Time
	// MaxClockSkew bounds |now − T| (RFC 3830 §5.4 local policy).
	MaxClockSkew time.Duration
	Replay       *ReplayCache
}

// Received is the outcome of a successful Receive.
type Received struct {
	Message      *Message
	Key          []byte
	KeyID        KeyID // K-ID (for a GMK: recovered from the UK-ID)
	RAND         []byte
	Timestamp    time.Time
	Initiator    string
	InitiatorUID [UIDSize]byte
	// Params are the associated parameters (TS 33.180 5.2.4, Annex
	// E.6) when the message carried a '3GPP key parameters' extension;
	// nil otherwise. When Params.Revoked is set, Key is nil: the key
	// and K-ID shall not be used (5.2.4), only the K-ID is reported so
	// the stored security context can be deleted (5.7.2).
	Params *KeyParameters
	// ParamsCreated is the Date and Time of the protected parameters
	// (Table 8.5.4.1-1); zero without parameters.
	ParamsCreated time.Time
}

// Receive parses, authenticates and decapsulates wire for this entity.
// The checks, in order: structure (Parse); timestamp within
// MaxClockSkew (RFC 3830 §5.4); IDRr and IDRkmsr name this entity and
// its KMS; the initiator's KMS is known; the ECCSI signature verifies
// under the initiator's UID derived from IDRi/IDRkmsi/T (TS 33.180
// F.2.1.1 NOTE 3); the message is not a replay; the CSB ID's purpose
// tag equals expect (Annex G); the security policies match Annex E;
// the message's key period matches the RSK; then SAKKE decapsulation
// to this entity's UID (RFC 6508 §6.2.2).
func (r *Receiver) Receive(ctx context.Context, wire []byte, expect Purpose) (*Received, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	m, err := Parse(wire)
	if err != nil {
		return nil, err
	}
	now := r.Now().UTC()
	at := m.Time()
	if d := now.Sub(at); d > r.MaxClockSkew || d < -r.MaxClockSkew {
		return nil, fmt.Errorf("mikey: timestamp %s is outside the allowed clock skew of %s (RFC 3830 §5.4)", at.Format(time.RFC3339), r.MaxClockSkew)
	}
	ntp := uint64(m.Timestamp >> 32)

	if m.IDRr.Role != RoleResponder || string(m.IDRr.Data) != r.URI {
		return nil, fmt.Errorf("mikey: IDRr %q does not name this entity %q", m.IDRr.Data, r.URI)
	}
	if string(m.IDRkmsr.Data) != r.KMS.URI {
		return nil, fmt.Errorf("mikey: IDRkmsr %q is not this entity's KMS %q", m.IDRkmsr.Data, r.KMS.URI)
	}
	if m.IDRi.Role != RoleInitiator {
		return nil, errors.New("mikey: hidden initiator identities (IDRuidi, TS 33.180 E.7) are not accepted by this receiver")
	}
	initiatorKMS, err := r.ResolveKMS(string(m.IDRkmsi.Data))
	if err != nil {
		return nil, fmt.Errorf("mikey: initiator KMS %q: %w", m.IDRkmsi.Data, err)
	}
	if err := initiatorKMS.validate(); err != nil {
		return nil, fmt.Errorf("mikey: initiator KMS %q: %w", m.IDRkmsi.Data, err)
	}
	initiatorUID, err := initiatorKMS.UIDAt(string(m.IDRi.Data), ntp)
	if err != nil {
		return nil, err
	}
	sig, err := decodeECCSISignature(m.Signature)
	if err != nil {
		return nil, err
	}
	if err := eccsi.Verify(initiatorUID[:], initiatorKMS.KPAK, signedPortion(wire), sig); err != nil {
		return nil, fmt.Errorf("mikey: I_MESSAGE authentication failed (TS 24.379 reason 136): %w", err)
	}
	if !r.Replay.remember(wire, now) {
		return nil, errors.New("mikey: replayed I_MESSAGE (RFC 3830 §5.4)")
	}

	csb := KeyID(m.CSBID)
	if csb.Purpose() != expect {
		return nil, fmt.Errorf("mikey: CSB ID purpose tag is %s, expected %s (TS 33.180 Annex G)", csb.Purpose(), expect)
	}
	if err := m.ValidatePolicies(expect); err != nil {
		return nil, err
	}
	period, err := KeyPeriodNo(r.KMS.KeyPeriod, r.KMS.KeyOffset, ntp)
	if err != nil {
		return nil, err
	}
	if period != r.RSKPeriod {
		return nil, fmt.Errorf("mikey: message key period %d does not match the provisioned RSK period %d", period, r.RSKPeriod)
	}
	ownUID, err := r.KMS.UIDAt(r.URI, ntp)
	if err != nil {
		return nil, err
	}
	enc, err := splitEncapsulatedData(m.SAKKE.Data)
	if err != nil {
		return nil, err
	}
	key, err := r.KEM.Derive(ctx, r.KMS.Z, r.RSK, ownUID[:], enc.EncryptedSSV, enc.Auth)
	if err != nil {
		return nil, fmt.Errorf("mikey: SAKKE decapsulation failed: %w", err)
	}
	if len(key) != MCKeySize {
		return nil, fmt.Errorf("mikey: decapsulated key is %d octets, MC keys are %d (TS 33.180 E.1.1)", len(key), MCKeySize)
	}
	keyID := csb
	if expect == PurposeGMK {
		// The CSB ID is this entity's GUK-ID; recover the GMK-ID by
		// removing the User Salt (TS 33.180 5.2.3, F.1.3).
		salt, err := userSalt(key, r.URI)
		if err != nil {
			return nil, err
		}
		keyID = KeyID(uint32(csb)&0xf0000000 | (uint32(csb)^salt)&0x0fffffff)
	}
	out := &Received{
		Message:      m,
		Key:          key,
		KeyID:        keyID,
		RAND:         m.RAND,
		Timestamp:    at,
		Initiator:    string(m.IDRi.Data),
		InitiatorUID: initiatorUID,
	}
	// Associated parameters (5.2.4): decrypt under the transported key;
	// a failure rejects the key. At most one such extension is accepted.
	for _, e := range m.Extensions {
		if e.Type != genExtKeyParameters {
			continue
		}
		if out.Params != nil {
			return nil, errors.New("mikey: more than one '3GPP key parameters' extension (TS 33.180 E.6.1)")
		}
		p, created, err := unprotectKeyParameters(e.Data, key, m.CSBID)
		if err != nil {
			return nil, err
		}
		out.Params, out.ParamsCreated = p, created
	}
	if out.Params != nil && out.Params.Revoked {
		for i := range key {
			key[i] = 0
		}
		out.Key = nil
	}
	return out, nil
}

func (r *Receiver) validate() error {
	if r.URI == "" {
		return errors.New("mikey: receiver URI is empty")
	}
	if err := r.KMS.validate(); err != nil {
		return fmt.Errorf("receiver KMS: %w", err)
	}
	if len(r.RSK) != sakkePointSize {
		return fmt.Errorf("mikey: RSK is %d octets, Parameter Set 1 points are %d", len(r.RSK), sakkePointSize)
	}
	if r.KEM == nil {
		return errors.New("mikey: receiver has no SAKKE KEM")
	}
	if r.ResolveKMS == nil {
		return errors.New("mikey: receiver has no KMS resolver")
	}
	if r.Now == nil {
		return errors.New("mikey: receiver has no clock")
	}
	if r.MaxClockSkew <= 0 {
		return errors.New("mikey: receiver clock skew must be positive (RFC 3830 §5.4)")
	}
	if r.Replay == nil {
		return errors.New("mikey: receiver has no replay cache (RFC 3830 §5.4)")
	}
	return nil
}

// userSalt is the 28-bit User Salt of TS 33.180 F.1.3 for uri under
// key K, as used by GUKID.
func userSalt(gmk []byte, uri string) (uint32, error) {
	gmkID := []byte{0, 0, 0, 0}
	guk, err := GUKID(gmk, gmkID, uri)
	if err != nil {
		return 0, err
	}
	// GUK-ID = GMK-ID xor (salt in the 28 low bits); with a zero GMK-ID
	// the result is the salt itself.
	return binary.BigEndian.Uint32(guk) & 0x0fffffff, nil
}
