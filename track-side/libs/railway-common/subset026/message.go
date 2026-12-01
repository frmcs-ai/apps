// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset026

import (
	"fmt"
)

const (
	messagePrefixBits      = 8 + 10
	trainToTrackCommonBits = messagePrefixBits + 32 + 24
	trackToTrainCommonBits = messagePrefixBits + 32 + 1
	maxMessageBytes        = 1023
	maxPacketBits          = 8191
)

// Packet preserves one complete Subset-026 packet, including its header.
type Packet struct {
	ID        uint8
	Direction Direction
	QDir      uint8
	Raw       []byte
	BitLength int
}

// NewPacket creates and validates a packet around an application-supplied body
// bitstring. Prefer NewSemanticPacket when constructing new ETCS traffic.
func NewPacket(direction Direction, id, qdir uint8, body []byte, bodyBits int) (Packet, error) {
	p, err := newPacketUnchecked(direction, id, qdir, body, bodyBits)
	if err != nil {
		return Packet{}, err
	}
	if _, err := p.DecodeBody(); err != nil {
		return Packet{}, err
	}
	return p, nil
}

func newPacketUnchecked(direction Direction, id, qdir uint8, body []byte, bodyBits int) (Packet, error) {
	headerBits := 8 + 13
	if direction == TrackToTrain {
		headerBits += 2
		if qdir > 3 {
			return Packet{}, fmt.Errorf("subset026: Q_DIR %d exceeds 2 bits", qdir)
		}
	}
	total := headerBits + bodyBits
	if total > maxPacketBits {
		return Packet{}, fmt.Errorf("subset026: packet is %d bits, maximum %d", total, maxPacketBits)
	}
	w := &bitWriter{}
	_ = w.put(uint64(id), 8)
	if direction == TrackToTrain {
		_ = w.put(uint64(qdir), 2)
	}
	_ = w.put(uint64(total), 13)
	if err := w.appendBits(body, bodyBits); err != nil {
		return Packet{}, err
	}
	return Packet{ID: id, Direction: direction, QDir: qdir, Raw: w.b, BitLength: total}, nil
}

func parsePacket(r *bitReader, direction Direction) (Packet, error) {
	start := r.pos
	headerBits := 8 + 13
	if direction == TrackToTrain {
		headerBits += 2
	}
	if r.remaining() < headerBits {
		return Packet{}, fmt.Errorf("subset026: %d padding bits remain, no complete packet header", r.remaining())
	}
	id, err := r.get(8)
	if err != nil {
		return Packet{}, err
	}
	var qdir uint64
	if direction == TrackToTrain {
		qdir, err = r.get(2)
		if err != nil {
			return Packet{}, err
		}
	}
	length, err := r.get(13)
	if err != nil {
		return Packet{}, err
	}
	if int(length) < headerBits || int(length) > maxPacketBits {
		return Packet{}, fmt.Errorf("subset026: packet %d has invalid L_PACKET %d", id, length)
	}
	remainingBody := int(length) - headerBits
	if r.remaining() < remainingBody {
		return Packet{}, fmt.Errorf("subset026: packet %d truncated: need %d body bits, have %d", id, remainingBody, r.remaining())
	}
	r.pos += remainingBody
	p := Packet{ID: uint8(id), Direction: direction, QDir: uint8(qdir), Raw: sliceBits(r.b, start, int(length)), BitLength: int(length)}
	if _, err := p.DecodeBody(); err != nil {
		return Packet{}, fmt.Errorf("subset026: packet %d body: %w", id, err)
	}
	return p, nil
}

// Message is a decoded Euroradio application message. Fields contains the
// message-specific scalar variables named by SchemaFor. Packets retain exact
// bits and expose their validated structured body through DecodeBody.
type Message struct {
	ID        uint8
	TTrain    uint32
	NIDEngine uint32
	MAck      bool
	NIDLRBG   uint32
	Fields    map[string]uint64
	Packets   []Packet
}

func (m Message) MarshalBinary() ([]byte, error) {
	s, err := SchemaFor(m.ID)
	if err != nil {
		return nil, err
	}
	if err := validateMessage(s, m); err != nil {
		return nil, err
	}
	w := &bitWriter{}
	_ = w.put(uint64(m.ID), 8)
	_ = w.put(0, 10) // patched after byte padding is known
	_ = w.put(uint64(m.TTrain), 32)
	if s.Direction == TrainToTrack {
		if m.NIDEngine > 0xFFFFFF {
			return nil, fmt.Errorf("subset026: NID_ENGINE %d exceeds 24 bits", m.NIDEngine)
		}
		_ = w.put(uint64(m.NIDEngine), 24)
	} else {
		if m.MAck {
			_ = w.put(1, 1)
		} else {
			_ = w.put(0, 1)
		}
		if s.HasLRBG {
			if m.NIDLRBG > 0xFFFFFF {
				return nil, fmt.Errorf("subset026: NID_LRBG %d exceeds 24 bits", m.NIDLRBG)
			}
			_ = w.put(uint64(m.NIDLRBG), 24)
		}
	}
	for _, field := range s.Fields {
		v, ok := m.Fields[field.Name]
		if !ok {
			return nil, fmt.Errorf("subset026: message %d missing %s", m.ID, field.Name)
		}
		if err := w.put(v, field.Bits); err != nil {
			return nil, fmt.Errorf("subset026: %s: %w", field.Name, err)
		}
	}
	for _, packet := range m.Packets {
		if packet.Direction != s.Direction {
			return nil, fmt.Errorf("subset026: packet %d direction %s does not match message %s", packet.ID, packet.Direction, s.Direction)
		}
		if packet.BitLength <= 0 || packet.BitLength > len(packet.Raw)*8 {
			return nil, fmt.Errorf("subset026: packet %d has invalid raw bit length", packet.ID)
		}
		if _, err := packet.DecodeBody(); err != nil {
			return nil, fmt.Errorf("subset026: packet %d body: %w", packet.ID, err)
		}
		if err := w.appendBits(packet.Raw, packet.BitLength); err != nil {
			return nil, err
		}
	}
	w.byteAlign()
	if len(w.b) > maxMessageBytes {
		return nil, fmt.Errorf("subset026: message is %d bytes, maximum %d", len(w.b), maxMessageBytes)
	}
	setBits(w.b, 8, 10, uint64(len(w.b)))
	return w.b, nil
}

