// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcpttfloor implements the RTCP APP wire format used by the
// 3GPP TS 24.380 MCPTT floor-control protocol.
package mcpttfloor

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	rtcpVersion = 2
	rtcpAPP     = 204
	appName     = "MCPT"
)

// Subtype is the five-bit RTCP APP subtype from TS 24.380 table 8.2.2.1-1.
type Subtype uint8

const (
	FloorRequest              Subtype = 0
	FloorGranted              Subtype = 1
	FloorTaken                Subtype = 2
	FloorDeny                 Subtype = 3
	FloorRelease              Subtype = 4
	FloorIdle                 Subtype = 5
	FloorRevoke               Subtype = 6
	FloorRevokeRequest        Subtype = 7
	FloorQueuePositionRequest Subtype = 8
	FloorQueuePositionInfo    Subtype = 9
	FloorAck                  Subtype = 10
	UnicastMediaFlowControl   Subtype = 11
	QueuedFloorRequests       Subtype = 14
	FloorReleaseMultiTalker   Subtype = 15
)

// Base removes the acknowledgement-required bit used by the message types
// marked "x" in table 8.2.2.1-1.
func (s Subtype) Base() Subtype { return s & 0x0f }

// FieldID identifies an application-specific field (table 8.2.3.1-2).
type FieldID uint8

const (
	FieldFloorPriority       FieldID = 0
	FieldDuration            FieldID = 1
	FieldRejectCause         FieldID = 2
	FieldQueueInfo           FieldID = 3
	FieldGrantedIdentity     FieldID = 4
	FieldPermission          FieldID = 5
	FieldUserID              FieldID = 6
	FieldQueueSize           FieldID = 7
	FieldMessageSequence     FieldID = 8
	FieldQueuedUserID        FieldID = 9
	FieldSource              FieldID = 10
	FieldTrackInfo           FieldID = 11
	FieldMessageType         FieldID = 12
	FieldFloorIndicator      FieldID = 13
	FieldGrantedAudioSSRC    FieldID = 14
	FieldListGrantedUsers    FieldID = 15
	FieldListSSRCs           FieldID = 16
	FieldFunctionalAlias     FieldID = 17
	FieldListAliases         FieldID = 18
	FieldLocation            FieldID = 19
	FieldListLocations       FieldID = 20
	FieldQueuedPurpose       FieldID = 21
	FieldListQueuedUsers     FieldID = 22
	FieldResponseState       FieldID = 23
	FieldMediaFlowControl    FieldID = 24
	FieldRevokeRequestUserID FieldID = 25
)

// Field is one TS 24.380 application-specific data field. Value excludes the
// field identifier, encoded length, and alignment padding.
type Field struct {
	ID    FieldID
	Value []byte
}

// Message is one RTCP APP MCPT floor-control packet's decoded content
// (clauses 8.1.2/8.1.3). This type and MarshalBinary/Parse describe
// only that content; they never decide whether it travels protected.
// Protection is applied in this same package by MarshalSecure/
// ParseSecure (secure.go), which wrap this format in SRTCP
// AEAD_AES_128_GCM under the same crypto session (master key, salt
// and MKI) as the media stream floor control accompanies (TS 33.180
// clause 7.6: floor and transmission control protected by SRTCP under
// the PCK/GMK). mcxsip/mcpttsrv calls MarshalSecure/ParseSecure for
// every floor packet on a call whose media is end-to-end keyed, and
// refuses — rather than falling back to this cleartext form — to send
// or accept floor control on such a call when no SRTCP context is
// available.
type Message struct {
	Subtype     Subtype
	AckRequired bool
	SSRC        uint32
	Fields      []Field
}

var (
	ErrShortPacket = errors.New("mcpttfloor: packet too short")
	ErrNotMCPT     = errors.New("mcpttfloor: not an MCPT RTCP APP packet")
)

// MarshalBinary serialises one RTCP APP packet per clauses 8.1.2 and 8.1.3.
func (m Message) MarshalBinary() ([]byte, error) {
	sub := uint8(m.Subtype) & 0x0f
	if m.AckRequired {
		sub |= 0x10
	}
	out := make([]byte, 12)
	out[0] = byte(rtcpVersion<<6) | sub
	out[1] = rtcpAPP
	binary.BigEndian.PutUint32(out[4:8], m.SSRC)
	copy(out[8:12], appName)
	for _, f := range m.Fields {
		if len(f.Value) > 0xffff {
			return nil, fmt.Errorf("mcpttfloor: field %d is too large", f.ID)
		}
		start := len(out)
		out = append(out, byte(f.ID))
		if f.ID < 192 {
			if len(f.Value) > 255 {
				return nil, fmt.Errorf("mcpttfloor: field %d exceeds one-byte length", f.ID)
			}
			out = append(out, byte(len(f.Value)))
		} else {
			out = append(out, 0, 0)
			binary.BigEndian.PutUint16(out[len(out)-2:], uint16(len(f.Value)))
		}
		out = append(out, f.Value...)
		for (len(out)-start)%4 != 0 {
			out = append(out, 0)
		}
	}
	if len(out)%4 != 0 {
		return nil, errors.New("mcpttfloor: internal alignment error")
	}
	wordsMinusOne := len(out)/4 - 1
	if wordsMinusOne > 0xffff {
		return nil, errors.New("mcpttfloor: packet too large")
	}
	binary.BigEndian.PutUint16(out[2:4], uint16(wordsMinusOne))
	return out, nil
}

