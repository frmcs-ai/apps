// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"

	"github.com/makemytechnology/mmt-mcx/amrwb"
)

func TestMediaServerAcceptsRTPAMRWB(t *testing.T) {
	payload, err := amrwb.MarshalOctetAligned(15, []amrwb.Frame{{Type: 8, Quality: true, Speech: bytes.Repeat([]byte{0xA5}, 60)}})
	if err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 12+len(payload))
	p[0], p[1] = 0x80, 97
	binary.BigEndian.PutUint16(p[2:4], 10)
	binary.BigEndian.PutUint32(p[4:8], 320)
	binary.BigEndian.PutUint32(p[8:12], 0x12345678)
	copy(p[12:], payload)
	s := &mediaServer{}
	if err := s.accept(&net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 40000}, p); err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	if snap["packets"] != uint64(1) || snap["frames"] != uint64(1) || snap["lastSSRC"] != uint32(0x12345678) {
		t.Fatalf("snapshot: %+v", snap)
	}
}

func TestMediaServerRejectsMalformedAMRWB(t *testing.T) {
	p := make([]byte, 14)
	p[0], p[1] = 0x80, 97
	p[12], p[13] = 0xF0, 10<<3 // reserved FT=10
	if err := (&mediaServer{}).accept(&net.UDPAddr{}, p); err == nil {
		t.Fatal("reserved frame type accepted")
	}
}
