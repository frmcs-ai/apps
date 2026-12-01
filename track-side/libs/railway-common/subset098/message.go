// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset098

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// MessageType is the one-octet SAI message type in clause 5.4.6.
type MessageType uint8

const (
	MsgOffsetStart    MessageType = 0x01
	MsgOffsetAnsw1    MessageType = 0x02
	MsgOffsetAnsw2    MessageType = 0x03
	MsgOffsetEst      MessageType = 0x04
	MsgOffsetEnd      MessageType = 0x05
	MsgApplicationTTS MessageType = 0x06

	MsgExecutionCycleStart     MessageType = 0x81
	MsgApplicationEC           MessageType = 0x86
	MsgApplicationECRequestAck MessageType = 0x87
	MsgApplicationECAck        MessageType = 0x88
)

func (m MessageType) String() string {
	switch m {
	case MsgOffsetStart:
		return "OffsetStart"
	case MsgOffsetAnsw1:
		return "OffsetAnsw1"
	case MsgOffsetAnsw2:
		return "OffsetAnsw2"
	case MsgOffsetEst:
		return "OffsetEst"
	case MsgOffsetEnd:
		return "OffsetEnd"
	case MsgApplicationTTS:
		return "ApplicationTTS"
	case MsgExecutionCycleStart:
		return "ExecutionCycleStart"
	case MsgApplicationEC:
		return "ApplicationEC"
	case MsgApplicationECRequestAck:
		return "ApplicationECRequestAck"
	case MsgApplicationECAck:
		return "ApplicationECAck"
	default:
		return fmt.Sprintf("UNK(0x%02X)", uint8(m))
	}
}

func (m MessageType) usesEC() bool { return m&0x80 != 0 }

func validMessageType(m MessageType) bool {
	switch m {
	case MsgOffsetStart, MsgOffsetAnsw1, MsgOffsetAnsw2, MsgOffsetEst,
		MsgOffsetEnd, MsgApplicationTTS, MsgExecutionCycleStart,
		MsgApplicationEC, MsgApplicationECRequestAck, MsgApplicationECAck:
		return true
	}
	return false
}

// TTS is the three timestamp fields from clause 5.4.4. Timestamps are
// uint32 counters whose least-significant bit is 10 ms (clause 5.4.8.2).
type TTS struct {
	Sender              uint32
	LastReceiver        uint32
	LastMessageReceived uint32
}

// Header is the SAI header used above the Euroradio Safety Layer. The safety
// layer supplies authentication/MAC; SAI itself has no SenderID/ReceiverID or
// trailing CRC fields.
type Header struct {
	MsgType   MessageType
	SeqNo     uint16
	TTS       TTS
	ECCounter uint32 // present only for the mutually exclusive EC profile
}

const (
	HeaderSizeTTS = 1 + 2 + 12
	HeaderSizeEC  = HeaderSizeTTS + 4
)

type Message struct {
	Header  Header
	Payload []byte
}

// Encode serialises the SAI header followed by application/management data.
// The containing Euroradio SaPDU/ALEPKT provides message boundaries.
func (m Message) Encode() []byte {
	headerSize := HeaderSizeTTS
	if m.Header.MsgType.usesEC() {
		headerSize = HeaderSizeEC
	}
	out := make([]byte, headerSize+len(m.Payload))
	out[0] = byte(m.Header.MsgType)
	binary.BigEndian.PutUint16(out[1:3], m.Header.SeqNo)
	binary.BigEndian.PutUint32(out[3:7], m.Header.TTS.Sender)
	binary.BigEndian.PutUint32(out[7:11], m.Header.TTS.LastReceiver)
	binary.BigEndian.PutUint32(out[11:15], m.Header.TTS.LastMessageReceived)
	if headerSize == HeaderSizeEC {
		binary.BigEndian.PutUint32(out[15:19], m.Header.ECCounter)
	}
	copy(out[headerSize:], m.Payload)
	return out
}

