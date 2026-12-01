// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset026

import (
	"fmt"
	"sort"
)

// BitString preserves application-defined data which is not described by the
// ETCS packet catalogue (notably packet 44). Bits may be non-byte-aligned.
type BitString struct {
	Bytes []byte
	Bits  int
}

// PacketBody is the structured form of one SUBSET-026-7 packet body. Fields
// use stable semantic keys, Repeats contains N_ITER data sets, and Data holds
// variable-length text or application-defined bit strings.
type PacketBody struct {
	Fields  map[string]uint64
	Repeats map[string][]PacketBody
	Data    map[string]BitString
}

func NewPacketBody() PacketBody {
	return PacketBody{
		Fields:  map[string]uint64{},
		Repeats: map[string][]PacketBody{},
		Data:    map[string]BitString{},
	}
}

// PacketMedia identifies the SUBSET-026 transmission media on which a packet
// is permitted by chapter 7. It is a bit mask because many packets are valid
// on more than one medium.
type PacketMedia uint8

const (
	MediaBalise PacketMedia = 1 << iota
	MediaLoop
	MediaRIU
	MediaRBC
	MediaAny = MediaBalise | MediaLoop | MediaRIU | MediaRBC
)

func (m PacketMedia) Allows(candidate PacketMedia) bool { return m&candidate != 0 }

