// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcdata

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// ID is a Conversation ID or Message ID: a 16-octet UUID (TS 24.282
// §15.2.9, §15.2.10; IETF RFC 9562).
type ID [16]byte

// NewID generates a random (version 4) UUID per RFC 9562 §5.4. rng
// defaults to crypto/rand.
func NewID(rng io.Reader) (ID, error) {
	if rng == nil {
		rng = rand.Reader
	}
	var id ID
	if _, err := io.ReadFull(rng, id[:]); err != nil {
		return ID{}, fmt.Errorf("mcdata: UUID randomness: %w", err)
	}
	id[6] = id[6]&0x0f | 0x40 // version 4
	id[8] = id[8]&0x3f | 0x80 // RFC 9562 variant
	return id, nil
}

// String renders the UUID in its canonical hex form (RFC 9562 §4).
func (id ID) String() string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

// IsZero reports an unset ID.
func (id ID) IsZero() bool { return id == ID{} }

// dateTime is the Date and time value: an unsigned integer of the UTC
// seconds since 1970-01-01T00:00:00Z in 5 octets (TS 24.282 §15.2.8).
func encodeDateTime(t time.Time) ([]byte, error) {
	s := t.Unix()
	if s < 0 || s > 0xffffffffff {
		return nil, fmt.Errorf("mcdata: time %s is outside the 5-octet Date and time range (TS 24.282 §15.2.8)", t.Format(time.RFC3339))
	}
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(s))
	return b[3:], nil
}

func decodeDateTime(b []byte) time.Time {
	var v [8]byte
	copy(v[3:], b)
	return time.Unix(int64(binary.BigEndian.Uint64(v[:])), 0).UTC()
}

// SDSSignalling is the SDS SIGNALLING PAYLOAD message (TS 24.282
// Table 15.1.2.1-1).
type SDSSignalling struct {
	// Protected / Authenticated are bits 7 and 8 of the message type
	// (TS 24.282 §15.2.2; TS 33.180).
	Protected, Authenticated bool
	DateTime                 time.Time
	ConversationID           ID
	MessageID                ID
	InReplyTo                *ID
	// ApplicationID is present when the payload is for an application
	// rather than the user (§6.2.2.1 items 6–7; value 1 is TCCA
	// Broadband Callout, §15.2.7).
	ApplicationID        *uint8
	DispositionRequest   *DispositionRequest
	ExtendedAppID        []byte
	UserLocation         []byte
	SenderUserID         string
	AppMetadataContainer []byte
}

// Encode renders the message (imperative part, then the optional IEs
// in table order).
func (m *SDSSignalling) Encode() ([]byte, error) {
	if m.ConversationID.IsZero() || m.MessageID.IsZero() {
		return nil, errors.New("mcdata: Conversation ID and Message ID are mandatory (TS 24.282 Table 15.1.2.1-1)")
	}
	dt, err := encodeDateTime(m.DateTime)
	if err != nil {
		return nil, err
	}
	e := &encoder{}
	e.msgType(TypeSDSSignallingPayload, m.Protected, m.Authenticated)
	e.v(dt)
	e.v(m.ConversationID[:])
	e.v(m.MessageID[:])
	if m.InReplyTo != nil {
		e.tv3(ieiInReplyTo, m.InReplyTo[:])
	}
	if m.ApplicationID != nil {
		e.tv3(ieiApplicationID, []byte{*m.ApplicationID})
	}
	if m.DispositionRequest != nil {
		if !m.DispositionRequest.valid() {
			return nil, fmt.Errorf("mcdata: %s is not a TS 24.282 Table 15.2.3-1 disposition request type", *m.DispositionRequest)
		}
		e.tv1(ieiSDSDisposition, uint8(*m.DispositionRequest))
	}
	for _, f := range []struct {
		iei uint8
		v   []byte
	}{{ieiExtendedAppID, m.ExtendedAppID}, {ieiUserLocation, m.UserLocation}, {ieiSenderUserID, []byte(m.SenderUserID)}, {ieiAppMetadata, m.AppMetadataContainer}} {
		if len(f.v) > 0 {
			if err := e.tlvE(f.iei, f.v); err != nil {
				return nil, err
			}
		}
	}
	return e.b, nil
}

