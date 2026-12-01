// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset037

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// Subset-037-3 v4.1.4 clause 6.3.2 applies the Subset-098 ALE Class D
// packetisation to ETCS and ATO FRMCS communication functions.
const (
	ALEHeaderSize         = 10
	ALEMaxUserData        = 65000
	ALEVersion1           = 1
	ApplicationETCS uint8 = 0x10
	ApplicationATO  uint8 = 0x30
)

type ALEPacketType uint8

const (
	ALEAU1        ALEPacketType = 1
	ALEAU2        ALEPacketType = 2
	ALEData       ALEPacketType = 3
	ALEDisconnect ALEPacketType = 4
)

type ALEHeader struct {
	Version         uint8
	ApplicationType uint8
	TSequence       uint16
	NormalLink      bool
	PacketType      ALEPacketType
}

type ALEPacket struct {
	Header   ALEHeader
	UserData []byte
}

var (
	ErrALEShort      = errors.New("subset037: ALEPKT too short")
	ErrALELength     = errors.New("subset037: invalid ALEPKT length")
	ErrALEChecksum   = errors.New("subset037: invalid ALEPKT FCS-16")
	ErrALEPacketType = errors.New("subset037: invalid ALEPKT type for Class D")
	ErrALESequence   = errors.New("subset037: invalid ALE transport sequence")
	ErrCFMState      = errors.New("subset037: primitive not valid in current CFM state")
)

// MarshalBinary emits the ten-octet ALEPKT header and payload from
// Subset-098 clause 6.4.5, as selected by Subset-037-3 table 8.
func (p ALEPacket) MarshalBinary() ([]byte, error) {
	if len(p.UserData) > ALEMaxUserData {
		return nil, fmt.Errorf("subset037: ALE user data %d exceeds %d", len(p.UserData), ALEMaxUserData)
	}
	if !validALEType(p.Header.PacketType) {
		return nil, ErrALEPacketType
	}
	out := make([]byte, ALEHeaderSize+len(p.UserData))
	// Packet Length excludes the Packet Length field itself.
	binary.BigEndian.PutUint16(out[0:2], uint16(len(out)-2))
	out[2] = p.Header.Version
	out[3] = p.Header.ApplicationType
	binary.BigEndian.PutUint16(out[4:6], p.Header.TSequence)
	if p.Header.NormalLink {
		out[6] = 1
	}
	out[7] = byte(p.Header.PacketType)
	binary.BigEndian.PutUint16(out[8:10], aleFCS16(out[:8]))
	copy(out[ALEHeaderSize:], p.UserData)
	return out, nil
}

func ParseALE(raw []byte) (ALEPacket, int, error) {
	if len(raw) < ALEHeaderSize {
		return ALEPacket{}, 0, ErrALEShort
	}
	total := int(binary.BigEndian.Uint16(raw[:2])) + 2
	if total < ALEHeaderSize || total > len(raw) {
		return ALEPacket{}, 0, ErrALELength
	}
	if got, want := binary.BigEndian.Uint16(raw[8:10]), aleFCS16(raw[:8]); got != want {
		return ALEPacket{}, 0, fmt.Errorf("%w: got=%04x want=%04x", ErrALEChecksum, got, want)
	}
	typ := ALEPacketType(raw[7])
	if !validALEType(typ) {
		return ALEPacket{}, 0, ErrALEPacketType
	}
	return ALEPacket{Header: ALEHeader{
		Version: raw[2], ApplicationType: raw[3],
		TSequence:  binary.BigEndian.Uint16(raw[4:6]),
		NormalLink: raw[6] == 1, PacketType: typ,
	}, UserData: append([]byte(nil), raw[ALEHeaderSize:total]...)}, total, nil
}

func ReadALE(r io.Reader) (ALEPacket, error) {
	var length [2]byte
	if _, err := io.ReadFull(r, length[:]); err != nil {
		return ALEPacket{}, err
	}
	total := int(binary.BigEndian.Uint16(length[:])) + 2
	if total < ALEHeaderSize || total > ALEHeaderSize+ALEMaxUserData {
		return ALEPacket{}, ErrALELength
	}
	raw := make([]byte, total)
	copy(raw[:2], length[:])
	if _, err := io.ReadFull(r, raw[2:]); err != nil {
		return ALEPacket{}, err
	}
	p, _, err := ParseALE(raw)
	return p, err
}

