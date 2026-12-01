// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcvideo implements the Mission Critical Video (MCVideo)
// procedures shared by the product planes: the TS 24.581 media-plane
// transmission control protocol (RTCP APP messages, clause 9), the
// TS 24.281 application-plane elements of a private / video-pull call
// (mcvideo-info body, SIP header rules, SDP offer/answer of §6.2.1 and
// §6.2.2 with the TS 24.581 §4.3 / §14 media plane control channel).
//
// This file is the transmission control codec: one RTCP APP packet per
// message (TS 24.581 §9.1.2), application specific data fields of
// §9.1.3, the message tables of §9.2.2 and the field codings of §9.2.3.
package mcvideo

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	rtcpVersion = 2
	rtcpAPP     = 204
)

// Name is the four-octet RTCP APP name that selects a message set
// (TS 24.581 §9.1.2).
type Name string

const (
	NameClientToServer Name = "MCV0" // transmission participant → server, Table 9.2.2.1-1
	NameServerToClient Name = "MCV1" // server → transmission participant, Table 9.2.2.1-2
	NameBoth           Name = "MCV2" // both directions, Table 9.2.2.1-3
)

// Subtype is the five-bit RTCP APP subtype; the top bit of the five is
// the "acknowledgment required" bit for the messages marked x in the
// §9.2.2.1 tables.
type Subtype uint8

// Table 9.2.2.1-1: messages sent by the transmission participant (MCV0).
const (
	TransmissionRequest           Subtype = 0
	TransmissionRelease           Subtype = 2
	QueuePositionRequest          Subtype = 3
	ReceiveMediaRequest           Subtype = 4
	RemoteTransmissionRequest     Subtype = 7
	RemoteTransmissionCancelReque Subtype = 8
)

// Table 9.2.2.1-2: messages sent by the transmission control server (MCV1).
const (
	TransmissionGranted             Subtype = 0
	TransmissionRejected            Subtype = 1
	TransmissionArbitrationTaken    Subtype = 2
	TransmissionArbitrationReleased Subtype = 3
	TransmissionRevoked             Subtype = 4
	QueuePositionInfo               Subtype = 5
	MediaTransmissionNotification   Subtype = 6
	ReceiveMediaResponse            Subtype = 7
	MediaReceptionNotification      Subtype = 8
	TransmissionCancelRequestNotify Subtype = 10
	RemoteTransmissionResponse      Subtype = 11
	RemoteTransmissionCancelRespons Subtype = 12
	MediaReceptionOverrideNotify    Subtype = 13
	TransmissionEndNotify           Subtype = 14
	TransmissionIdle                Subtype = 15
)

// Table 9.2.2.1-3: messages sent by both (MCV2).
const (
	TransmissionEndRequest   Subtype = 0
	TransmissionEndResponse  Subtype = 1
	MediaReceptionEndRequest Subtype = 2
	MediaReceptionEndRespons Subtype = 3
	TransmissionControlAck   Subtype = 4
)

// FieldID identifies a transmission control specific data field
// (Table 9.2.3.1-1).
type FieldID uint8

const (
	FieldTransmissionPriority    FieldID = 0
	FieldDuration                FieldID = 1
	FieldRejectCause             FieldID = 2
	FieldQueueInfo               FieldID = 3
	FieldTransmittingUserID      FieldID = 4 // User Id of the Transmitting User, §9.2.3.6
	FieldPermissionToRequest     FieldID = 5
	FieldUserID                  FieldID = 6
	FieldQueueSize               FieldID = 7
	FieldMessageSequenceNumber   FieldID = 8
	FieldQueuedUserID            FieldID = 9
	FieldSource                  FieldID = 10
	FieldTrackInfo               FieldID = 11
	FieldMessageType             FieldID = 12
	FieldTransmissionIndicator   FieldID = 13
	FieldAudioSSRCOfTransmitting FieldID = 14
	FieldResult                  FieldID = 15
	FieldMessageName             FieldID = 16
	FieldOverridingID            FieldID = 17
	FieldOverriddenID            FieldID = 18
	FieldReceptionPriority       FieldID = 19
	FieldGroupIdentity           FieldID = 20
	FieldFunctionalAlias         FieldID = 21
	FieldReceptionMode           FieldID = 22
	FieldVideoSSRCOfTransmitting FieldID = 24 // Table 9.2.3.1-1 assigns decimal 024
)

// Field is one application specific data field (§9.1.3). Value is the
// field value without identifier, length or padding.
type Field struct {
	ID    FieldID
	Value []byte
}