func (m PacketMedia) String() string {
	names := []string{}
	for _, item := range []struct {
		bit  PacketMedia
		name string
	}{{MediaBalise, "balise"}, {MediaLoop, "loop"}, {MediaRIU, "RIU"}, {MediaRBC, "RBC"}} {
		if m.Allows(item.bit) {
			names = append(names, item.name)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	out := names[0]
	for _, name := range names[1:] {
		out += "," + name
	}
	return out
}

type condition struct {
	key    string
	values []uint64
	negate bool
}

func (c condition) matches(body PacketBody) bool {
	value, ok := body.Fields[c.key]
	if !ok {
		return false
	}
	found := false
	for _, expected := range c.values {
		if value == expected {
			found = true
			break
		}
	}
	if c.negate {
		return !found
	}
	return found
}

type bodyNode interface {
	decode(*bitReader, *PacketBody) error
	encode(*bitWriter, PacketBody, *bodyUse) error
	minimal(*PacketBody)
}

type fieldNode struct {
	key  string
	bits int
	when *condition
}

func (n fieldNode) present(body PacketBody) bool {
	return n.when == nil || n.when.matches(body)
}

func (n fieldNode) decode(r *bitReader, body *PacketBody) error {
	if !n.present(*body) {
		return nil
	}
	value, err := r.get(n.bits)
	if err != nil {
		return fmt.Errorf("subset026: %s: %w", n.key, err)
	}
	body.Fields[n.key] = value
	return nil
}

func (n fieldNode) encode(w *bitWriter, body PacketBody, used *bodyUse) error {
	if !n.present(body) {
		return nil
	}
	value, ok := body.Fields[n.key]
	if !ok {
		return fmt.Errorf("subset026: packet body missing %s", n.key)
	}
	if err := w.put(value, n.bits); err != nil {
		return fmt.Errorf("subset026: %s: %w", n.key, err)
	}
	used.fields[n.key] = true
	return nil
}

func (n fieldNode) minimal(body *PacketBody) {
	if n.present(*body) {
		body.Fields[n.key] = 0
	}
}

type repeatNode struct {
	key       string
	countBits int
	body      []bodyNode
	when      *condition
}

func (n repeatNode) present(body PacketBody) bool {
	return n.when == nil || n.when.matches(body)
}

func (n repeatNode) decode(r *bitReader, body *PacketBody) error {
	if !n.present(*body) {
		return nil
	}
	count, err := r.get(n.countBits)
	if err != nil {
		return fmt.Errorf("subset026: %s count: %w", n.key, err)
	}
	values := make([]PacketBody, int(count))
	for i := range values {
		values[i] = NewPacketBody()
		if err := decodeNodes(r, n.body, &values[i]); err != nil {
			return fmt.Errorf("subset026: %s[%d]: %w", n.key, i, err)
		}
	}
	body.Repeats[n.key] = values
	return nil
}

func (n repeatNode) encode(w *bitWriter, body PacketBody, used *bodyUse) error {
	if !n.present(body) {
		return nil
	}
	values := body.Repeats[n.key]
	if len(values) >= 1<<n.countBits {
		return fmt.Errorf("subset026: %s has %d iterations, maximum %d", n.key, len(values), (1<<n.countBits)-1)
	}
	if err := w.put(uint64(len(values)), n.countBits); err != nil {
		return err
	}
	used.repeats[n.key] = true
	for i, value := range values {
		if err := encodeNodes(w, n.body, value); err != nil {
			return fmt.Errorf("subset026: %s[%d]: %w", n.key, i, err)
		}
	}
	return nil
}

func (n repeatNode) minimal(body *PacketBody) {
	if n.present(*body) {
		body.Repeats[n.key] = []PacketBody{}
	}
}

type dataNode struct {
	key       string
	lengthKey string
	rest      bool
}

func (n dataNode) decode(r *bitReader, body *PacketBody) error {
	bits := r.remaining()
	if !n.rest {
		length, ok := body.Fields[n.lengthKey]
		if !ok {
			return fmt.Errorf("subset026: %s length field %s is missing", n.key, n.lengthKey)
		}
		bits = int(length) * 8
		if bits > r.remaining() {
			return fmt.Errorf("subset026: %s needs %d bits, have %d", n.key, bits, r.remaining())
		}
	}
	start := r.pos
	r.pos += bits
	body.Data[n.key] = BitString{Bytes: sliceBits(r.b, start, bits), Bits: bits}
	return nil
}

func (n dataNode) encode(w *bitWriter, body PacketBody, used *bodyUse) error {
	value, ok := body.Data[n.key]
	if !ok {
		value = BitString{}
	}
	if value.Bits < 0 || value.Bits > len(value.Bytes)*8 {
		return fmt.Errorf("subset026: %s has invalid bit length %d", n.key, value.Bits)
	}
	if !n.rest {
		length, ok := body.Fields[n.lengthKey]
		if !ok {
			return fmt.Errorf("subset026: %s length field %s is missing", n.key, n.lengthKey)
		}
		if value.Bits != int(length)*8 {
			return fmt.Errorf("subset026: %s is %d bits but %s declares %d bytes", n.key, value.Bits, n.lengthKey, length)
		}
	}
	if err := w.appendBits(value.Bytes, value.Bits); err != nil {
		return err
	}
	used.data[n.key] = true
	return nil
}

func (n dataNode) minimal(body *PacketBody) {
	body.Data[n.key] = BitString{}
}

type bodyUse struct {
	fields  map[string]bool
	repeats map[string]bool
	data    map[string]bool
}

func newBodyUse() *bodyUse {
	return &bodyUse{fields: map[string]bool{}, repeats: map[string]bool{}, data: map[string]bool{}}
}

func decodeNodes(r *bitReader, nodes []bodyNode, body *PacketBody) error {
	for _, node := range nodes {
		if err := node.decode(r, body); err != nil {
			return err
		}
	}
	return nil
}

func encodeNodes(w *bitWriter, nodes []bodyNode, body PacketBody) error {
	used := newBodyUse()
	for _, node := range nodes {
		if err := node.encode(w, body, used); err != nil {
			return err
		}
	}
	for key := range body.Fields {
		if !used.fields[key] {
			return fmt.Errorf("subset026: unexpected or conditionally absent field %s", key)
		}
	}
	for key := range body.Repeats {
		if !used.repeats[key] {
			return fmt.Errorf("subset026: unexpected iteration set %s", key)
		}
	}
	for key := range body.Data {
		if !used.data[key] {
			return fmt.Errorf("subset026: unexpected variable data %s", key)
		}
	}
	return nil
}

// PacketBodySchema is the complete structural definition for one packet.
type PacketBodySchema struct {
	ID          uint8
	Direction   Direction
	Name        string
	Media       PacketMedia
	nodes       []bodyNode
	specialBits int
}

func PacketSchemaFor(direction Direction, id uint8) (PacketBodySchema, error) {
	schema, ok := packetSchemas[packetSchemaKey{direction: direction, id: id}]
	if !ok {
		return PacketBodySchema{}, fmt.Errorf("subset026: packet %d is not defined for %s", id, direction)
	}
	return schema, nil
}

func PacketSchemas() []PacketBodySchema {
	out := make([]PacketBodySchema, 0, len(packetSchemas))
	for _, schema := range packetSchemas {
		out = append(out, schema)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Direction != out[j].Direction {
			return out[i].Direction < out[j].Direction
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// DecodeBody validates and decodes the complete packet, including its header.
func (p Packet) DecodeBody() (PacketBody, error) {
	schema, err := PacketSchemaFor(p.Direction, p.ID)
	if err != nil {
		return PacketBody{}, err
	}
	r := newBitReader(p.Raw, p.BitLength)
	id, err := r.get(8)
	if err != nil || uint8(id) != p.ID {
		return PacketBody{}, fmt.Errorf("subset026: packet header ID mismatch")
	}
	if schema.specialBits > 0 {
		if p.BitLength != schema.specialBits {
			return PacketBody{}, fmt.Errorf("subset026: special packet %d is %d bits, want %d", p.ID, p.BitLength, schema.specialBits)
		}
	} else {
		if p.Direction == TrackToTrain {
			qdir, err := r.get(2)
			if err != nil || uint8(qdir) != p.QDir {
				return PacketBody{}, fmt.Errorf("subset026: packet %d Q_DIR mismatch", p.ID)
			}
		}
		length, err := r.get(13)
		if err != nil || int(length) != p.BitLength {
			return PacketBody{}, fmt.Errorf("subset026: packet %d L_PACKET mismatch", p.ID)
		}
	}
	body := NewPacketBody()
	if err := decodeNodes(r, schema.nodes, &body); err != nil {
		return PacketBody{}, err
	}
	if r.remaining() != 0 {
		return PacketBody{}, fmt.Errorf("subset026: packet %d has %d unconsumed body bits", p.ID, r.remaining())
	}
	return body, nil
}

// NewSemanticPacket encodes one structurally complete packet body.
func NewSemanticPacket(direction Direction, id, qdir uint8, body PacketBody) (Packet, error) {
	schema, err := PacketSchemaFor(direction, id)
	if err != nil {
		return Packet{}, err
	}
	bodyWriter := &bitWriter{}
	if err := encodeNodes(bodyWriter, schema.nodes, body); err != nil {
		return Packet{}, err
	}
	if schema.specialBits > 0 {
		w := &bitWriter{}
		if err := w.put(uint64(id), 8); err != nil {
			return Packet{}, err
		}
		if err := w.appendBits(bodyWriter.b, bodyWriter.n); err != nil {
			return Packet{}, err
		}
		if w.n != schema.specialBits {
			return Packet{}, fmt.Errorf("subset026: special packet %d encoded to %d bits, want %d", id, w.n, schema.specialBits)
		}
		return Packet{ID: id, Direction: direction, QDir: qdir, Raw: w.b, BitLength: w.n}, nil
	}
	return newPacketUnchecked(direction, id, qdir, bodyWriter.b, bodyWriter.n)
}

// NewMinimalPacket builds the smallest structurally valid packet for test and
// protocol-negotiation use. It is not a safety-authority value generator.
func NewMinimalPacket(direction Direction, id, qdir uint8) (Packet, error) {
	schema, err := PacketSchemaFor(direction, id)
	if err != nil {
		return Packet{}, err
	}
	body := NewPacketBody()
	for _, node := range schema.nodes {
		node.minimal(&body)
	}
	return NewSemanticPacket(direction, id, qdir, body)
}

// DistanceMetres converts a D_/L_ raw value using Q_SCALE. It rejects the
// spare scale value rather than inventing engineering units.
func DistanceMetres(qScale uint64, raw uint64) (float64, error) {
	switch qScale {
	case 0:
		return float64(raw) / 10, nil
	case 1:
		return float64(raw), nil
	case 2:
		return float64(raw) * 10, nil
	default:
		return 0, fmt.Errorf("subset026: Q_SCALE %d is spare", qScale)
	}
}

// SpeedKPH converts standard seven-bit V_ variables (5 km/h resolution).
// Raw 127 is the special "no speed restriction" value.
func SpeedKPH(raw uint64) (float64, bool, error) {
	if raw > 127 {
		return 0, false, fmt.Errorf("subset026: speed value %d exceeds 7 bits", raw)
	}
	if raw == 127 {
		return 0, true, nil
	}
	return float64(raw) * 5, false, nil
}
