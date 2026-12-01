// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import (
	"encoding/hex"
	"strings"
	"testing"
)

// TestEncodeRED_WirePins pins the RFC 2198 §3 octet layout by hand: one
// redundant block (PT 0x64, timestamp offset 1, 1-octet data "A") and
// the primary (PT 0x64, 2-octet data "BC").
//
// Redundant header (F=1, 4 octets): byte0 = 0x80|0x64 = 0xE4;
// (offset<<10)|length = (1<<10)|1 = 0x401 -> 00 04 01.
// Primary header (F=0, 1 octet): 0x64.
// Data: "A" then "BC".
func TestEncodeRED_WirePins(t *testing.T) {
	blocks := []Block{
		{PayloadType: 0x64, TimestampOffset: 1, Data: []byte("A")},
		{PayloadType: 0x64, Data: []byte("BC")},
	}
	got, err := EncodeRED(blocks)
	if err != nil {
		t.Fatal(err)
	}
	want := "e4000401" + "64" + hex.EncodeToString([]byte("A")) + hex.EncodeToString([]byte("BC"))
	if hex.EncodeToString(got) != want {
		t.Fatalf("wire\n%s\nwant\n%s", hex.EncodeToString(got), want)
	}
	back, err := DecodeRED(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 || back[0].TimestampOffset != 1 || string(back[0].Data) != "A" || string(back[1].Data) != "BC" || back[1].TimestampOffset != 0 {
		t.Fatalf("round trip: %+v", back)
	}
}

// TestEncodeDecodeRED_MultiGeneration round-trips 3 redundant
// generations plus the primary (the RFC 4103 §4-recommended shape).
func TestEncodeDecodeRED_MultiGeneration(t *testing.T) {
	blocks := []Block{
		{PayloadType: 98, TimestampOffset: 900, Data: []byte("oldest")},
		{PayloadType: 98, TimestampOffset: 600, Data: []byte("middle")},
		{PayloadType: 98, TimestampOffset: 300, Data: []byte("newest")},
		{PayloadType: 98, Data: []byte("primary")},
	}
	wire, err := EncodeRED(blocks)
	if err != nil {
		t.Fatal(err)
	}
	back, err := DecodeRED(wire)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 4 {
		t.Fatalf("got %d blocks, want 4", len(back))
	}
	for i, b := range blocks {
		if string(back[i].Data) != string(b.Data) || back[i].TimestampOffset != b.TimestampOffset || back[i].PayloadType != b.PayloadType {
			t.Fatalf("block %d: got %+v, want %+v", i, back[i], b)
		}
	}
}

// TestEncodeRED_FieldLimits proves the RFC 2198 §3 field widths are
// enforced rather than silently truncated.
func TestEncodeRED_FieldLimits(t *testing.T) {
	cases := []struct {
		name   string
		blocks []Block
		want   string
	}{
		{"no blocks", nil, "at least the primary"},
		{"redundant payload type too large", []Block{{PayloadType: 0x80, Data: []byte("x")}, {PayloadType: 1, Data: []byte("y")}}, "7-bit field"},
		{"primary payload type too large", []Block{{PayloadType: 1, Data: []byte("x")}, {PayloadType: 0x80, Data: []byte("y")}}, "7-bit field"},
		{"timestamp offset too large", []Block{{PayloadType: 1, TimestampOffset: 0x4000, Data: []byte("x")}, {PayloadType: 1, Data: []byte("y")}}, "14-bit field"},
		{"redundant block too long", []Block{{PayloadType: 1, Data: make([]byte, 1024)}, {PayloadType: 1, Data: []byte("y")}}, "10-bit block-length field"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := EncodeRED(c.blocks); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want containing %q", err, c.want)
			}
		})
	}
}

// TestDecodeRED_Truncated proves a truncated RED payload is refused,
// not read past its end.
func TestDecodeRED_Truncated(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
	}{
		{"empty", nil},
		{"redundant header cut short", []byte{0xE4, 0x00}},
		{"data shorter than declared length", []byte{0xE4, 0x00, 0x04, 0x01, 0x64}}, // header says 1 octet of redundant data, none follows before EOF
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := DecodeRED(c.in); err == nil {
				t.Fatalf("DecodeRED(%x): want an error", c.in)
			}
		})
	}
}