// Message is one transmission control RTCP APP packet.
type Message struct {
	Name        Name
	Subtype     Subtype
	AckRequired bool
	SSRC        uint32
	Fields      []Field
}

var (
	ErrShortPacket = errors.New("mcvideo: packet too short")
	ErrNotMCV      = errors.New("mcvideo: not an MCV0/MCV1/MCV2 RTCP APP packet")
)

// MarshalBinary serialises the packet per §9.1.2 and §9.1.3: three
// header words, then fields each padded to a multiple of four octets.
func (m Message) MarshalBinary() ([]byte, error) {
	switch m.Name {
	case NameClientToServer, NameServerToClient, NameBoth:
	default:
		return nil, fmt.Errorf("mcvideo: name %q is not a transmission control name (TS 24.581 §9.1.2)", string(m.Name))
	}
	if m.Subtype > 0x0f {
		return nil, fmt.Errorf("mcvideo: subtype %d exceeds four bits", m.Subtype)
	}
	sub := uint8(m.Subtype)
	if m.AckRequired {
		sub |= 0x10
	}
	out := make([]byte, 12)
	out[0] = byte(rtcpVersion<<6) | sub
	out[1] = rtcpAPP
	binary.BigEndian.PutUint32(out[4:8], m.SSRC)
	copy(out[8:12], m.Name)
	for _, f := range m.Fields {
		start := len(out)
		out = append(out, byte(f.ID))
		if f.ID < 192 {
			if len(f.Value) > 255 {
				return nil, fmt.Errorf("mcvideo: field %d exceeds the one-octet length (§9.1.3)", f.ID)
			}
			out = append(out, byte(len(f.Value)))
		} else {
			if len(f.Value) > 0xffff {
				return nil, fmt.Errorf("mcvideo: field %d exceeds the two-octet length (§9.1.3)", f.ID)
			}
			out = append(out, byte(len(f.Value)>>8), byte(len(f.Value)))
		}
		out = append(out, f.Value...)
		for (len(out)-start)%4 != 0 {
			out = append(out, 0) // padding, zero (§9.1.3 item 4)
		}
	}
	words := len(out)/4 - 1
	if words > 0xffff {
		return nil, errors.New("mcvideo: packet too large")
	}
	binary.BigEndian.PutUint16(out[2:4], uint16(words))
	return out, nil
}

// Parse decodes one packet. Unknown fields are kept (the receiver
// ignores what it does not use, §9.1.4 item 2); a truncated field is
// an error.
func Parse(raw []byte) (Message, error) {
	if len(raw) < 12 {
		return Message{}, ErrShortPacket
	}
	if raw[0]>>6 != rtcpVersion || raw[1] != rtcpAPP {
		return Message{}, ErrNotMCV
	}
	name := Name(raw[8:12])
	switch name {
	case NameClientToServer, NameServerToClient, NameBoth:
	default:
		return Message{}, ErrNotMCV
	}
	length := int(binary.BigEndian.Uint16(raw[2:4]))
	if (length+1)*4 > len(raw) {
		return Message{}, fmt.Errorf("mcvideo: length field says %d words, packet has %d octets", length+1, len(raw))
	}
	raw = raw[:(length+1)*4]
	m := Message{Name: name, Subtype: Subtype(raw[0] & 0x0f), AckRequired: raw[0]&0x10 != 0, SSRC: binary.BigEndian.Uint32(raw[4:8])}
	off := 12
	for off < len(raw) {
		id := FieldID(raw[off])
		var n, hdr int
		if id < 192 {
			if off+2 > len(raw) {
				return Message{}, ErrShortPacket
			}
			n, hdr = int(raw[off+1]), 2
		} else {
			if off+3 > len(raw) {
				return Message{}, ErrShortPacket
			}
			n, hdr = int(binary.BigEndian.Uint16(raw[off+1:off+3])), 3
		}
		if off+hdr+n > len(raw) {
			return Message{}, fmt.Errorf("mcvideo: field %d truncated", id)
		}
		m.Fields = append(m.Fields, Field{ID: id, Value: append([]byte(nil), raw[off+hdr:off+hdr+n]...)})
		off += hdr + n
		for off%4 != 0 {
			off++
		}
	}
	return m, nil
}

// First returns the first field with the given identifier.
func (m Message) First(id FieldID) ([]byte, bool) {
	for _, f := range m.Fields {
		if f.ID == id {
			return f.Value, true
		}
	}
	return nil, false
}

