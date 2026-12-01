// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcdata implements the Mission Critical Data (MCData) short
// data service of 3GPP TS 24.282: the SDS SIGNALLING PAYLOAD, DATA
// PAYLOAD and SDS NOTIFICATION messages of clause 15.1 with the
// information elements of clause 15.2, encoded with the MONP
// information-element formats of TS 24.379 Annex I; the mcdata-info
// XML body of Annex D.1; and the SIP MESSAGE body and header rules of
// clauses 6.2.2.1, 6.2.4.1 and 9.2.2 for standalone SDS over the
// signalling control plane.
//
// The codec is strict in both directions: reserved values, truncated
// or duplicated elements and unknown element identifiers are errors
// (TS 24.282 §15.2.1: a message carrying a reserved value shall be
// discarded; an unknown IEI cannot be skipped without knowing its
// format, so it is refused rather than guessed).
package mcdata

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Message types (TS 24.282 Table 15.2.2-1, bits 6..1). Bit 7 marks a
// message protected and bit 8 a message authenticated per TS 33.180.
const (
	TypeSDSSignallingPayload uint8 = 0x01
	TypeFDSignallingPayload  uint8 = 0x02
	TypeDataPayload          uint8 = 0x03
	TypeSDSNotification      uint8 = 0x05
	TypeFDNotification       uint8 = 0x06

	msgTypeMask       uint8 = 0x3f
	msgProtectedBit   uint8 = 0x40
	msgAuthenticatBit uint8 = 0x80
)

// Information element identifiers (TS 24.282 Tables 15.1.2.1-1,
// 15.1.4.1-1, 15.1.5.1-1). Type-1 elements carry a half-octet IEI in
// bits 8..5; the others a full octet.
const (
	ieiInReplyTo         uint8 = 0x21 // type 3 TV, 16-octet value (15.2.11)
	ieiApplicationID     uint8 = 0x22 // type 3 TV, 1-octet value (15.2.7)
	ieiSDSDisposition    uint8 = 0x80 // type 1 TV, half-octet IEI 8- (15.2.3)
	ieiExtendedAppID     uint8 = 0x7D // type 6 TLV-E (15.2.24)
	ieiUserLocation      uint8 = 0x7E // type 6 TLV-E (15.2.25)
	ieiSenderUserID      uint8 = 0x51 // type 6 TLV-E (15.2.15)
	ieiAppMetadata       uint8 = 0x53 // type 6 TLV-E (15.2.28)
	ieiPayload           uint8 = 0x78 // type 6 TLV-E (15.2.13)
	ieiProtectedPayload  uint8 = 0x7A // type 6 TLV-E, TS 33.180 MCData Protected Payload
	ieiMetadata          uint8 = 0x79 // type 6 TLV-E (15.2.17, FD)
	ieiMandatoryDownload uint8 = 0xA0 // type 1 TV (15.2.16, FD)
	ieiFDDisposition     uint8 = 0x90 // type 1 TV (15.2.4, FD)
)

// Fixed value lengths (TS 24.282 §15.2).
const (
	lenDateTime       = 5  // 15.2.8
	lenConversationID = 16 // 15.2.9
	lenMessageID      = 16 // 15.2.10
	lenApplicationID  = 1  // 15.2.7 value octet
)

// DispositionRequest is the SDS disposition request type value
// (TS 24.282 Table 15.2.3-1).
type DispositionRequest uint8

const (
	DispositionDelivery        DispositionRequest = 1
	DispositionRead            DispositionRequest = 2
	DispositionDeliveryAndRead DispositionRequest = 3
)

func (d DispositionRequest) valid() bool { return d >= 1 && d <= 3 }

// String names the request for diagnostics.
func (d DispositionRequest) String() string {
	switch d {
	case DispositionDelivery:
		return "DELIVERY"
	case DispositionRead:
		return "READ"
	case DispositionDeliveryAndRead:
		return "DELIVERY AND READ"
	}
	return fmt.Sprintf("disposition-request(%d)", uint8(d))
}

// DispositionNotification is the SDS disposition notification type
// (TS 24.282 Table 15.2.5-1).
type DispositionNotification uint8

const (
	NotifyUndelivered        DispositionNotification = 1
	NotifyDelivered          DispositionNotification = 2
	NotifyRead               DispositionNotification = 3
	NotifyDeliveredAndRead   DispositionNotification = 4
	NotifyPreventedBySystem  DispositionNotification = 5
	notificationTypeMaxValue                         = 5
)

func (n DispositionNotification) valid() bool { return n >= 1 && n <= notificationTypeMaxValue }

