// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtpvideo

import (
	"bufio"
	"bytes"
	"io"
	"testing"

	"github.com/makemytechnology/mmt-mcx/srtp"
)

var h264 = Config{Codec: CodecH264, PayloadType: 97, ClockRate: 90000, MTU: 1200, FrameRate: 30}
var h265 = Config{Codec: CodecH265, PayloadType: 96, ClockRate: 90000, MTU: 1200, FrameRate: 30}

func TestReadNAL(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want [][]byte
	}{
		{"two NALs with 3-byte start codes", bytes.Join([][]byte{{0, 0, 1}, {0x67, 0x42}, {0, 0, 1}, {0x68, 0xCE, 0x3C}}, nil), [][]byte{{0x67, 0x42}, {0x68, 0xCE, 0x3C}}},
		{"4-byte start code before second NAL", bytes.Join([][]byte{{0, 0, 0, 1}, {0x67, 0x42}, {0, 0, 0, 1}, {0x68, 0xCE}}, nil), [][]byte{{0x67, 0x42}, {0x68, 0xCE}}},
		{"internal zeros kept", bytes.Join([][]byte{{0, 0, 1}, {0x41, 0, 0, 0x42, 0x1E}, {0, 0, 1}, {0x65, 0x88}}, nil), [][]byte{{0x41, 0, 0, 0x42, 0x1E}, {0x65, 0x88}}},
		{"trailing zero of a 4-byte start code stripped", bytes.Join([][]byte{{0, 0, 1}, {0x41, 0x42}, {0, 0, 0, 1}, {0x65, 0x88}}, nil), [][]byte{{0x41, 0x42}, {0x65, 0x88}}},
		{"single NAL", []byte{0, 0, 1, 0x67, 0x42, 0, 0x1E}, [][]byte{{0x67, 0x42, 0, 0x1E}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := bufio.NewReader(bytes.NewReader(c.in))
			var got [][]byte
			for {
				nal, err := ReadNAL(r)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, nal)
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %d NALs, want %d", len(got), len(c.want))
			}
			for i := range got {
				if !bytes.Equal(got[i], c.want[i]) {
					t.Fatalf("NAL %d: %x want %x", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestBuildPacketHeader(t *testing.T) {
	p := NewTestPublisher(h264, 0xCAFEBABE, 100, 9000)
	pkt := p.BuildPacket([]byte{0x67, 0x42, 0x00}, true)
	if len(pkt) != 15 || pkt[0] != 0x80 || pkt[1] != 0xE1 || uint16(pkt[2])<<8|uint16(pkt[3]) != 101 || !bytes.Equal(pkt[12:], []byte{0x67, 0x42, 0x00}) {
		t.Fatalf("packet % x", pkt)
	}
	if pkt := NewTestPublisher(h265, 1, 0, 0).BuildPacket([]byte{0xAB}, false); pkt[1] != 0x60 {
		t.Fatalf("H265 PT byte %#02x", pkt[1])
	}
}

func TestWirePacketSRTPAndRollover(t *testing.T) {
	key := []byte{0xe1, 0xf9, 0x7a, 0x0d, 0x3e, 0x01, 0x8b, 0xe0, 0xd6, 0x4f, 0xa3, 0x2c, 0x06, 0xde, 0x41, 0x39}
	salt := []byte{0x0e, 0xc6, 0x75, 0xad, 0x49, 0x8a, 0xfe, 0xeb, 0xb6, 0x96, 0x0b, 0x3a, 0xab, 0xe6}
	tx, err := srtp.NewSession(key, salt)
	if err != nil {
		t.Fatal(err)
	}
	rx, _ := srtp.NewSession(key, salt)
	cfg := h264
	cfg.Protector = tx
	p := NewTestPublisher(cfg, 0xCAFEBABE, 0xfffe, 0)
	p.SetROCState(0xfffe, 1)
	first, err := p.WirePacket([]byte("frame-one"), false)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := rx.Unprotect(first, 0); err != nil || !bytes.Equal(plain[12:], []byte("frame-one")) {
		t.Fatalf("first SRTP packet: %x %v", plain, err)
	}
	if bytes.Equal(first[12:len(first)-10], []byte("frame-one")) {
		t.Fatal("payload was not encrypted")
	}
	second, err := p.WirePacket([]byte("frame-two"), true)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := rx.Unprotect(second, 1); err != nil || !bytes.Equal(plain[12:], []byte("frame-two")) {
		t.Fatalf("rollover SRTP packet: %x %v", plain, err)
	}
	if p.ROC() != 1 {
		t.Fatalf("ROC %d, want 1", p.ROC())
	}
}

func TestH264Packetiser(t *testing.T) {
	nal := []byte{0x65, 0x88, 0x84, 0x21}
	if pkts := PacketizeH264(nal, 1200); len(pkts) != 1 || !bytes.Equal(pkts[0], nal) {
		t.Fatalf("single NAL must pass through: %x", pkts)
	}
	header := byte(0x65)
	body := make([]byte, 5000)
	for i := range body {
		body[i] = byte(i)
	}
	pkts := PacketizeH264(append([]byte{header}, body...), 1200)
	if len(pkts) < 4 {
		t.Fatalf("fragments %d", len(pkts))
	}
	var re []byte
	for i, p := range pkts {
		if len(p) > 1200 || p[0] != (header&0xE0)|28 || p[1]&0x1F != header&0x1F {
			t.Fatalf("fragment %d header % x", i, p[:2])
		}
		s, e := p[1]&0x80 != 0, p[1]&0x40 != 0
		if (i == 0) != s || (i == len(pkts)-1) != e {
			t.Fatalf("fragment %d S=%v E=%v", i, s, e)
		}
		re = append(re, p[2:]...)
	}
	if !bytes.Equal(re, body) {
		t.Fatal("reassembly differs")
	}
	if pkts := PacketizeH264([]byte{0x65, 0xFF}, 100); len(pkts) != 1 {
		t.Fatalf("tiny NAL: %v", pkts)
	}
}

func TestH265Packetiser(t *testing.T) {
	nal := []byte{0x26, 0x01, 0xAA, 0xBB, 0xCC}
	if pkts := PacketizeH265(nal, 1200); len(pkts) != 1 || !bytes.Equal(pkts[0], nal) {
		t.Fatalf("single NAL must pass through: %x", pkts)
	}
	body := make([]byte, 4500)
	for i := range body {
		body[i] = byte(i)
	}
	pkts := PacketizeH265(append([]byte{19 << 1, 0x01}, body...), 1200)
	if len(pkts) < 4 {
		t.Fatalf("fragments %d", len(pkts))
	}
	var re []byte
	for i, p := range pkts {
		if len(p) > 1200 || p[0] != 49<<1 || p[1] != 0x01 || p[2]&0x3F != 19 {
			t.Fatalf("fragment %d header % x", i, p[:3])
		}
		s, e := p[2]&0x80 != 0, p[2]&0x40 != 0
		if (i == 0) != s || (i == len(pkts)-1) != e {
			t.Fatalf("fragment %d S=%v E=%v", i, s, e)
		}
		re = append(re, p[3:]...)
	}
	if !bytes.Equal(re, body) {
		t.Fatal("reassembly differs")
	}
}

func TestPacketizeDispatchAndConfig(t *testing.T) {
	nal := make([]byte, 2000)
	nal[0] = 0x65
	c := h264
	c.MTU = 1000
	if pkts := Packetize(c, nal); len(pkts) < 2 || pkts[0][0]&0x1F != 28 {
		t.Fatalf("H264 dispatch: %d", len(pkts))
	}
	c = h265
	c.MTU = 1000
	if pkts := Packetize(c, nal); len(pkts) < 2 || (pkts[0][0]>>1)&0x3F != 49 {
		t.Fatalf("H265 dispatch: %d", len(pkts))
	}
	for _, bad := range []Config{{Codec: CodecH264, PayloadType: 10, ClockRate: 90000, MTU: 1200, FrameRate: 30}, {Codec: CodecH264, PayloadType: 97, ClockRate: 8000, MTU: 1200, FrameRate: 30},
		{Codec: CodecH264, PayloadType: 97, ClockRate: 90000, MTU: 2, FrameRate: 30}, {Codec: CodecH264, PayloadType: 97, ClockRate: 90000, MTU: 1200}} {
		if err := bad.validate(); err == nil {
			t.Fatalf("config %+v must be refused", bad)
		}
	}
	if _, err := ParseCodec("VP8"); err == nil {
		t.Fatal("VP8 must be refused")
	}
	if c, _ := ParseCodec("hevc"); c != CodecH265 {
		t.Fatal("hevc alias")
	}
}
