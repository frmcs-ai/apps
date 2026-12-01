// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset026

import (
	"bytes"
	"testing"
)

func packet(t *testing.T, d Direction, id uint8, bodyBits int) Packet {
	t.Helper()
	p, err := NewMinimalPacket(d, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSessionInitiationRoundTrip(t *testing.T) {
	in := Message{ID: 155, TTrain: 0x10203040, NIDEngine: 0xABCDEF}
	roundTrip(t, in)
}

func TestPositionReportRoundTrip(t *testing.T) {
	in := Message{
		ID:        136,
		TTrain:    1234,
		NIDEngine: 0x010203,
		Packets:   []Packet{packet(t, TrainToTrack, 0, 64)},
	}
	roundTrip(t, in)
}

func TestMovementAuthorityRoundTrip(t *testing.T) {
	in := Message{
		ID:      3,
		TTrain:  9876,
		MAck:    true,
		NIDLRBG: 0x030405,
		Packets: []Packet{packet(t, TrackToTrain, 15, 80)},
	}
	roundTrip(t, in)
}

func TestConditionalEmergencyStopRoundTrip(t *testing.T) {
	in := Message{
		ID:      15,
		TTrain:  777,
		MAck:    true,
		NIDLRBG: 0x001234,
		Fields: map[string]uint64{
			"NID_EM":          7,
			"Q_SCALE":         1,
			"D_REF":           0xFFFE, // signed -2 in two's complement
			"Q_DIR":           2,
			"D_EMERGENCYSTOP": 140,
		},
	}
	roundTrip(t, in)
}

func TestMandatoryPacketRejected(t *testing.T) {
	_, err := (Message{ID: 3, Fields: map[string]uint64{}}).MarshalBinary()
	if err == nil {
		t.Fatal("Movement Authority without packet 15 must fail")
	}
}

func TestAllBaseline4RadioMessagesHaveSchemas(t *testing.T) {
	schemas := Schemas()
	if got := len(schemas); got != 43 {
		t.Fatalf("schema count = %d, want 43", got)
	}
	for _, schema := range schemas {
		fields := make(map[string]uint64, len(schema.Fields))
		for _, field := range schema.Fields {
			fields[field.Name] = 0
		}
		m := Message{ID: schema.ID, TTrain: 1, NIDEngine: 1, NIDLRBG: 1, Fields: fields}
		if schema.PositionRequired {
			m.Packets = append(m.Packets, packet(t, schema.Direction, 0, 64))
		}
		for _, id := range schema.RequiredPackets {
			m.Packets = append(m.Packets, packet(t, schema.Direction, id, 0))
		}
		roundTrip(t, m)
	}
}

func roundTrip(t *testing.T, in Message) {
	t.Helper()
	raw, err := in.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	out, n, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(raw) {
		t.Fatalf("consumed %d of %d", n, len(raw))
	}
	raw2, err := out.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, raw2) {
		t.Fatalf("wire mismatch\n%x\n%x", raw, raw2)
	}
}