// DecodeSDSSignalling parses an SDS SIGNALLING PAYLOAD message.
func DecodeSDSSignalling(b []byte) (*SDSSignalling, error) {
	d := &decoder{b: b}
	t, prot, auth, err := d.msgType()
	if err != nil {
		return nil, err
	}
	if t != TypeSDSSignallingPayload {
		return nil, fmt.Errorf("mcdata: message type %#02x is not SDS SIGNALLING PAYLOAD (TS 24.282 Table 15.2.2-1)", t)
	}
	m := &SDSSignalling{Protected: prot, Authenticated: auth}
	dt, err := d.bytes(lenDateTime)
	if err != nil {
		return nil, err
	}
	m.DateTime = decodeDateTime(dt)
	cid, err := d.bytes(lenConversationID)
	if err != nil {
		return nil, err
	}
	copy(m.ConversationID[:], cid)
	mid, err := d.bytes(lenMessageID)
	if err != nil {
		return nil, err
	}
	copy(m.MessageID[:], mid)
	els, err := d.elements(nil)
	if err != nil {
		return nil, err
	}
	for _, el := range els {
		switch el.iei {
		case ieiInReplyTo:
			var id ID
			copy(id[:], el.value)
			m.InReplyTo = &id
		case ieiApplicationID:
			v := el.value[0]
			m.ApplicationID = &v
		case ieiSDSDisposition:
			dr := DispositionRequest(el.value[0])
			if !dr.valid() {
				return nil, fmt.Errorf("mcdata: SDS disposition request type %d is reserved (TS 24.282 Table 15.2.3-1)", el.value[0])
			}
			m.DispositionRequest = &dr
		case ieiExtendedAppID:
			m.ExtendedAppID = el.value
		case ieiUserLocation:
			m.UserLocation = el.value
		case ieiSenderUserID:
			m.SenderUserID = string(el.value)
		case ieiAppMetadata:
			m.AppMetadataContainer = el.value
		default:
			return nil, fmt.Errorf("mcdata: information element %#02x is not part of SDS SIGNALLING PAYLOAD (TS 24.282 Table 15.1.2.1-1)", el.iei)
		}
	}
	return m, nil
}

// DataPayload is the DATA PAYLOAD message (TS 24.282 Table 15.1.4.1-1).
// Payloads are clear Payload IEs; Protected are Security parameters
// and Payload IEs (MCData Protected Payload messages of TS 33.180
// §8.5.4) carried verbatim.
type DataPayload struct {
	Protected, Authenticated bool
	Payloads                 []Payload
	ProtectedPayloads        [][]byte
}

// Encode renders the message; Number of payloads counts both kinds
// (TS 24.282 §15.1.4 NOTE 1).
func (m *DataPayload) Encode() ([]byte, error) {
	n := len(m.Payloads) + len(m.ProtectedPayloads)
	if n < 1 || n > 255 {
		return nil, fmt.Errorf("mcdata: Number of payloads must be 1..255, got %d (TS 24.282 Table 15.2.12-1)", n)
	}
	e := &encoder{}
	e.msgType(TypeDataPayload, m.Protected, m.Authenticated)
	e.v([]byte{uint8(n)})
	for _, p := range m.ProtectedPayloads {
		if err := e.tlvE(ieiProtectedPayload, p); err != nil {
			return nil, err
		}
	}
	for _, p := range m.Payloads {
		if err := p.validate(); err != nil {
			return nil, err
		}
		contents := append([]byte{uint8(p.ContentType)}, p.Data...)
		if err := e.tlvE(ieiPayload, contents); err != nil {
			return nil, err
		}
	}
	return e.b, nil
}

// DecodeDataPayload parses a DATA PAYLOAD message.
func DecodeDataPayload(b []byte) (*DataPayload, error) {
	d := &decoder{b: b}
	t, prot, auth, err := d.msgType()
	if err != nil {
		return nil, err
	}
	if t != TypeDataPayload {
		return nil, fmt.Errorf("mcdata: message type %#02x is not DATA PAYLOAD (TS 24.282 Table 15.2.2-1)", t)
	}
	n, err := d.u8()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errors.New("mcdata: Number of payloads is 0 (TS 24.282 Table 15.2.12-1 requires 1..255)")
	}
	m := &DataPayload{Protected: prot, Authenticated: auth}
	els, err := d.elements(map[uint8]bool{ieiPayload: true, ieiProtectedPayload: true})
	if err != nil {
		return nil, err
	}
	for _, el := range els {
		switch el.iei {
		case ieiPayload:
			if len(el.value) < 1 {
				return nil, errors.New("mcdata: Payload IE has no content type octet (TS 24.282 §15.2.13)")
			}
			p := Payload{ContentType: ContentType(el.value[0]), Data: el.value[1:]}
			if err := p.validate(); err != nil {
				return nil, err
			}
			m.Payloads = append(m.Payloads, p)
		case ieiProtectedPayload:
			m.ProtectedPayloads = append(m.ProtectedPayloads, el.value)
		default:
			return nil, fmt.Errorf("mcdata: information element %#02x is not part of DATA PAYLOAD (TS 24.282 Table 15.1.4.1-1)", el.iei)
		}
	}
	if got := len(m.Payloads) + len(m.ProtectedPayloads); got != int(n) {
		return nil, fmt.Errorf("mcdata: Number of payloads says %d, message carries %d (TS 24.282 §15.1.4 NOTE 1)", n, got)
	}
	return m, nil
}