func validALEType(t ALEPacketType) bool {
	return t >= ALEAU1 && t <= ALEDisconnect
}

// aleFCS16 is CRC-CCITT-FALSE (poly 0x1021, init 0xffff, no final
// complement), matching Subset-098 table 14 published vectors.
func aleFCS16(data []byte) uint16 {
	crc := uint16(0xffff)
	for _, octet := range data {
		crc ^= uint16(octet) << 8
		for bit := 0; bit < 8; bit++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

type ALEConnectInfo struct {
	CallingETCSID  uint32
	CalledETCSID   uint32
	ClassOfService uint8
}

func (c ALEConnectInfo) MarshalBinary() []byte {
	out := make([]byte, 9)
	binary.BigEndian.PutUint32(out[0:4], c.CallingETCSID)
	binary.BigEndian.PutUint32(out[4:8], c.CalledETCSID)
	out[8] = c.ClassOfService
	return out
}

func ParseALEConnectInfo(raw []byte) (ALEConnectInfo, error) {
	if len(raw) < 9 {
		return ALEConnectInfo{}, ErrALEShort
	}
	return ALEConnectInfo{
		CallingETCSID:  binary.BigEndian.Uint32(raw[0:4]),
		CalledETCSID:   binary.BigEndian.Uint32(raw[4:8]),
		ClassOfService: raw[8],
	}, nil
}

type TransportSequenceGuard struct {
	initialised bool
	last        uint16
}

func (g *TransportSequenceGuard) Accept(packet ALEPacket) error {
	if packet.Header.PacketType == ALEAU1 || packet.Header.PacketType == ALEAU2 {
		if packet.Header.TSequence != 0 {
			return ErrALESequence
		}
		g.initialised, g.last = true, 0
		return nil
	}
	if !g.initialised {
		return ErrALESequence
	}
	want := g.last + 1
	if packet.Header.TSequence != want {
		return fmt.Errorf("%w: got=%d want=%d", ErrALESequence, packet.Header.TSequence, want)
	}
	g.last = packet.Header.TSequence
	return nil
}

type CFMState string

const (
	CFMIdle             CFMState = "idle"
	CFMOpening          CFMState = "opening"
	CFMAwaitingResponse CFMState = "awaiting-response"
	CFMEstablished      CFMState = "established"
	CFMReleasing        CFMState = "releasing"
	CFMFailed           CFMState = "failed"
)

type CFMRole uint8

const (
	CFMInitiator CFMRole = iota
	CFMResponder
)

type DisconnectReason uint8

const (
	DisconnectNormal     DisconnectReason = 0
	DisconnectPersistent DisconnectReason = 1
	DisconnectTemporary  DisconnectReason = 2
)

// CFMConnection models the Subset-037-3 clause 6.4.3 primitive ordering.
// Socket/TLS ownership stays with the service so certificates and FRMCS API
// session lifecycle remain explicit deployment inputs.
type CFMConnection struct {
	mu              sync.Mutex
	TCEPID          string
	Role            CFMRole
	State           CFMState
	Version         uint8
	ApplicationType uint8
	CallingETCSID   uint32
	CalledETCSID    uint32
	Deadline        time.Time
	CED             time.Duration
	txSequence      uint16
	rxGuard         TransportSequenceGuard
}

func NewCFMConnection(tcepid string, role CFMRole, applicationType uint8) *CFMConnection {
	return &CFMConnection{TCEPID: tcepid, Role: role, State: CFMIdle, Version: ALEVersion1, ApplicationType: applicationType, CED: 5 * time.Second}
}

// ConnectRequest applies T-CONNECT.request and produces the AU1 ALEPKT. AU1
// is opaque user data supplied by the Subset-037-2 Safety Functional Module
// for ETCS; ATO normally supplies no safety-layer payload.
func (c *CFMConnection) ConnectRequest(now time.Time, calling, called uint32, au1 []byte) (ALEPacket, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Role != CFMInitiator || c.State != CFMIdle {
		return ALEPacket{}, ErrCFMState
	}
	c.CallingETCSID, c.CalledETCSID = calling, called
	c.State, c.Deadline, c.txSequence = CFMOpening, now.Add(c.CED), 0
	info := ALEConnectInfo{CallingETCSID: calling, CalledETCSID: called, ClassOfService: 4}.MarshalBinary()
	return c.packet(ALEAU1, append(info, au1...)), nil
}

// ReceiveAU1 applies T-COM.Start/T-CONNECT.indication on the responder.
func (c *CFMConnection) ReceiveAU1(now time.Time, packet ALEPacket) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Role != CFMResponder || c.State != CFMIdle || packet.Header.PacketType != ALEAU1 {
		return nil, ErrCFMState
	}
	if err := c.rxGuard.Accept(packet); err != nil {
		return nil, err
	}
	info, err := ParseALEConnectInfo(packet.UserData)
	if err != nil {
		return nil, err
	}
	c.CallingETCSID, c.CalledETCSID = info.CallingETCSID, info.CalledETCSID
	c.State, c.Deadline, c.txSequence = CFMAwaitingResponse, now.Add(c.CED), 0
	return append([]byte(nil), packet.UserData[9:]...), nil
}

// ConnectResponse applies T-CONNECT.response/T-COM.StartAck and emits AU2.
func (c *CFMConnection) ConnectResponse(respondingETCSID uint32, au2 []byte) (ALEPacket, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Role != CFMResponder || c.State != CFMAwaitingResponse {
		return ALEPacket{}, ErrCFMState
	}
	c.State, c.Deadline = CFMEstablished, time.Time{}
	body := make([]byte, 4, 4+len(au2))
	binary.BigEndian.PutUint32(body, respondingETCSID)
	body = append(body, au2...)
	return c.packet(ALEAU2, body), nil
}

// ReceiveAU2 applies T-CONNECT.confirm on the initiator.
func (c *CFMConnection) ReceiveAU2(packet ALEPacket) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Role != CFMInitiator || c.State != CFMOpening || packet.Header.PacketType != ALEAU2 || len(packet.UserData) < 4 {
		return nil, ErrCFMState
	}
	if err := c.rxGuard.Accept(packet); err != nil {
		return nil, err
	}
	c.State, c.Deadline = CFMEstablished, time.Time{}
	return append([]byte(nil), packet.UserData[4:]...), nil
}

