// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttfloor

import (
	"errors"
	"testing"
)

func TestFloorRequestRoundTrip(t *testing.T) {
	in := Message{
		Subtype: FloorRequest,
		SSRC:    0x12345678,
		Fields: []Field{
			FloorPriorityField(224),
			StringField(FieldFunctionalAlias, "sip:driver@rail.example"),
		},
	}
	wire, err := in.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(wire)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subtype != FloorRequest || got.SSRC != in.SSRC || got.Priority() != 224 {
		t.Fatalf("decoded request: %+v", got)
	}
	if len(wire)%4 != 0 {
		t.Fatalf("wire length %d is not 32-bit aligned", len(wire))
	}
}

func TestHeaderMatchesRTCPAPPLayout(t *testing.T) {
	wire, err := (Message{Subtype: FloorIdle, AckRequired: true, SSRC: 1}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if wire[0] != 0x95 || wire[1] != 0xcc || string(wire[8:12]) != "MCPT" {
		t.Fatalf("RTCP APP header: %x", wire[:12])
	}
}

func TestRejectsWrongApplicationName(t *testing.T) {
	wire, _ := (Message{Subtype: FloorRequest}).MarshalBinary()
	copy(wire[8:12], "NOPE")
	_, err := Parse(wire)
	if !errors.Is(err, ErrNotMCPT) {
		t.Fatalf("got %v, want ErrNotMCPT", err)
	}
}