// ── field constructors (§9.2.3) ─────────────────────────────────────────

// TransmissionPriorityField codes §9.2.3.2: one priority octet plus a
// spare octet, length 2.
func TransmissionPriorityField(p uint8) Field {
	return Field{ID: FieldTransmissionPriority, Value: []byte{p, 0}}
}

// DurationField codes §9.2.3.3: seconds as a 16-bit value.
func DurationField(seconds uint16) Field {
	return Field{ID: FieldDuration, Value: binary.BigEndian.AppendUint16(nil, seconds)}
}

// RejectCauseField codes §9.2.3.4: a 16-bit cause and an optional
// phrase (SDES CNAME text, RFC 3550).
func RejectCauseField(cause uint16, phrase string) Field {
	v := binary.BigEndian.AppendUint16(nil, cause)
	return Field{ID: FieldRejectCause, Value: append(v, phrase...)}
}

// TransmittingUserIDField codes §9.2.3.6: the MCVideo ID granted to send.
func TransmittingUserIDField(uri string) Field {
	return Field{ID: FieldTransmittingUserID, Value: []byte(uri)}
}

// PermissionToRequestField codes §9.2.3.7: 0 not permitted, 1 permitted.
func PermissionToRequestField(permitted bool) Field {
	v := []byte{0, 0}
	if permitted {
		v[1] = 1
	}
	return Field{ID: FieldPermissionToRequest, Value: v}
}

// UserIDField codes §9.2.3.8.
func UserIDField(uri string) Field { return Field{ID: FieldUserID, Value: []byte(uri)} }

// MessageSequenceNumberField codes §9.2.3.9.
func MessageSequenceNumberField(n uint16) Field {
	return Field{ID: FieldMessageSequenceNumber, Value: binary.BigEndian.AppendUint16(nil, n)}
}

// MessageTypeField codes §9.2.3.10: the acknowledged message's five-bit
// subtype in the low bits of one octet, then a spare octet.
func MessageTypeField(sub Subtype, ackBit bool) Field {
	v := uint8(sub) & 0x0f
	if ackBit {
		v |= 0x10
	}
	return Field{ID: FieldMessageType, Value: []byte{v, 0}}
}

// Transmission Indicator bits (Table 9.2.3.11-2), bit A is the most
// significant bit of the 16-bit map.
const (
	IndicatorNormalCall     uint16 = 1 << 15 // A
	IndicatorBroadcastGroup uint16 = 1 << 14 // B
	IndicatorSystemCall     uint16 = 1 << 13 // C
	IndicatorEmergencyCall  uint16 = 1 << 12 // D
	IndicatorImminentPeril  uint16 = 1 << 11 // E
)

// TransmissionIndicatorField codes §9.2.3.11.
func TransmissionIndicatorField(bits uint16) Field {
	return Field{ID: FieldTransmissionIndicator, Value: binary.BigEndian.AppendUint16(nil, bits)}
}

// Source values (§9.2.3.12).
const (
	SourceParticipant    uint16 = 0
	SourceParticipating  uint16 = 1
	SourceControlling    uint16 = 2
	SourceNonControlling uint16 = 3
)

// SourceField codes §9.2.3.12.
func SourceField(src uint16) Field {
	return Field{ID: FieldSource, Value: binary.BigEndian.AppendUint16(nil, src)}
}

// AudioSSRCField codes §9.2.3.16: length 6 = SSRC plus two spare octets.
func AudioSSRCField(ssrc uint32) Field {
	return Field{ID: FieldAudioSSRCOfTransmitting, Value: append(binary.BigEndian.AppendUint32(nil, ssrc), 0, 0)}
}

// VideoSSRCField codes §9.2.3.23: length 6 = SSRC plus two spare octets.
func VideoSSRCField(ssrc uint32) Field {
	return Field{ID: FieldVideoSSRCOfTransmitting, Value: append(binary.BigEndian.AppendUint32(nil, ssrc), 0, 0)}
}

// MessageNameField codes §9.2.3.18: the acknowledged message set name
// in four octets plus two spare octets (length 6).
func MessageNameField(n Name) Field {
	return Field{ID: FieldMessageName, Value: append([]byte(n), 0, 0)}
}

// ── decoded accessors ───────────────────────────────────────────────────

// Priority returns the Transmission Priority value, if present.
func (m Message) Priority() (uint8, bool) {
	v, ok := m.First(FieldTransmissionPriority)
	if !ok || len(v) < 1 {
		return 0, false
	}
	return v[0], true
}