// SDSNotification is the SDS NOTIFICATION message (TS 24.282
// Table 15.1.5.1-1).
type SDSNotification struct {
	Protected, Authenticated bool
	Type                     DispositionNotification
	DateTime                 time.Time
	ConversationID           ID
	MessageID                ID
	ApplicationID            *uint8
	ExtendedAppID            []byte
	SenderUserID             string
}

// Encode renders the message.
func (m *SDSNotification) Encode() ([]byte, error) {
	if !m.Type.valid() {
		return nil, fmt.Errorf("mcdata: %s is not a TS 24.282 Table 15.2.5-1 notification type", m.Type)
	}
	if m.ConversationID.IsZero() || m.MessageID.IsZero() {
		return nil, errors.New("mcdata: Conversation ID and Message ID are mandatory (TS 24.282 Table 15.1.5.1-1)")
	}
	dt, err := encodeDateTime(m.DateTime)
	if err != nil {
		return nil, err
	}
	e := &encoder{}
	e.msgType(TypeSDSNotification, m.Protected, m.Authenticated)
	e.v([]byte{uint8(m.Type)})
	e.v(dt)
	e.v(m.ConversationID[:])
	e.v(m.MessageID[:])
	if m.ApplicationID != nil {
		e.tv3(ieiApplicationID, []byte{*m.ApplicationID})
	}
	if len(m.ExtendedAppID) > 0 {
		if err := e.tlvE(ieiExtendedAppID, m.ExtendedAppID); err != nil {
			return nil, err
		}
	}
	if m.SenderUserID != "" {
		if err := e.tlvE(ieiSenderUserID, []byte(m.SenderUserID)); err != nil {
			return nil, err
		}
	}
	return e.b, nil
}

// DecodeSDSNotification parses an SDS NOTIFICATION message.
func DecodeSDSNotification(b []byte) (*SDSNotification, error) {
	d := &decoder{b: b}
	t, prot, auth, err := d.msgType()
	if err != nil {
		return nil, err
	}
	if t != TypeSDSNotification {
		return nil, fmt.Errorf("mcdata: message type %#02x is not SDS NOTIFICATION (TS 24.282 Table 15.2.2-1)", t)
	}
	nt, err := d.u8()
	if err != nil {
		return nil, err
	}
	m := &SDSNotification{Protected: prot, Authenticated: auth, Type: DispositionNotification(nt)}
	if !m.Type.valid() {
		return nil, fmt.Errorf("mcdata: SDS disposition notification type %d is reserved (TS 24.282 Table 15.2.5-1)", nt)
	}
	dt, err := d.bytes(lenDateTime)
	if err != nil {
		return nil, err
	}
	m.DateTime = decodeDateTime(dt)
	cid, err := d.bytes(lenConversationID)
	if err != nil {
		return nil, err
	}
	copy(m.ConversationID[:], cid)
	mid, err := d.bytes(lenMessageID)
	if err != nil {
		return nil, err
	}
	copy(m.MessageID[:], mid)
	els, err := d.elements(nil)
	if err != nil {
		return nil, err
	}
	for _, el := range els {
		switch el.iei {
		case ieiApplicationID:
			v := el.value[0]
			m.ApplicationID = &v
		case ieiExtendedAppID:
			m.ExtendedAppID = el.value
		case ieiSenderUserID:
			m.SenderUserID = string(el.value)
		default:
			return nil, fmt.Errorf("mcdata: information element %#02x is not part of SDS NOTIFICATION (TS 24.282 Table 15.1.5.1-1)", el.iei)
		}
	}
	return m, nil
}

// PeekType returns the message type of an encoded MCData message
// without decoding it.
func PeekType(b []byte) (uint8, error) {
	if len(b) == 0 {
		return 0, errors.New("mcdata: empty message")
	}
	return b[0] & msgTypeMask, nil
}
