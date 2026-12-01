// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset098

import (
	"bytes"
	"testing"
	"time"
)

func TestEncodeDecode_TTSRoundTrip(t *testing.T) {
	msg := Message{
		Header: Header{
			MsgType: MsgApplicationTTS,
			SeqNo:   42,
			TTS:     TTS{Sender: 100, LastReceiver: 80, LastMessageReceived: 90},
		},
		Payload: []byte("hello rbc"),
	}
	raw := msg.Encode()
	if len(raw) != HeaderSizeTTS+len(msg.Payload) {
		t.Fatalf("wire length=%d", len(raw))
	}
	back, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if back.Header != msg.Header || !bytes.Equal(back.Payload, msg.Payload) {
		t.Fatalf("round trip got=%+v want=%+v", back, msg)
	}
}

func TestEncodeDecode_ECRoundTrip(t *testing.T) {
	msg := Message{
		Header:  Header{MsgType: MsgApplicationEC, SeqNo: 7, ECCounter: 99},
		Payload: []byte("handover"),
	}
	back, err := Decode(msg.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if back.Header != msg.Header || !bytes.Equal(back.Payload, msg.Payload) {
		t.Fatalf("round trip got=%+v", back)
	}
}

func TestDecodeRejectsReservedTypeAndShortFrame(t *testing.T) {
	if _, err := Decode([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected short-frame error")
	}
	raw := make([]byte, HeaderSizeTTS)
	raw[0] = 0x7f
	if _, err := Decode(raw); err == nil {
		t.Fatal("expected reserved type error")
	}
}

func TestSequenceGuard(t *testing.T) {
	var g SequenceGuard
	if err := g.Accept(100); err != nil {
		t.Fatal(err)
	}
	if err := g.Accept(101); err != nil {
		t.Fatal(err)
	}
	if err := g.Accept(101); err == nil {
		t.Fatal("expected repetition rejection")
	}
	if err := g.Accept(99); err == nil {
		t.Fatal("expected resequencing rejection")
	}

	g = SequenceGuard{MaxAdvance: 7}
	_ = g.Accept(65531)
	if err := g.Accept(2); err != nil {
		t.Fatalf("16-bit wrap should be accepted within N: %v", err)
	}
	g = SequenceGuard{MaxAdvance: 2}
	_ = g.Accept(10)
	if err := g.Accept(13); err == nil {
		t.Fatal("gap larger than N must release the safe connection")
	}
}

func TestFreshnessWindowUsesTenMillisecondTicks(t *testing.T) {
	now := time.Unix(1_700_000_030, 0)
	window := FreshnessWindow(60 * time.Second)
	fresh := uint32(now.Add(-30*time.Second).UnixMilli() / 10)
	stale := uint32(now.Add(-90*time.Second).UnixMilli() / 10)
	if err := window.CheckFresh(now, fresh); err != nil {
		t.Fatalf("within window: %v", err)
	}
	if err := window.CheckFresh(now, stale); err == nil {
		t.Fatal("stale timestamp should fail")
	}
}

func TestTTSOffsetMustBeEstablished(t *testing.T) {
	var bounds TTSOffsetBounds
	if err := bounds.Check(100, 90); err == nil {
		t.Fatal("uninitialised TTS offset must fail closed")
	}
	bounds = TTSOffsetBounds{MinTicks: 4, MaxTicks: 6, Validity: time.Second, Ready: true}
	if err := bounds.Check(105, 100); err != nil {
		t.Fatalf("valid offset interval: %v", err)
	}
}

func TestMessageTypeString(t *testing.T) {
	if MsgApplicationTTS.String() != "ApplicationTTS" || MsgApplicationEC.String() != "ApplicationEC" {
		t.Fatal("known types must render by name")
	}
	if got := MessageType(0x7f).String(); got != "UNK(0x7F)" {
		t.Fatalf("unknown: %q", got)
	}
}