func Decode(raw []byte) (Message, int, error) {
	if len(raw)*8 < messagePrefixBits {
		return Message{}, 0, fmt.Errorf("subset026: message shorter than %d-bit prefix", messagePrefixBits)
	}
	prefix := newBitReader(raw, len(raw)*8)
	id, _ := prefix.get(8)
	length, _ := prefix.get(10)
	if length == 0 || int(length) > len(raw) {
		return Message{}, 0, fmt.Errorf("subset026: invalid L_MESSAGE %d for %d input bytes", length, len(raw))
	}
	s, err := SchemaFor(uint8(id))
	if err != nil {
		return Message{}, 0, err
	}
	r := newBitReader(raw[:length], int(length)*8)
	_, _ = r.get(8)
	_, _ = r.get(10)
	tTrain, err := r.get(32)
	if err != nil {
		return Message{}, 0, err
	}
	m := Message{ID: uint8(id), TTrain: uint32(tTrain), Fields: map[string]uint64{}}
	if s.Direction == TrainToTrack {
		engine, err := r.get(24)
		if err != nil {
			return Message{}, 0, err
		}
		m.NIDEngine = uint32(engine)
	} else {
		ack, err := r.get(1)
		if err != nil {
			return Message{}, 0, err
		}
		m.MAck = ack == 1
		if s.HasLRBG {
			lrbg, err := r.get(24)
			if err != nil {
				return Message{}, 0, err
			}
			m.NIDLRBG = uint32(lrbg)
		}
	}
	for _, field := range s.Fields {
		v, err := r.get(field.Bits)
		if err != nil {
			return Message{}, 0, fmt.Errorf("subset026: %s: %w", field.Name, err)
		}
		m.Fields[field.Name] = v
	}

	// A required position report is always the first packet. This avoids
	// confusing an all-zero packet 0 header with trailing byte padding.
	if s.PositionRequired {
		p, err := parsePacket(r, s.Direction)
		if err != nil {
			return Message{}, 0, fmt.Errorf("subset026: required position report: %w", err)
		}
		m.Packets = append(m.Packets, p)
	}
	for r.remaining() >= packetHeaderBits(s.Direction) {
		// Track-to-train radio messages cannot carry packet 0; an all-zero
		// remainder is byte padding, not another packet.
		if s.Direction == TrackToTrain && allZeroBits(r.b, r.pos, r.remaining()) {
			break
		}
		p, err := parsePacket(r, s.Direction)
		if err != nil {
			return Message{}, 0, err
		}
		m.Packets = append(m.Packets, p)
	}
	if !allZeroBits(r.b, r.pos, r.remaining()) {
		return Message{}, 0, fmt.Errorf("subset026: non-zero trailing padding at bit %d", r.pos)
	}
	if err := validateMessage(s, m); err != nil {
		return Message{}, 0, err
	}
	return m, int(length), nil
}

func validateMessage(s Schema, m Message) error {
	if err := validatePacketCollection(m.Packets, collectionRadio); err != nil {
		return fmt.Errorf("subset026: message %d packet set: %w", m.ID, err)
	}
	counts := map[uint8]int{}
	for _, p := range m.Packets {
		if p.Direction != s.Direction {
			return fmt.Errorf("subset026: packet %d direction %s does not match message %s", p.ID, p.Direction, s.Direction)
		}
		packetSchema, err := PacketSchemaFor(p.Direction, p.ID)
		if err != nil {
			return err
		}
		if !packetSchema.Media.Allows(MediaRBC) && !packetSchema.Media.Allows(MediaRIU) {
			return fmt.Errorf("subset026: packet %d is not permitted in a radio message", p.ID)
		}
		counts[p.ID]++
	}
	if s.PositionRequired && counts[0]+counts[1] != 1 {
		return fmt.Errorf("subset026: message %d requires exactly one position report packet 0 or 1", m.ID)
	}
	for _, id := range s.RequiredPackets {
		if counts[id] == 0 {
			return fmt.Errorf("subset026: message %d requires packet %d", m.ID, id)
		}
	}
	return nil
}

func packetHeaderBits(direction Direction) int {
	if direction == TrackToTrain {
		return 23
	}
	return 21
}

func allZeroBits(b []byte, start, bits int) bool {
	for i := 0; i < bits; i++ {
		if b[(start+i)/8]&(1<<(7-uint((start+i)%8))) != 0 {
			return false
		}
	}
	return true
}
