// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset037

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
	"time"
)

func TestALEPublishedChecksumVectors(t *testing.T) {
	vectors := map[string]string{
		"001e011a00000101": "1089",
		"0021011a00000102": "f38e",
		"0011011a00010103": "8d12",
		"002a011a00020103": "c6e0",
		"000b011a00030104": "57a0",
	}
	for headerHex, wantHex := range vectors {
		header, _ := hex.DecodeString(headerHex)
		want, _ := hex.DecodeString(wantHex)
		if got := aleFCS16(header); got != uint16(want[0])<<8|uint16(want[1]) {
			t.Fatalf("FCS(%s)=%04x want %s", headerHex, got, wantHex)
		}
	}
}

func TestALERoundTripAndStreamRead(t *testing.T) {
	in := ALEPacket{Header: ALEHeader{Version: 1, ApplicationType: ApplicationATO, TSequence: 7, NormalLink: true, PacketType: ALEData}, UserData: []byte("journey-profile")}
	wire, err := in.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadALE(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	if got.Header != in.Header || !bytes.Equal(got.UserData, in.UserData) {
		t.Fatalf("got=%+v", got)
	}
	wire[3] ^= 1
	if _, _, err := ParseALE(wire); !errors.Is(err, ErrALEChecksum) {
		t.Fatalf("tamper error=%v", err)
	}
}

func TestCFMConnectionPrimitiveSequence(t *testing.T) {
	now := time.Unix(100, 0)
	client := NewCFMConnection("session-1", CFMInitiator, ApplicationETCS)
	server := NewCFMConnection("session-1", CFMResponder, ApplicationETCS)
	au1, err := client.ConnectRequest(now, 0x100001, 0x100002, []byte("AU1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.ReceiveAU1(now, au1); err != nil {
		t.Fatal(err)
	}
	au2, err := server.ConnectResponse(0x100002, []byte("AU2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ReceiveAU2(au2); err != nil {
		t.Fatal(err)
	}
	data, err := client.DataRequest([]byte("MA"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := server.ReceiveData(data)
	if err != nil || string(got) != "MA" {
		t.Fatalf("data=%q err=%v", got, err)
	}
	di, err := client.DisconnectRequest(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.ReceiveDisconnect(di); err != nil {
		t.Fatal(err)
	}
}

func TestCFMConnectionEstablishmentDeadline(t *testing.T) {
	now := time.Unix(100, 0)
	c := NewCFMConnection("session-1", CFMInitiator, ApplicationATO)
	if _, err := c.ConnectRequest(now, 1, 2, nil); err != nil {
		t.Fatal(err)
	}
	if reason, expired := c.CheckDeadline(now.Add(5 * time.Second)); !expired || reason != DisconnectTemporary || c.State != CFMFailed {
		t.Fatalf("expired=%v reason=%d state=%q", expired, reason, c.State)
	}
}
