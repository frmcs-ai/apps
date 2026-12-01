// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package amrwb

import (
	"bytes"
	"testing"
)

func TestOctetAlignedRoundTrip(t *testing.T) {
	frames := []Frame{
		{Type: 8, Quality: true, Speech: bytes.Repeat([]byte{0xA5}, 60)},
		{Type: 9, Quality: true, Speech: bytes.Repeat([]byte{0x5A}, 5)},
	}
	wire, err := MarshalOctetAligned(15, frames)
	if err != nil {
		t.Fatal(err)
	}
	cmr, out, err := ParseOctetAligned(wire)
	if err != nil {
		t.Fatal(err)
	}
	if cmr != 15 || len(out) != 2 || !bytes.Equal(out[0].Speech, frames[0].Speech) || !bytes.Equal(out[1].Speech, frames[1].Speech) {
		t.Fatalf("roundtrip mismatch: cmr=%d frames=%+v", cmr, out)
	}
}

func TestReservedFrameRejected(t *testing.T) {
	if _, err := MarshalOctetAligned(15, []Frame{{Type: 10}}); err == nil {
		t.Fatal("reserved frame type accepted")
	}
	if _, _, err := ParseOctetAligned([]byte{0xF0, 10 << 3}); err == nil {
		t.Fatal("reserved frame type parsed")
	}
}
