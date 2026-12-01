// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset037

import (
	"bytes"
	"testing"
)

func TestPDU_Roundtrip(t *testing.T) {
	cases := []struct {
		name string
		pdu  PDU
	}{
		{"connect", PDU{Header: Header{Type: PDUConnect, SeqNo: 1}, Payload: []byte("connect-body")}},
		{"data", PDU{Header: Header{Type: PDUData, SeqNo: 42}, Payload: []byte("train position")}},
		{"hp_data", PDU{Header: Header{Type: PDUHPData, SeqNo: 43}, Payload: []byte("EMERGENCY BRAKE")}},
		{"keepalive", PDU{Header: Header{Type: PDUKeepAlive, SeqNo: 0}, Payload: nil}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.pdu.Encode()
			back, n, err := Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			if n != len(raw) {
				t.Fatalf("consumed %d, want %d", n, len(raw))
			}
			if back.Header != tc.pdu.Header {
				t.Fatalf("header: got %+v want %+v", back.Header, tc.pdu.Header)
			}
			if !bytes.Equal(back.Payload, tc.pdu.Payload) {
				t.Fatalf("payload: got %q want %q", back.Payload, tc.pdu.Payload)
			}
		})
	}
}

func TestPDU_Stream(t *testing.T) {
	// Encode two PDUs back-to-back, decode them sequentially.
	p1 := PDU{Header: Header{Type: PDUData, SeqNo: 1}, Payload: []byte("first")}
	p2 := PDU{Header: Header{Type: PDUData, SeqNo: 2}, Payload: []byte("second")}
	stream := append(p1.Encode(), p2.Encode()...)

	got1, n, err := Decode(stream)
	if err != nil {
		t.Fatal(err)
	}
	got2, _, err := Decode(stream[n:])
	if err != nil {
		t.Fatal(err)
	}
	if string(got1.Payload) != "first" || string(got2.Payload) != "second" {
		t.Fatalf("stream split wrong: %q %q", got1.Payload, got2.Payload)
	}
}

func TestConnectRequest_Roundtrip(t *testing.T) {
	in := ConnectRequest{EtcsID: 0x12345678, PeerEtcsID: 0x9ABCDEF0, ProtocolVer: 4, PriorityMask: 0x01}
	buf := in.Encode()
	out, err := DecodeConnectRequest(buf)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("mismatch\n got %+v\n want %+v", out, in)
	}
}

func TestDisconnectBody_Roundtrip(t *testing.T) {
	in := DisconnectBody{Cause: CausePeerUnreachable, Diagnostic: []byte("link lost")}
	buf := in.Encode()
	out, err := DecodeDisconnectBody(buf)
	if err != nil {
		t.Fatal(err)
	}
	if out.Cause != in.Cause || !bytes.Equal(out.Diagnostic, in.Diagnostic) {
		t.Fatalf("mismatch\n got %+v\n want %+v", out, in)
	}
}

func TestDecode_Short(t *testing.T) {
	if _, _, err := Decode([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected short-frame error")
	}
}

func TestPDU_IsData(t *testing.T) {
	if !(PDU{Header: Header{Type: PDUData}}).IsData() {
		t.Fatal("PDUData should report IsData")
	}
	if (PDU{Header: Header{Type: PDUConnect}}).IsData() {
		t.Fatal("PDUConnect should not report IsData")
	}
}
