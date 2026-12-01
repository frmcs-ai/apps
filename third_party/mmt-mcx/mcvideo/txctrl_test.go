// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcvideo

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// TestTransmissionRequest_WirePins pins TS 24.581 §9.1.2/§9.1.3 on a
// Transmission Request (MCV0 subtype 0): V=2, PT=204, length in words
// minus one, SSRC, name, then the Transmission Priority field (ID 0,
// length 2, value + spare) and the Transmission Indicator (ID 13,
// length 2, A-bit set).
func TestTransmissionRequest_WirePins(t *testing.T) {
	m := NewTransmissionRequest(0x11223344, 7, IndicatorNormalCall)
	b, err := m.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	want := "80cc0004" + "11223344" + "4d435630" + "00020700" + "0d028000"
	if hex.EncodeToString(b) != want {
		t.Fatalf("wire %s want %s", hex.EncodeToString(b), want)
	}
	back, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if back.Name != NameClientToServer || back.Subtype != TransmissionRequest || back.AckRequired || back.SSRC != 0x11223344 {
		t.Fatalf("header %+v", back)
	}
	if p, ok := back.Priority(); !ok || p != 7 {
		t.Fatalf("priority %d %v", p, ok)
	}
	if v, ok := back.First(FieldTransmissionIndicator); !ok || !bytes.Equal(v, []byte{0x80, 0x00}) {
		t.Fatalf("indicator %x", v)
	}
	if back.String() != "Transmission Request" {
		t.Fatalf("name %q", back.String())
	}
}

// TestGranted_AckBitAndSSRCFields — MCV1 subtype 0 with the ack bit set
// (0x90 first octet: V=2, subtype 1_0000), Duration length 2, Video SSRC
// field ID 24 length 6 (SSRC + two spare octets, §9.2.3.23).
func TestGranted_AckBitAndSSRCFields(t *testing.T) {
	m := NewTransmissionGranted(0xAABBCCDD, 30, 0xCAFEBABE, 5, IndicatorNormalCall, true)
	b, err := m.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != 0x90 || string(b[8:12]) != "MCV1" {
		t.Fatalf("header % x", b[:12])
	}
	// Video SSRC field: 18 06 CA FE BA BE 00 00 — 8 octets, already aligned.
	if !bytes.Contains(b, []byte{0x18, 0x06, 0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00}) {
		t.Fatalf("video SSRC field missing in % x", b)
	}
	back, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if !back.AckRequired || back.Subtype != TransmissionGranted {
		t.Fatalf("parsed %+v", back)
	}
	if d, ok := back.Duration(); !ok || d != 30 {
		t.Fatalf("duration %d", d)
	}
	if s, ok := back.VideoSSRC(); !ok || s != 0xCAFEBABE {
		t.Fatalf("video ssrc %x", s)
	}
	ack := NewTransmissionControlAck(0x01020304, SourceParticipant, back)
	ab, _ := ack.MarshalBinary()
	pa, err := Parse(ab)
	if err != nil || pa.Name != NameBoth || pa.Subtype != TransmissionControlAck {
		t.Fatalf("ack %+v %v", pa, err)
	}
	if v, _ := pa.First(FieldMessageName); string(v[:4]) != "MCV1" || len(v) != 6 {
		t.Fatalf("message name field %q", v)
	}
	if v, _ := pa.First(FieldMessageType); v[0] != 0x10 { // ack bit + subtype 0
		t.Fatalf("message type %x", v)
	}
}

// TestRejectCause_PhrasePadding — a Reject Cause with a phrase is padded
// to a multiple of four octets and decodes back to the same text.
func TestRejectCause_PhrasePadding(t *testing.T) {
	m := NewTransmissionRejected(1, RejectReceiveOnly, "receive only", 0, false)
	b, err := m.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if len(b)%4 != 0 {
		t.Fatalf("not aligned: %d", len(b))
	}
	back, _ := Parse(b)
	c, phrase, ok := back.RejectCause()
	if !ok || c != RejectReceiveOnly || phrase != "receive only" {
		t.Fatalf("cause %d %q", c, phrase)
	}
	if back.String() != "Transmission Rejected" {
		t.Fatal(back.String())
	}
}

// TestParse_Rejections — foreign names, short packets, bad lengths and
// truncated fields are refused; unknown fields are kept for the receiver
// to ignore (§9.1.4).
func TestParse_Rejections(t *testing.T) {
	good, _ := NewTransmissionIdle(9, 1, 0, false).MarshalBinary()
	bad := append([]byte(nil), good...)
	copy(bad[8:12], "MCPT")
	if _, err := Parse(bad); err != ErrNotMCV {
		t.Fatalf("foreign name: %v", err)
	}
	if _, err := Parse(good[:8]); err != ErrShortPacket {
		t.Fatalf("short: %v", err)
	}
	long := append([]byte(nil), good...)
	long[3] = 0x20
	if _, err := Parse(long); err == nil {
		t.Fatal("length beyond packet must be refused")
	}
	trunc := append([]byte(nil), good...)
	trunc[13] = 9 // sequence-number field claims 9 octets
	if _, err := Parse(trunc); err == nil {
		t.Fatal("truncated field must be refused")
	}
	withUnknown := Message{Name: NameBoth, Subtype: TransmissionEndResponse, SSRC: 3, Fields: []Field{{ID: 200, Value: []byte{1, 2, 3}}, VideoSSRCField(5)}}
	wb, _ := withUnknown.MarshalBinary()
	p, err := Parse(wb)
	if err != nil || len(p.Fields) != 2 || p.Fields[0].ID != 200 || len(p.Fields[0].Value) != 3 {
		t.Fatalf("unknown field kept: %+v %v", p, err)
	}
	if _, err := (Message{Name: "MCV9"}).MarshalBinary(); err == nil {
		t.Fatal("unknown name must be refused")
	}
}