func Decode(raw []byte) (Message, error) {
	if len(raw) < HeaderSizeTTS {
		return Message{}, fmt.Errorf("subset098: SAI frame too short (%d < %d)", len(raw), HeaderSizeTTS)
	}
	msgType := MessageType(raw[0])
	if !validMessageType(msgType) {
		return Message{}, fmt.Errorf("subset098: reserved SAI message type 0x%02x", raw[0])
	}
	headerSize := HeaderSizeTTS
	if msgType.usesEC() {
		headerSize = HeaderSizeEC
	}
	if len(raw) < headerSize {
		return Message{}, fmt.Errorf("subset098: EC frame too short (%d < %d)", len(raw), headerSize)
	}
	header := Header{
		MsgType: msgType,
		SeqNo:   binary.BigEndian.Uint16(raw[1:3]),
		TTS: TTS{
			Sender:              binary.BigEndian.Uint32(raw[3:7]),
			LastReceiver:        binary.BigEndian.Uint32(raw[7:11]),
			LastMessageReceived: binary.BigEndian.Uint32(raw[11:15]),
		},
	}
	if msgType.usesEC() {
		header.ECCounter = binary.BigEndian.Uint32(raw[15:19])
		if header.TTS != (TTS{}) {
			return Message{}, errors.New("subset098: EC profile requires all TTS fields to be zero")
		}
	}
	return Message{Header: header, Payload: append([]byte(nil), raw[headerSize:]...)}, nil
}

// SequenceGuard enforces clause 5.4.7. MaxAdvance is N: a gap up to N is
// accepted and reported to the caller; a larger forward gap, repetition, or
// resequencing is rejected. Zero selects the strict N=1 profile.
type SequenceGuard struct {
	initialised bool
	last        uint16
	MaxAdvance  uint16
}

func (g *SequenceGuard) Accept(seq uint16) error {
	if !g.initialised {
		g.last, g.initialised = seq, true
		return nil
	}
	diff := seq - g.last
	if diff == 0 {
		return errors.New("subset098: repeated sequence number")
	}
	if diff > 0x8000 {
		return fmt.Errorf("subset098: resequenced message (last=%d new=%d)", g.last, seq)
	}
	limit := g.MaxAdvance
	if limit == 0 {
		limit = 1
	}
	if diff > limit {
		return fmt.Errorf("subset098: deleted message gap %d exceeds N=%d", diff-1, limit)
	}
	g.last = seq
	return nil
}

func (g *SequenceGuard) Last() uint16 { return g.last }

// FreshnessWindow validates the sender timestamp after an already established
// TTS clock-offset relationship. Timestamp units are 10 ms, not Unix seconds.
type FreshnessWindow time.Duration

func (w FreshnessWindow) CheckFresh(now time.Time, senderTimestamp uint32) error {
	localTicks := uint32(now.UnixMilli() / 10)
	delta := int64(int32(localTicks - senderTimestamp))
	if delta < 0 {
		delta = -delta
	}
	age := time.Duration(delta) * 10 * time.Millisecond
	if age > time.Duration(w) {
		return fmt.Errorf("subset098: TTS not fresh (delta=%s window=%s)", age, time.Duration(w))
	}
	return nil
}

// TTSOffsetBounds is the clock-offset interval established by the normative
// five-message OffsetStart..OffsetEnd exchange. It validates a message without
// assuming that peer clocks share an epoch.
type TTSOffsetBounds struct {
	MinTicks int64
	MaxTicks int64
	Validity time.Duration
	Ready    bool
}

func (b TTSOffsetBounds) Check(receivedAt uint32, senderTimestamp uint32) error {
	if !b.Ready {
		return errors.New("subset098: TTS offset has not been established")
	}
	ageMin := int64(int32(receivedAt-senderTimestamp)) - b.MaxTicks
	ageMax := int64(int32(receivedAt-senderTimestamp)) - b.MinTicks
	limit := int64(b.Validity / (10 * time.Millisecond))
	if ageMax < 0 || ageMin > limit {
		return fmt.Errorf("subset098: TTS validity interval [%d,%d] outside [0,%d] ticks", ageMin, ageMax, limit)
	}
	return nil
}
