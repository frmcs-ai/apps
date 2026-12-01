// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/makemytechnology/mmt-mcx/mcpttfloor"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// MessageType identifies one off-network frame. See doc.go: this is
// this package's own transport framing, not a verified reproduction of
// a normative octet layout.
type MessageType uint8

const (
	// MsgGroupCallAnnouncement is the call-controlling peer's periodic
	// announcement (TS 24.379 clause 15 off-network group call): group
	// and call identity, who controls the call, and the emergency /
	// imminent-peril indication. Repeating it is what lets a client that
	// was not present at call setup discover an ongoing call.
	MsgGroupCallAnnouncement MessageType = 1
	// MsgGroupCallEnd is sent by the controller when the call is released.
	MsgGroupCallEnd MessageType = 2
	// MsgFloorControl carries one embedded TS 24.380 clause 8 floor
	// control message (mcpttfloor.Message), reused verbatim — see doc.go.
	MsgFloorControl MessageType = 3
	// MsgGroupCallProbe is reserved for active late-joiner discovery
	// (a joiner soliciting an immediate announcement instead of waiting
	// for the next periodic one). Not implemented — see doc.go.
	MsgGroupCallProbe MessageType = 4
	// MsgParticipantPresence is a lightweight beacon every non-
	// controlling participant broadcasts at the same cadence as the
	// controller's announcement. It carries no call-control assertion;
	// its only purpose is so participants learn of each other (not just
	// of the controller), which the controller-handover election needs
	// to pick the correct successor when the controller falls silent.
	// This is this package's own mechanism, not a reproduction of a
	// TS 24.379 clause 15 message — see doc.go.
	MsgParticipantPresence MessageType = 5
)

func (t MessageType) String() string {
	switch t {
	case MsgGroupCallAnnouncement:
		return "group-call-announcement"
	case MsgGroupCallEnd:
		return "group-call-end"
	case MsgFloorControl:
		return "floor-control"
	case MsgGroupCallProbe:
		return "group-call-probe"
	case MsgParticipantPresence:
		return "participant-presence"
	default:
		return fmt.Sprintf("unknown(%d)", uint8(t))
	}
}

const envelopeVersion = 1

// flag bits in the envelope header.
const (
	flagEmergency     = 1 << 0
	flagImminentPeril = 1 << 1
)

// Envelope is one off-network frame on the bearer. Every frame names the
// group and call it belongs to, who sent it, and who this sender
// currently believes controls the call — a participant that has not
// heard otherwise defers floor arbitration to ControllerID.
type Envelope struct {
	Type          MessageType
	GroupID       mcxid.MCServiceGroupID
	CallID        string
	Origin        mcxid.MCServiceID // the sending peer
	ControllerID  mcxid.MCServiceID // who the sender believes controls the call
	Seq           uint32
	Emergency     bool
	ImminentPeril bool
	Floor         *mcpttfloor.Message // required and only meaningful when Type == MsgFloorControl
}

var (
	// ErrShortFrame is returned by Unmarshal when raw is truncated.
	ErrShortFrame = errors.New("mcoffnet: frame too short")
	// ErrUnsupportedVersion is returned when the frame's version byte is
	// not one this build understands — never silently reinterpreted.
	ErrUnsupportedVersion = errors.New("mcoffnet: unsupported frame version")
)

// Validate enforces the fields every off-network frame must carry: no
// silent defaults on identity — an empty group, call or origin is a
// construction error, not sent as an empty string on the wire.
func (e *Envelope) Validate() error {
	if err := e.GroupID.Validate(); err != nil {
		return fmt.Errorf("mcoffnet: envelope: group id: %w", err)
	}
	if e.CallID == "" {
		return errors.New("mcoffnet: envelope: call id is required")
	}
	if err := e.Origin.Validate(); err != nil {
		return fmt.Errorf("mcoffnet: envelope: origin: %w", err)
	}
	if err := e.ControllerID.Validate(); err != nil {
		return fmt.Errorf("mcoffnet: envelope: controller id: %w", err)
	}
	switch e.Type {
	case MsgGroupCallAnnouncement, MsgGroupCallEnd, MsgGroupCallProbe, MsgParticipantPresence:
		if e.Floor != nil {
			return fmt.Errorf("mcoffnet: envelope: %s must not carry a floor message", e.Type)
		}
	case MsgFloorControl:
		if e.Floor == nil {
			return errors.New("mcoffnet: envelope: floor-control frame needs a floor message")
		}
	default:
		return fmt.Errorf("mcoffnet: envelope: unknown message type %d", e.Type)
	}
	return nil
}

