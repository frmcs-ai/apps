// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset037

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Deprecated compatibility envelope.
//
// PDUType and the PDU helpers below predate the standards-backed ALEPacket
// implementation in ale.go. Subset-037-3 does not define this UDP header or
// these numeric types. They remain temporarily to keep older bench callers
// buildable while those callers migrate to ALEPacket over the TCP/TLS CFM.
// Do not use this envelope as Subset-037-3 conformance evidence.
//
// PDUType is the compatibility envelope's one-byte type field.
type PDUType uint8

const (
	PDUConnect    PDUType = 0x01 // Connection request
	PDUConnectAck PDUType = 0x02 // Connection confirmation
	PDUDisconnect PDUType = 0x03 // Disconnect request
	PDUAbort      PDUType = 0x04 // Abort
	PDUData       PDUType = 0x10 // Normal-priority application data
	PDUHPData     PDUType = 0x11 // High-priority application data
	PDUKeepAlive  PDUType = 0x20 // Keep-alive (heartbeat)
)

func (p PDUType) String() string {
	switch p {
	case PDUConnect:
		return "CONNECT"
	case PDUConnectAck:
		return "CONNECT_ACK"
	case PDUDisconnect:
		return "DISCONNECT"
	case PDUAbort:
		return "ABORT"
	case PDUData:
		return "DATA"
	case PDUHPData:
		return "HP_DATA"
	case PDUKeepAlive:
		return "KEEPALIVE"
	}
	return fmt.Sprintf("UNK(0x%02X)", uint8(p))
}

// Header is the Subset-037-3 PDU header.
//
//	+----------+-----------+-----------+------------------+
//	|  Type    |  Reserved |   Length  | Sequence Number  |
//	|  1 byte  |  1 byte   |  2 bytes  |     4 bytes      |
//	+----------+-----------+-----------+------------------+
//
// Length is the length of Payload, in bytes (big-endian). Sequence
// numbers are independent in each direction; the ETCS peer increments
// on each outbound PDU.
type Header struct {
	Type  PDUType
	Flags uint8  // Reserved for future use (carries QoS flags in §4.1)
	SeqNo uint32 // Per-direction monotonic counter
}

// HeaderSize is the on-wire size of Header + the Length field.
const HeaderSize = 1 + 1 + 2 + 4

// PDU is a fully framed Subset-037-3 PDU.
type PDU struct {
	Header  Header
	Payload []byte
}

// Encode serialises a PDU for transmission.
func (p PDU) Encode() []byte {
	size := HeaderSize + len(p.Payload)
	if size > 0xFFFF+HeaderSize {
		// Length field is 16-bit; ETCS PDUs are small by design.
		return nil
	}
	out := make([]byte, size)
	out[0] = byte(p.Header.Type)
	out[1] = p.Header.Flags
	binary.BigEndian.PutUint16(out[2:4], uint16(len(p.Payload)))
	binary.BigEndian.PutUint32(out[4:8], p.Header.SeqNo)
	copy(out[HeaderSize:], p.Payload)
	return out
}

// Decode parses one PDU from raw. Returns the PDU and the number of
// bytes consumed, so callers can loop over a stream of frames.
func Decode(raw []byte) (PDU, int, error) {
	if len(raw) < HeaderSize {
		return PDU{}, 0, fmt.Errorf("subset037: frame too short (%d < %d)", len(raw), HeaderSize)
	}
	length := int(binary.BigEndian.Uint16(raw[2:4]))
	total := HeaderSize + length
	if len(raw) < total {
		return PDU{}, 0, fmt.Errorf("subset037: truncated payload (need %d, have %d)", total, len(raw))
	}
	payload := make([]byte, length)
	copy(payload, raw[HeaderSize:total])
	return PDU{
		Header: Header{
			Type:  PDUType(raw[0]),
			Flags: raw[1],
			SeqNo: binary.BigEndian.Uint32(raw[4:8]),
		},
		Payload: payload,
	}, total, nil
}

// IsData reports whether the PDU carries application payload (DATA
// or HP_DATA).
func (p PDU) IsData() bool {
	return p.Header.Type == PDUData || p.Header.Type == PDUHPData
}

// ConnectRequest is the body of a CONNECT PDU — §4.2 defines it as a
// small structured payload with the caller identity and a protocol-
// version field. We capture the minimum needed for FRMCS sessions.
type ConnectRequest struct {
	EtcsID       uint32 // Caller ETCS ID (per infrastructure manager plan)
	PeerEtcsID   uint32 // Callee ETCS ID
	ProtocolVer  uint16 // Subset-037-3 protocol version
	PriorityMask uint8  // Flags indicating HP support etc.
}

// Encode marshals a ConnectRequest body.
func (c ConnectRequest) Encode() []byte {
	out := make([]byte, 11)
	binary.BigEndian.PutUint32(out[0:4], c.EtcsID)
	binary.BigEndian.PutUint32(out[4:8], c.PeerEtcsID)
	binary.BigEndian.PutUint16(out[8:10], c.ProtocolVer)
	out[10] = c.PriorityMask
	return out
}

// DecodeConnectRequest unmarshals a CONNECT PDU body.
func DecodeConnectRequest(buf []byte) (ConnectRequest, error) {
	if len(buf) < 11 {
		return ConnectRequest{}, errors.New("subset037: CONNECT body too short")
	}
	return ConnectRequest{
		EtcsID:       binary.BigEndian.Uint32(buf[0:4]),
		PeerEtcsID:   binary.BigEndian.Uint32(buf[4:8]),
		ProtocolVer:  binary.BigEndian.Uint16(buf[8:10]),
		PriorityMask: buf[10],
	}, nil
}

// DisconnectCause captures the ETCS-defined reasons for disconnect
// (§4.3.2 Cause codes). Only the core subset is enumerated.
type DisconnectCause uint8

const (
	CauseNormal          DisconnectCause = 0x00
	CausePeerUnreachable DisconnectCause = 0x01
	CauseProtocolError   DisconnectCause = 0x02
	CauseAuthFailure     DisconnectCause = 0x03
	CauseUnspecified     DisconnectCause = 0xFF
)

// DisconnectBody is the payload of a DISCONNECT / ABORT PDU —
// single-byte cause code followed by optional vendor diagnostic.
type DisconnectBody struct {
	Cause      DisconnectCause
	Diagnostic []byte
}

// Encode marshals a DisconnectBody.
func (d DisconnectBody) Encode() []byte {
	out := make([]byte, 1+len(d.Diagnostic))
	out[0] = byte(d.Cause)
	copy(out[1:], d.Diagnostic)
	return out
}

// DecodeDisconnectBody unmarshals a DISCONNECT / ABORT body.
func DecodeDisconnectBody(buf []byte) (DisconnectBody, error) {
	if len(buf) < 1 {
		return DisconnectBody{}, errors.New("subset037: DISCONNECT body missing cause byte")
	}
	return DisconnectBody{
		Cause:      DisconnectCause(buf[0]),
		Diagnostic: append([]byte(nil), buf[1:]...),
	}, nil
}