// Parse decodes one RTCP APP MCPT packet and ignores syntactically valid
// unknown fields as required by clause 8.1.4.
func Parse(raw []byte) (Message, error) {
	if len(raw) < 12 {
		return Message{}, ErrShortPacket
	}
	if raw[0]>>6 != rtcpVersion || raw[1] != rtcpAPP || string(raw[8:12]) != appName {
		return Message{}, ErrNotMCPT
	}
	packetLen := (int(binary.BigEndian.Uint16(raw[2:4])) + 1) * 4
	if packetLen < 12 || packetLen > len(raw) {
		return Message{}, fmt.Errorf("mcpttfloor: invalid RTCP length %d for %d bytes", packetLen, len(raw))
	}
	wireSubtype := raw[0] & 0x1f
	m := Message{
		Subtype:     Subtype(wireSubtype & 0x0f),
		AckRequired: wireSubtype&0x10 != 0,
		SSRC:        binary.BigEndian.Uint32(raw[4:8]),
	}
	for off := 12; off < packetLen; {
		start := off
		id := FieldID(raw[off])
		off++
		var n int
		if id < 192 {
			if off >= packetLen {
				return Message{}, ErrShortPacket
			}
			n = int(raw[off])
			off++
		} else {
			if off+2 > packetLen {
				return Message{}, ErrShortPacket
			}
			n = int(binary.BigEndian.Uint16(raw[off : off+2]))
			off += 2
		}
		if off+n > packetLen {
			return Message{}, fmt.Errorf("mcpttfloor: truncated field %d", id)
		}
		m.Fields = append(m.Fields, Field{ID: id, Value: append([]byte(nil), raw[off:off+n]...)})
		off += n
		for (off-start)%4 != 0 {
			off++
			if off > packetLen {
				return Message{}, ErrShortPacket
			}
		}
	}
	return m, nil
}

// First returns the first field with id.
func (m Message) First(id FieldID) ([]byte, bool) {
	for _, f := range m.Fields {
		if f.ID == id {
			return f.Value, true
		}
	}
	return nil, false
}

func FloorPriorityField(priority uint8) Field {
	return Field{ID: FieldFloorPriority, Value: []byte{priority, 0}}
}

func DurationField(seconds uint16) Field {
	v := make([]byte, 2)
	binary.BigEndian.PutUint16(v, seconds)
	return Field{ID: FieldDuration, Value: v}
}

func RejectCauseField(cause uint16, phrase string) Field {
	v := make([]byte, 2, 2+len(phrase))
	binary.BigEndian.PutUint16(v, cause)
	v = append(v, []byte(phrase)...)
	return Field{ID: FieldRejectCause, Value: v}
}

func QueueInfoField(position, priority uint8) Field {
	return Field{ID: FieldQueueInfo, Value: []byte{position, priority}}
}

func StringField(id FieldID, value string) Field {
	return Field{ID: id, Value: []byte(value)}

}

func Uint16Field(id FieldID, value uint16) Field {
	v := make([]byte, 2)
	binary.BigEndian.PutUint16(v, value)
	return Field{ID: id, Value: v}
}

func GrantedAudioSSRCField(ssrc uint32) Field {
	v := make([]byte, 6)
	binary.BigEndian.PutUint32(v, ssrc)
	return Field{ID: FieldGrantedAudioSSRC, Value: v}
}

// Priority returns the requested/granted priority, defaulting to zero as
// specified by clause 8.2.3.2.
func (m Message) Priority() uint8 {
	if v, ok := m.First(FieldFloorPriority); ok && len(v) >= 1 {
		return v[0]
	}
	return 0
}

// MediaFlowResume reports the A-bit from clause 8.2.3.26.
func (m Message) MediaFlowResume() bool {
	if v, ok := m.First(FieldMediaFlowControl); ok && len(v) >= 1 {
		return v[0]&0x80 != 0
	}
	return false
}