// Duration returns the granted duration in seconds, if present.
func (m Message) Duration() (uint16, bool) {
	v, ok := m.First(FieldDuration)
	if !ok || len(v) < 2 {
		return 0, false
	}
	return binary.BigEndian.Uint16(v), true
}

// RejectCause returns the cause and phrase, if present.
func (m Message) RejectCause() (uint16, string, bool) {
	v, ok := m.First(FieldRejectCause)
	if !ok || len(v) < 2 {
		return 0, "", false
	}
	return binary.BigEndian.Uint16(v), string(v[2:]), true
}

// VideoSSRC returns the Video SSRC of the Transmitting User, if present.
func (m Message) VideoSSRC() (uint32, bool) {
	v, ok := m.First(FieldVideoSSRCOfTransmitting)
	if !ok || len(v) < 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32(v), true
}

// TransmittingUser returns the User Id of the Transmitting User, if present.
func (m Message) TransmittingUser() (string, bool) {
	v, ok := m.First(FieldTransmittingUserID)
	return string(v), ok
}

// Transmission Rejected causes (§9.2.6.2).
const (
	RejectTransmissionLimitReached uint16 = 1
	RejectInternalServerError      uint16 = 2
	RejectOnlyOneParticipant       uint16 = 3
	RejectRetryAfterNotExpired     uint16 = 4
	RejectReceiveOnly              uint16 = 5
	RejectNoResources              uint16 = 6
	RejectOtherReason              uint16 = 255
)

// Transmission Revoked causes (§9.2.10.2).
const (
	RevokeOnlyOneClient       uint16 = 1
	RevokeMediaBurstTooLong   uint16 = 2
	RevokeNoPermission        uint16 = 3
	RevokeMediaBurstPreempted uint16 = 4
	RevokeTerminateRTPStream  uint16 = 5
	RevokeNoResources         uint16 = 6
	RevokeQueueTransmission   uint16 = 7
	RevokeNoReceivingParty    uint16 = 8
	RevokeOtherReason         uint16 = 255
)

// ── message constructors ────────────────────────────────────────────────

// NewTransmissionRequest builds §9.2.4 (MCV0 subtype 0) with the
// Transmission Priority and Transmission Indicator fields.
func NewTransmissionRequest(ssrc uint32, priority uint8, indicator uint16) Message {
	return Message{Name: NameClientToServer, Subtype: TransmissionRequest, SSRC: ssrc,
		Fields: []Field{TransmissionPriorityField(priority), TransmissionIndicatorField(indicator)}}
}

// NewTransmissionGranted builds §9.2.5 (MCV1 subtype 0): Duration, the
// Video SSRC the transmitter shall use, the granted priority and the
// indicator; ack may be required (Table 9.2.2.1-2 x-bit).
func NewTransmissionGranted(ssrc uint32, duration uint16, videoSSRC uint32, priority uint8, indicator uint16, ack bool) Message {
	return Message{Name: NameServerToClient, Subtype: TransmissionGranted, AckRequired: ack, SSRC: ssrc,
		Fields: []Field{DurationField(duration), VideoSSRCField(videoSSRC), TransmissionPriorityField(priority), TransmissionIndicatorField(indicator)}}
}

// NewTransmissionRejected builds §9.2.6 (MCV1 subtype 1).
func NewTransmissionRejected(ssrc uint32, cause uint16, phrase string, indicator uint16, ack bool) Message {
	return Message{Name: NameServerToClient, Subtype: TransmissionRejected, AckRequired: ack, SSRC: ssrc,
		Fields: []Field{RejectCauseField(cause, phrase), TransmissionIndicatorField(indicator)}}
}

// NewTransmissionRelease builds §9.2.7 (MCV0 subtype 2).
func NewTransmissionRelease(ssrc uint32, indicator uint16) Message {
	return Message{Name: NameClientToServer, Subtype: TransmissionRelease, SSRC: ssrc, Fields: []Field{TransmissionIndicatorField(indicator)}}
}

// NewTransmissionRevoked builds §9.2.10 (MCV1 subtype 4).
func NewTransmissionRevoked(ssrc uint32, cause uint16, indicator uint16, ack bool) Message {
	return Message{Name: NameServerToClient, Subtype: TransmissionRevoked, AckRequired: ack, SSRC: ssrc,
		Fields: []Field{RejectCauseField(cause, ""), TransmissionIndicatorField(indicator)}}
}

