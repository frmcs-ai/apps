// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset147

import (
	"bytes"
	"testing"
)

func TestURI_Roundtrip(t *testing.T) {
	cases := []struct {
		name string
		u    URIForm
		want string
	}{
		{"full", URIForm{Device: "tcms", Function: "telemetry", Vehicle: "car01", Consist: "consist1", Train: "ICE417"}, "tcms.telemetry@car01.consist1.ICE417"},
		{"no device", URIForm{Function: "telemetry", Vehicle: "car01", Consist: "consist1"}, "telemetry@car01.consist1"},
		{"train only", URIForm{Device: "gw", Train: "ICE417"}, "gw@ICE417"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.u.String()
			if got != tc.want {
				t.Fatalf("String: got %q want %q", got, tc.want)
			}
			back, err := ParseURI(got)
			if err != nil {
				t.Fatal(err)
			}
			if back.String() != tc.want {
				t.Fatalf("roundtrip: got %q want %q", back.String(), tc.want)
			}
		})
	}
}

func TestParseURI_Errors(t *testing.T) {
	if _, err := ParseURI(""); err == nil {
		t.Fatal("empty must fail")
	}
	if _, err := ParseURI("no-at-sign"); err == nil {
		t.Fatal("missing @ must fail")
	}
	if _, err := ParseURI("dev@a.b.c.d"); err == nil {
		t.Fatal("too many address segments must fail")
	}
}

func TestPDTelegram_Roundtrip(t *testing.T) {
	in := PDTelegram{
		Header:  PDHeader{ComID: 0x1001, SeqNo: 42},
		Payload: []byte("train-speed=180;pos=2345"),
	}
	raw := in.Encode()
	back, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if back.Header.ComID != in.Header.ComID || back.Header.SeqNo != in.Header.SeqNo {
		t.Fatalf("header mismatch: %+v vs %+v", back.Header, in.Header)
	}
	if back.Header.Version != TRDPVersion || back.Header.Type != TelegramPD {
		t.Fatalf("defaults not applied: %+v", back.Header)
	}
	if !bytes.Equal(back.Payload, in.Payload) {
		t.Fatalf("payload mismatch: %q vs %q", back.Payload, in.Payload)
	}
}

func TestDecode_Short(t *testing.T) {
	if _, err := Decode([]byte{1, 2, 3}); err == nil {
		t.Fatal("short frame should fail")
	}
}

func TestDecode_ChecksumMismatch(t *testing.T) {
	raw := PDTelegram{Header: PDHeader{ComID: 1}, Payload: []byte("x")}.Encode()
	raw[len(raw)-1] ^= 0xFF
	if _, err := Decode(raw); err == nil {
		t.Fatal("checksum mismatch should fail")
	}
}