func putString(out []byte, s string) ([]byte, error) {
	if len(s) > 0xff {
		return nil, fmt.Errorf("mcoffnet: field %q exceeds 255 bytes", s)
	}
	out = append(out, byte(len(s)))
	out = append(out, s...)
	return out, nil
}

func getString(raw []byte) (string, []byte, error) {
	if len(raw) < 1 {
		return "", nil, ErrShortFrame
	}
	n := int(raw[0])
	raw = raw[1:]
	if len(raw) < n {
		return "", nil, ErrShortFrame
	}
	return string(raw[:n]), raw[n:], nil
}

// MarshalBinary encodes the envelope. Layout: version(1) type(1) flags(1)
// seq(4) groupID(1+n) callID(1+n) origin(1+n) controller(1+n) then, for
// MsgFloorControl only, the embedded floor message's own
// mcpttfloor.MarshalBinary encoding prefixed by a uint16 length.
func (e *Envelope) MarshalBinary() ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	out := make([]byte, 0, 64)
	out = append(out, envelopeVersion, byte(e.Type))
	var flags byte
	if e.Emergency {
		flags |= flagEmergency
	}
	if e.ImminentPeril {
		flags |= flagImminentPeril
	}
	out = append(out, flags)
	seq := make([]byte, 4)
	binary.BigEndian.PutUint32(seq, e.Seq)
	out = append(out, seq...)
	var err error
	if out, err = putString(out, string(e.GroupID)); err != nil {
		return nil, err
	}
	if out, err = putString(out, e.CallID); err != nil {
		return nil, err
	}
	if out, err = putString(out, string(e.Origin)); err != nil {
		return nil, err
	}
	if out, err = putString(out, string(e.ControllerID)); err != nil {
		return nil, err
	}
	if e.Type == MsgFloorControl {
		fb, err := e.Floor.MarshalBinary()
		if err != nil {
			return nil, fmt.Errorf("mcoffnet: envelope: floor message: %w", err)
		}
		if len(fb) > 0xffff {
			return nil, errors.New("mcoffnet: envelope: floor message too large")
		}
		lb := make([]byte, 2)
		binary.BigEndian.PutUint16(lb, uint16(len(fb)))
		out = append(out, lb...)
		out = append(out, fb...)
	}
	return out, nil
}

// UnmarshalEnvelope decodes one frame produced by MarshalBinary.
func UnmarshalEnvelope(raw []byte) (*Envelope, error) {
	if len(raw) < 7 {
		return nil, ErrShortFrame
	}
	if raw[0] != envelopeVersion {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedVersion, raw[0])
	}
	e := &Envelope{Type: MessageType(raw[1])}
	flags := raw[2]
	e.Emergency = flags&flagEmergency != 0
	e.ImminentPeril = flags&flagImminentPeril != 0
	e.Seq = binary.BigEndian.Uint32(raw[3:7])
	rest := raw[7:]
	var s string
	var err error
	if s, rest, err = getString(rest); err != nil {
		return nil, err
	}
	e.GroupID = mcxid.MCServiceGroupID(s)
	if s, rest, err = getString(rest); err != nil {
		return nil, err
	}
	e.CallID = s
	if s, rest, err = getString(rest); err != nil {
		return nil, err
	}
	e.Origin = mcxid.MCServiceID(s)
	if s, rest, err = getString(rest); err != nil {
		return nil, err
	}
	e.ControllerID = mcxid.MCServiceID(s)
	if e.Type == MsgFloorControl {
		if len(rest) < 2 {
			return nil, ErrShortFrame
		}
		n := int(binary.BigEndian.Uint16(rest[:2]))
		rest = rest[2:]
		if len(rest) < n {
			return nil, ErrShortFrame
		}
		fm, err := mcpttfloor.Parse(rest[:n])
		if err != nil {
			return nil, fmt.Errorf("mcoffnet: envelope: floor message: %w", err)
		}
		e.Floor = &fm
	}
	if err := e.Validate(); err != nil {
		return nil, err
	}
	return e, nil
}