func (c *CFMConnection) DataRequest(data []byte) (ALEPacket, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.State != CFMEstablished {
		return ALEPacket{}, ErrCFMState
	}
	c.txSequence++
	return c.packet(ALEData, data), nil
}

func (c *CFMConnection) ReceiveData(packet ALEPacket) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.State != CFMEstablished || packet.Header.PacketType != ALEData {
		return nil, ErrCFMState
	}
	if err := c.rxGuard.Accept(packet); err != nil {
		return nil, err
	}
	return append([]byte(nil), packet.UserData...), nil
}

func (c *CFMConnection) DisconnectRequest(userData []byte) (ALEPacket, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.State != CFMOpening && c.State != CFMAwaitingResponse && c.State != CFMEstablished {
		return ALEPacket{}, ErrCFMState
	}
	c.txSequence++
	c.State = CFMReleasing
	return c.packet(ALEDisconnect, userData), nil
}

func (c *CFMConnection) ReceiveDisconnect(packet ALEPacket) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if packet.Header.PacketType != ALEDisconnect {
		return nil, ErrCFMState
	}
	if err := c.rxGuard.Accept(packet); err != nil {
		return nil, err
	}
	c.State, c.Deadline = CFMIdle, time.Time{}
	return append([]byte(nil), packet.UserData...), nil
}

func (c *CFMConnection) CheckDeadline(now time.Time) (DisconnectReason, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if (c.State == CFMOpening || c.State == CFMAwaitingResponse) && !c.Deadline.IsZero() && !now.Before(c.Deadline) {
		c.State, c.Deadline = CFMFailed, time.Time{}
		return DisconnectTemporary, true
	}
	return DisconnectNormal, false
}

func (c *CFMConnection) packet(typ ALEPacketType, data []byte) ALEPacket {
	return ALEPacket{Header: ALEHeader{
		Version: c.Version, ApplicationType: c.ApplicationType,
		TSequence: c.txSequence, NormalLink: true, PacketType: typ,
	}, UserData: append([]byte(nil), data...)}
}
