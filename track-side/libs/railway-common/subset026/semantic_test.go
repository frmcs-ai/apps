// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset026

import (
	"bytes"
	"testing"
)

func TestCompleteBaseline4PacketCatalogue(t *testing.T) {
	schemas := PacketSchemas()
	if len(schemas) != 67 {
		t.Fatalf("packet schema count = %d, want 67", len(schemas))
	}
	for _, schema := range schemas {
		p, err := NewMinimalPacket(schema.Direction, schema.ID, 1)
		if err != nil {
			t.Fatalf("packet %s/%d: %v", schema.Direction, schema.ID, err)
		}
		if _, err := p.DecodeBody(); err != nil {
			t.Fatalf("decode packet %s/%d: %v", schema.Direction, schema.ID, err)
		}
	}
}

func TestMovementAuthoritySemanticRoundTrip(t *testing.T) {
	body := NewPacketBody()
	body.Fields = map[string]uint64{
		"Q_SCALE": 1, "V_EMA": 16, "T_EMA": 30,
		"L_ENDSECTION": 1200, "Q_SECTIONTIMER": 0,
		"Q_ENDTIMER": 1, "T_ENDTIMER": 60, "D_ENDTIMERSTARTLOC": 900,
		"Q_DANGERPOINT": 1, "D_DP": 80, "V_RELEASEDP": 3,
		"Q_OVERLAP": 1, "D_STARTOL": 50, "T_OL": 45,
		"D_OL": 100, "V_RELEASEOL": 2,
	}
	section := NewPacketBody()
	section.Fields = map[string]uint64{"L_SECTION": 500, "Q_SECTIONTIMER": 1, "T_SECTIONTIMER": 20, "D_SECTIONTIMERSTOPLOC": 450}
	body.Repeats["sections"] = []PacketBody{section}
	p, err := NewSemanticPacket(TrackToTrain, 15, 1, body)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.DecodeBody()
	if err != nil {
		t.Fatal(err)
	}
	if got.Fields["L_ENDSECTION"] != 1200 || len(got.Repeats["sections"]) != 1 {
		t.Fatalf("unexpected MA body: %#v", got)
	}
	metres, err := DistanceMetres(got.Fields["Q_SCALE"], got.Fields["L_ENDSECTION"])
	if err != nil || metres != 1200 {
		t.Fatalf("distance = %v, %v", metres, err)
	}
	engine := NewReferenceEngine()
	if err := engine.ApplyPacket(p, MediaRBC); err != nil {
		t.Fatal(err)
	}
	if engine.MovementAuthority == nil || engine.MovementAuthority.EndSectionM != 1200 || len(engine.MovementAuthority.Sections) != 1 {
		t.Fatalf("reference MA = %#v", engine.MovementAuthority)
	}
}

func TestConditionalFieldAndTrailingDataValidation(t *testing.T) {
	body := NewPacketBody()
	body.Fields["Q_SCALE"] = 1
	body.Fields["NID_LX"] = 3
	body.Fields["D_LX"] = 100
	body.Fields["L_LX"] = 10
	body.Fields["Q_LXSTATUS"] = 0
	body.Fields["V_LX"] = 4
	if _, err := NewSemanticPacket(TrackToTrain, 88, 1, body); err == nil {
		t.Fatal("conditionally absent V_LX was accepted")
	}

	app := NewPacketBody()
	app.Fields["NID_XUSER"] = 7
	app.Data["applicationData"] = BitString{Bytes: []byte{0xa8}, Bits: 5}
	p, err := NewSemanticPacket(TrackToTrain, 44, 2, app)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := p.DecodeBody()
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Data["applicationData"].Bits != 5 || decoded.Data["applicationData"].Bytes[0]&0xf8 != 0xa8 {
		t.Fatalf("packet 44 data changed: %#v", decoded.Data)
	}
}

func TestBaliseTelegramAndGroupAssembly(t *testing.T) {
	linking, err := NewMinimalPacket(TrackToTrain, 5, 1)
	if err != nil {
		t.Fatal(err)
	}
	first := BaliseTelegram{Header: BaliseHeader{QUpDown: 1, MVersion: 0x30, NPig: 0, NTotal: 1, MMCount: 9, NIDCountry: 88, NIDBG: 900, QLink: true}, Packets: []Packet{linking}}
	second := BaliseTelegram{Header: BaliseHeader{QUpDown: 1, MVersion: 0x30, NPig: 1, NTotal: 1, MMCount: 9, NIDCountry: 88, NIDBG: 900, QLink: true}}
	raw, bits, err := first.MarshalBits()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeBaliseTelegram(raw, bits)
	if err != nil {
		t.Fatal(err)
	}
	raw2, bits2, err := decoded.MarshalBits()
	if err != nil {
		t.Fatal(err)
	}
	if bits != bits2 || !bytes.Equal(raw, raw2) {
		t.Fatal("Eurobalise round trip changed bits")
	}

	assembler := NewBaliseGroupAssembler()
	if group, err := assembler.Add(second); err != nil || group != nil {
		t.Fatalf("second first: group=%v err=%v", group, err)
	}
	group, err := assembler.Add(first)
	if err != nil {
		t.Fatal(err)
	}
	if group == nil || len(group.Telegrams) != 2 || len(group.Packets) != 1 {
		t.Fatalf("group=%#v", group)
	}
}

func TestRadioRejectsBaliseOnlyPacket(t *testing.T) {
	announcement, err := NewMinimalPacket(TrackToTrain, 134, 1)
	if err != nil {
		t.Fatal(err)
	}
	schema := Schema{Direction: TrackToTrain}
	if err := validateMessage(schema, Message{ID: 3, Packets: []Packet{announcement}}); err == nil {
		t.Fatal("balise-only packet accepted in a radio message")
	}
}

func TestEuroloopRoundTripAndMediaGate(t *testing.T) {
	gradient, err := NewMinimalPacket(TrackToTrain, 21, 1)
	if err != nil {
		t.Fatal(err)
	}
	msg := LoopMessage{Header: LoopHeader{QUpDown: 1, MVersion: 0x30, QMedia: 1, NIDCountry: 44, NIDLoop: 55}, Packets: []Packet{gradient}}
	raw, bits, err := msg.MarshalBits()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeLoopMessage(raw, bits)
	if err != nil {
		t.Fatal(err)
	}
	raw2, bits2, err := decoded.MarshalBits()
	if err != nil {
		t.Fatal(err)
	}
	if bits != bits2 || !bytes.Equal(raw, raw2) {
		t.Fatal("Euroloop round trip changed bits")
	}

	rbcOnly, err := NewMinimalPacket(TrackToTrain, 15, 1)
	if err != nil {
		t.Fatal(err)
	}
	msg.Packets = []Packet{rbcOnly}
	if _, _, err := msg.MarshalBits(); err == nil {
		t.Fatal("RBC-only packet accepted on Euroloop")
	}
}