// String names the notification for diagnostics.
func (n DispositionNotification) String() string {
	switch n {
	case NotifyUndelivered:
		return "UNDELIVERED"
	case NotifyDelivered:
		return "DELIVERED"
	case NotifyRead:
		return "READ"
	case NotifyDeliveredAndRead:
		return "DELIVERED AND READ"
	case NotifyPreventedBySystem:
		return "DISPOSITION PREVENTED BY SYSTEM"
	}
	return fmt.Sprintf("disposition-notification(%d)", uint8(n))
}

// ContentType is the Payload content type (TS 24.282 Table 15.2.13-2).
type ContentType uint8

const (
	ContentText              ContentType = 1
	ContentBinary            ContentType = 2
	ContentHyperlinks        ContentType = 3
	ContentFileURL           ContentType = 4
	ContentLocation          ContentType = 5
	ContentEnhancedStatus    ContentType = 6
	ContentInterworking      ContentType = 7
	ContentLocationAltitude  ContentType = 8
	ContentLocationTimestamp ContentType = 9
	ContentCodedText         ContentType = 10
)

func (c ContentType) valid() bool { return c >= 1 && c <= 10 }

// String names the content type for diagnostics.
func (c ContentType) String() string {
	names := map[ContentType]string{1: "TEXT", 2: "BINARY", 3: "HYPERLINKS", 4: "FILEURL", 5: "LOCATION", 6: "ENHANCED STATUS", 7: "INTERWORKING", 8: "LOCATION ALTITUDE", 9: "LOCATION TIMESTAMP", 10: "CODED TEXT"}
	if n, ok := names[c]; ok {
		return n
	}
	return fmt.Sprintf("content-type(%d)", uint8(c))
}

// Payload is one Payload information element (TS 24.282 §15.2.13):
// a content type octet followed by the payload data.
type Payload struct {
	ContentType ContentType
	Data        []byte
}

// Payload data limits per §15.2.13 Table 15.2.13-3 (max 65535 octets
// of contents including the content type octet) and the fixed sizes
// of location payloads (TS 23.032 §6.1 / §6.3).
const (
	maxPayloadContents  = 65535
	lenLocationPayload  = 6
	lenAltitudePayload  = 2
	minCodedTextPayload = 2 // MIBenum charset as a two-octet integer
)

func (p Payload) validate() error {
	if !p.ContentType.valid() {
		return fmt.Errorf("mcdata: payload content type %d is reserved (TS 24.282 Table 15.2.13-2)", p.ContentType)
	}
	if 1+len(p.Data) > maxPayloadContents {
		return fmt.Errorf("mcdata: payload of %d octets exceeds 65535 (TS 24.282 Table 15.2.13-3)", len(p.Data))
	}
	switch p.ContentType {
	case ContentLocation:
		if len(p.Data) != lenLocationPayload {
			return fmt.Errorf("mcdata: LOCATION payload is %d octets, TS 24.282 §15.2.13 fixes it at %d (TS 23.032 §6.1)", len(p.Data), lenLocationPayload)
		}
	case ContentLocationAltitude:
		if len(p.Data) != lenAltitudePayload {
			return fmt.Errorf("mcdata: LOCATION ALTITUDE payload is %d octets, TS 24.282 §15.2.13 fixes it at %d (TS 23.032 §6.3)", len(p.Data), lenAltitudePayload)
		}
	case ContentCodedText:
		if len(p.Data) < minCodedTextPayload {
			return errors.New("mcdata: CODED TEXT payload must start with the two-octet MIBenum charset (TS 24.282 §15.2.13)")
		}
	}
	return nil
}

// ── encoder ─────────────────────────────────────────────────────────────

type encoder struct{ b []byte }

func (e *encoder) msgType(t uint8, protected, authenticated bool) {
	v := t & msgTypeMask
	if protected {
		v |= msgProtectedBit
	}
	if authenticated {
		v |= msgAuthenticatBit
	}
	e.b = append(e.b, v)
}

// v appends a type-3 value-only element.
func (e *encoder) v(b []byte) { e.b = append(e.b, b...) }

// tv3 appends a type-3 TV element (one-octet IEI + fixed value).
func (e *encoder) tv3(iei uint8, b []byte) { e.b = append(e.b, iei); e.b = append(e.b, b...) }

// tv1 appends a type-1 TV element: IEI in bits 8..5, value in 4..1
// (TS 24.379 Annex I Figure I.2.2.4-3).
func (e *encoder) tv1(iei uint8, v uint8) { e.b = append(e.b, iei&0xf0|v&0x0f) }