// NewTransmissionIdle builds §9.2.30 (MCV1 subtype 15).
func NewTransmissionIdle(ssrc uint32, seq uint16, indicator uint16, ack bool) Message {
	return Message{Name: NameServerToClient, Subtype: TransmissionIdle, AckRequired: ack, SSRC: ssrc,
		Fields: []Field{MessageSequenceNumberField(seq), TransmissionIndicatorField(indicator)}}
}

// NewMediaTransmissionNotification builds §9.2.13 (MCV1 subtype 6).
func NewMediaTransmissionNotification(ssrc uint32, transmitter string, videoSSRC uint32, permitted bool, indicator uint16, ack bool) Message {
	return Message{Name: NameServerToClient, Subtype: MediaTransmissionNotification, AckRequired: ack, SSRC: ssrc,
		Fields: []Field{TransmittingUserIDField(transmitter), VideoSSRCField(videoSSRC), PermissionToRequestField(permitted), TransmissionIndicatorField(indicator)}}
}

// NewTransmissionEndRequest builds §9.2.20 (MCV2 subtype 0).
func NewTransmissionEndRequest(ssrc uint32, transmitter string, videoSSRC uint32, cause uint16, ack bool) Message {
	return Message{Name: NameBoth, Subtype: TransmissionEndRequest, AckRequired: ack, SSRC: ssrc,
		Fields: []Field{TransmittingUserIDField(transmitter), VideoSSRCField(videoSSRC), RejectCauseField(cause, "")}}
}

// NewTransmissionEndResponse builds §9.2.21 (MCV2 subtype 1).
func NewTransmissionEndResponse(ssrc uint32, transmitter string, videoSSRC uint32, ack bool) Message {
	return Message{Name: NameBoth, Subtype: TransmissionEndResponse, AckRequired: ack, SSRC: ssrc,
		Fields: []Field{TransmittingUserIDField(transmitter), VideoSSRCField(videoSSRC)}}
}

// NewTransmissionEndNotify builds §9.2.29 (MCV1 subtype 14).
func NewTransmissionEndNotify(ssrc uint32, transmitter string, videoSSRC uint32) Message {
	return Message{Name: NameServerToClient, Subtype: TransmissionEndNotify, SSRC: ssrc,
		Fields: []Field{TransmittingUserIDField(transmitter), VideoSSRCField(videoSSRC)}}
}

// NewTransmissionControlAck builds §9.2.31 (MCV2 subtype 4) acknowledging
// the message identified by name and subtype.
func NewTransmissionControlAck(ssrc uint32, source uint16, acked Message) Message {
	return Message{Name: NameBoth, Subtype: TransmissionControlAck, SSRC: ssrc,
		Fields: []Field{SourceField(source), MessageNameField(acked.Name), MessageTypeField(acked.Subtype, acked.AckRequired)}}
}

// String names the message for logs.
func (m Message) String() string {
	names := map[Name]map[Subtype]string{
		NameClientToServer: {TransmissionRequest: "Transmission Request", TransmissionRelease: "Transmission Release", QueuePositionRequest: "Queue Position Request", ReceiveMediaRequest: "Receive media request", RemoteTransmissionRequest: "Remote Transmission request", RemoteTransmissionCancelReque: "Remote Transmission cancel request"},
		NameServerToClient: {TransmissionGranted: "Transmission Granted", TransmissionRejected: "Transmission Rejected", TransmissionArbitrationTaken: "Transmission Arbitration Taken", TransmissionArbitrationReleased: "Transmission Arbitration Released", TransmissionRevoked: "Transmission Revoked", QueuePositionInfo: "Queue Position Info", MediaTransmissionNotification: "Media transmission notification", ReceiveMediaResponse: "Receive media response", MediaReceptionNotification: "Media reception notification", TransmissionCancelRequestNotify: "Transmission cancel request notify", RemoteTransmissionResponse: "Remote Transmission response", RemoteTransmissionCancelRespons: "Remote Transmission cancel response", MediaReceptionOverrideNotify: "Media reception override notification", TransmissionEndNotify: "Transmission end notify", TransmissionIdle: "Transmission idle"},
		NameBoth:           {TransmissionEndRequest: "Transmission end request", TransmissionEndResponse: "Transmission end response", MediaReceptionEndRequest: "Media reception end request", MediaReceptionEndRespons: "Media reception end response", TransmissionControlAck: "Transmission control ack"},
	}
	if n, ok := names[m.Name][m.Subtype]; ok {
		return n
	}
	return fmt.Sprintf("%s subtype %d", string(m.Name), m.Subtype)
}