// tlvE appends a type-6 TLV-E element: one-octet IEI, two-octet length
// (bit 8 of the first octet most significant), value.
func (e *encoder) tlvE(iei uint8, v []byte) error {
	if len(v) > 0xffff {
		return fmt.Errorf("mcdata: IE %#02x value of %d octets exceeds the two-octet length (TS 24.379 I.2.2.2)", iei, len(v))
	}
	e.b = append(e.b, iei, byte(len(v)>>8), byte(len(v)))
	e.b = append(e.b, v...)
	return nil
}

// ── decoder ─────────────────────────────────────────────────────────────

type decoder struct {
	b   []byte
	off int
}

func (d *decoder) remaining() int { return len(d.b) - d.off }

func (d *decoder) u8() (uint8, error) {
	if d.off >= len(d.b) {
		return 0, errors.New("mcdata: message truncated")
	}
	v := d.b[d.off]
	d.off++
	return v, nil
}

func (d *decoder) bytes(n int) ([]byte, error) {
	if d.off+n > len(d.b) {
		return nil, errors.New("mcdata: message truncated")
	}
	v := append([]byte(nil), d.b[d.off:d.off+n]...)
	d.off += n
	return v, nil
}

// msgType decodes the message type octet, returning the type and the
// TS 33.180 protection flags.
func (d *decoder) msgType() (t uint8, protected, authenticated bool, err error) {
	v, err := d.u8()
	if err != nil {
		return 0, false, false, err
	}
	return v & msgTypeMask, v&msgProtectedBit != 0, v&msgAuthenticatBit != 0, nil
}

// element is one decoded non-imperative IE.
type element struct {
	iei   uint8
	half  bool // type 1: value in the low nibble of the IEI octet
	value []byte
}

// ieFormat is what the decoder must know about each IEI to delimit it.
type ieFormat struct {
	half  bool // type 1 TV (half-octet IEI + half-octet value)
	fixed int  // type 3 TV value length (0 when TLV-E)
	tlvE  bool
}

// formats is the non-imperative IE table of the SDS/FD messages
// (TS 24.282 Tables 15.1.2.1-1, 15.1.3.1-1, 15.1.4.1-1, 15.1.5.1-1).
var formats = map[uint8]ieFormat{
	ieiInReplyTo:         {fixed: lenMessageID},
	ieiApplicationID:     {fixed: lenApplicationID},
	ieiSDSDisposition:    {half: true},
	ieiFDDisposition:     {half: true},
	ieiMandatoryDownload: {half: true},
	ieiExtendedAppID:     {tlvE: true},
	ieiUserLocation:      {tlvE: true},
	ieiSenderUserID:      {tlvE: true},
	ieiAppMetadata:       {tlvE: true},
	ieiPayload:           {tlvE: true},
	ieiProtectedPayload:  {tlvE: true},
	ieiMetadata:          {tlvE: true},
}

// elements decodes the non-imperative part: a sequence of IEs whose
// identifiers select the format (TS 24.379 I.2.2.7). Repeated IEs are
// rejected except where the message allows repetition (the caller
// passes allowRepeat for those IEIs — Payload and Security parameters
// and Payload in DATA PAYLOAD, TS 24.282 §15.1.4 NOTE 1).
func (d *decoder) elements(allowRepeat map[uint8]bool) ([]element, error) {
	var out []element
	seen := map[uint8]bool{}
	for d.remaining() > 0 {
		octet, _ := d.u8()
		iei := octet
		if octet&0x80 != 0 {
			iei = octet & 0xf0 // type 1: half-octet IEI
		}
		f, known := formats[iei]
		if !known {
			return nil, fmt.Errorf("mcdata: information element identifier %#02x is not defined for this message (TS 24.282 §15.1); it cannot be skipped without knowing its format", octet)
		}
		if seen[iei] && !allowRepeat[iei] {
			return nil, fmt.Errorf("mcdata: information element %#02x present more than once (TS 24.282 §15.2.1)", iei)
		}
		seen[iei] = true
		switch {
		case f.half:
			out = append(out, element{iei: iei, half: true, value: []byte{octet & 0x0f}})
		case f.tlvE:
			lb, err := d.bytes(2)
			if err != nil {
				return nil, err
			}
			v, err := d.bytes(int(binary.BigEndian.Uint16(lb)))
			if err != nil {
				return nil, err
			}
			out = append(out, element{iei: iei, value: v})
		default:
			v, err := d.bytes(f.fixed)
			if err != nil {
				return nil, err
			}
			out = append(out, element{iei: iei, value: v})
		}
	}
	return out, nil
}
