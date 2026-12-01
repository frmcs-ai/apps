// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import (
	"encoding/binary"
	"strings"
	"testing"
)

func newTestSender(t *testing.T, generations int, redPT uint8) *Sender {
	t.Helper()
	s, err := NewSender(SenderConfig{PayloadTypeT140: 100, PayloadTypeRED: redPT, Generations: generations, MaxPacketBytes: 1200})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func tick(t *testing.T, s *Sender, text string) []byte {
	t.Helper()
	if err := s.TypeText(text); err != nil {
		t.Fatal(err)
	}
	pkt, sent, err := s.Tick()
	if err != nil {
		t.Fatal(err)
	}
	if !sent {
		t.Fatal("Tick did not send a packet for pending text")
	}
	return pkt
}

func pktSeq(pkt []byte) uint16 { return binary.BigEndian.Uint16(pkt[2:4]) }

func statInt(m map[string]any, k string) int {
	if v, ok := m[k]; ok {
		return v.(int)
	}
	return 0
}

// TestSenderReceiver_RoundTripNoLoss round-trips typed text through
// packetisation (RFC 4103) and reassembly with every packet delivered.
func TestSenderReceiver_RoundTripNoLoss(t *testing.T) {
	s := newTestSender(t, 2, 98)
	r, err := NewReceiver(ReceiverConfig{PayloadTypeT140: 100, PayloadTypeRED: 98})
	if err != nil {
		t.Fatal(err)
	}
	words := []string{"Help", ", ", "I ", "need ", "police ", "now"}
	var want strings.Builder
	for _, w := range words {
		want.WriteString(w)
		pkt := tick(t, s, w)
		res, err := r.Receive(pkt)
		if err != nil {
			t.Fatal(err)
		}
		if res.Text != w {
			t.Fatalf("Receive: got %q, want %q", res.Text, w)
		}
		if len(res.Loss) != 0 {
			t.Fatalf("unexpected loss on a fully delivered stream: %+v", res.Loss)
		}
	}
	if got := r.Text(); got != want.String() {
		t.Fatalf("assembled text = %q, want %q", got, want.String())
	}
}

// TestSenderReceiver_IdleTickSendsNothingAndMarksNextPacket pins RFC
// 4103 §3.5's marker-bit rule: set on the first packet of the session
// and on the first packet after an idle period, clear otherwise. It
// also proves an idle Tick call sends no packet at all.
func TestSenderReceiver_IdleTickSendsNothingAndMarksNextPacket(t *testing.T) {
	s := newTestSender(t, 0, 0)
	pkt1 := tick(t, s, "A")
	if pkt1[1]&0x80 == 0 {
		t.Fatal("first packet of the session must carry Marker=1 (RFC 4103 §3.5)")
	}
	if _, sent, err := s.Tick(); err != nil || sent {
		t.Fatalf("idle Tick: sent=%v err=%v, want sent=false and no error", sent, err)
	}
	pkt2 := tick(t, s, "B")
	if pkt2[1]&0x80 == 0 {
		t.Fatal("first packet after an idle period must carry Marker=1 (RFC 4103 §3.5)")
	}
	pkt3 := tick(t, s, "C") // no idle Tick before this one
	if pkt3[1]&0x80 != 0 {
		t.Fatal("a packet with no preceding idle period must not carry Marker=1")
	}
	if pktSeq(pkt1)+1 != pktSeq(pkt2) || pktSeq(pkt2)+1 != pktSeq(pkt3) {
		t.Fatalf("sequence numbers must increment by 1 per sent packet: %d, %d, %d", pktSeq(pkt1), pktSeq(pkt2), pktSeq(pkt3))
	}
}

// TestSenderReceiver_RedundancyRecoversOneLostPacket proves the RFC
// 2198 redundancy in RFC 4103 does its job: a single dropped packet
// costs nothing once its generation's data reappears, redundant, in a
// later packet.
func TestSenderReceiver_RedundancyRecoversOneLostPacket(t *testing.T) {
	s := newTestSender(t, 2, 98)
	r, err := NewReceiver(ReceiverConfig{PayloadTypeT140: 100, PayloadTypeRED: 98})
	if err != nil {
		t.Fatal(err)
	}
	chars := []string{"H", "e", "l", "l", "o"}
	pkts := make([][]byte, len(chars))
	for i, c := range chars {
		pkts[i] = tick(t, s, c)
	}
	for i, p := range pkts {
		if i == 2 { // drop the first 'l' (seq base+2); 2 generations of redundancy must cover it
			continue
		}
		if _, err := r.Receive(p); err != nil {
			t.Fatalf("Receive packet %d: %v", i, err)
		}
	}
	if got := r.Text(); got != "Hello" {
		t.Fatalf("assembled text = %q, want %q — redundancy should have recovered the dropped packet", got, "Hello")
	}
	stats := r.Stats()
	if statInt(stats, "recovered_blocks") < 1 {
		t.Fatalf("stats = %+v, want recovered_blocks >= 1", stats)
	}
	if statInt(stats, "unrecoverable_blocks") != 0 {
		t.Fatalf("stats = %+v, want no unrecoverable blocks", stats)
	}
}

// TestSenderReceiver_LossExceedingRedundancyIsReported drops 3
// consecutive packets against only 1 redundant generation: the packet
// immediately after the gap can recover only its immediate
// predecessor, so 2 of the 3 are genuinely, unrecoverably lost. The
// test proves that loss is reported (a LossEvent naming exactly those
// 2 sequence numbers) and marked in the text (RFC 4103 §5.3's missing
// text marker) rather than silently closed over.
func TestSenderReceiver_LossExceedingRedundancyIsReported(t *testing.T) {
	s := newTestSender(t, 1, 98) // only 1 redundant generation
	r, err := NewReceiver(ReceiverConfig{PayloadTypeT140: 100, PayloadTypeRED: 98})
	if err != nil {
		t.Fatal(err)
	}
	chars := []string{"A", "B", "C", "D", "E", "F"}
	pkts := make([][]byte, len(chars))
	for i, c := range chars {
		pkts[i] = tick(t, s, c)
	}
	base := pktSeq(pkts[0])
	var results []Result
	for i, p := range pkts {
		if i == 2 || i == 3 || i == 4 { // drop 'C', 'D', 'E'
			continue
		}
		res, err := r.Receive(p)
		if err != nil {
			t.Fatalf("Receive packet %d: %v", i, err)
		}
		results = append(results, res)
	}
	// 'E' (the drop immediately preceding the surviving 'F') is
	// recovered by 'F's single redundant generation; 'C' and 'D' are not.
	want := "AB" + string(MissingTextMarker) + string(MissingTextMarker) + "EF"
	if got := r.Text(); got != want {
		t.Fatalf("assembled text = %q, want %q", got, want)
	}
	var loss []LossEvent
	for _, res := range results {
		loss = append(loss, res.Loss...)
	}
	if len(loss) != 1 || loss[0].Count != 2 || loss[0].FirstSeq != base+2 || loss[0].LastSeq != base+3 {
		t.Fatalf("loss events = %+v, want one {FirstSeq:%d LastSeq:%d Count:2}", loss, base+2, base+3)
	}
	stats := r.Stats()
	if statInt(stats, "unrecoverable_blocks") != 2 || statInt(stats, "recovered_blocks") != 1 {
		t.Fatalf("stats = %+v, want unrecoverable_blocks=2 recovered_blocks=1", stats)
	}
}

// TestSenderReceiver_NoRedundancyMeansNoRecovery proves that with no
// red payload type configured (RFC 4103 §7.2's "without redundancy"
// form), a lost packet is a genuine, reported loss with no chance of
// recovery — establishing why item 2 (redundancy) is not optional in
// practice.
func TestSenderReceiver_NoRedundancyMeansNoRecovery(t *testing.T) {
	s := newTestSender(t, 0, 0)
	r, err := NewReceiver(ReceiverConfig{PayloadTypeT140: 100})
	if err != nil {
		t.Fatal(err)
	}
	pkts := [][]byte{tick(t, s, "A"), tick(t, s, "B"), tick(t, s, "C")}
	if _, err := r.Receive(pkts[0]); err != nil {
		t.Fatal(err)
	}
	// pkts[1] ('B') is dropped: there is no redundancy to recover it.
	res, err := r.Receive(pkts[2])
	if err != nil {
		t.Fatal(err)
	}
	want := string(MissingTextMarker) + "C"
	if res.Text != want {
		t.Fatalf("got %q, want %q", res.Text, want)
	}
	if len(res.Loss) != 1 || res.Loss[0].Count != 1 {
		t.Fatalf("loss = %+v, want exactly one lost block", res.Loss)
	}
}

// TestReceiver_DuplicateOrLatePacketIgnored proves a re-delivered
// packet does not duplicate its text in the assembled stream.
func TestReceiver_DuplicateOrLatePacketIgnored(t *testing.T) {
	s := newTestSender(t, 2, 98)
	r, err := NewReceiver(ReceiverConfig{PayloadTypeT140: 100, PayloadTypeRED: 98})
	if err != nil {
		t.Fatal(err)
	}
	p1 := tick(t, s, "A")
	p2 := tick(t, s, "B")
	if _, err := r.Receive(p1); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Receive(p2); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Receive(p1); err != nil { // re-delivered
		t.Fatal(err)
	}
	if got := r.Text(); got != "AB" {
		t.Fatalf("got %q, want %q", got, "AB")
	}
	if statInt(r.Stats(), "duplicate_or_late") != 1 {
		t.Fatalf("stats = %+v, want duplicate_or_late=1", r.Stats())
	}
}

// TestReceiver_UTF8CharacterSplitAcrossPackets drives Receiver
// directly (bypassing Sender, which never flushes a partial
// character) with two raw RTP packets whose combined payload splits
// the 3-octet encoding of € across the packet boundary.
func TestReceiver_UTF8CharacterSplitAcrossPackets(t *testing.T) {
	r, err := NewReceiver(ReceiverConfig{PayloadTypeT140: 100})
	if err != nil {
		t.Fatal(err)
	}
	euro := []byte("€") // E2 82 AC
	p1 := buildRTP(1000, 1000, 0xAAAAAAAA, true, 100, append([]byte("A"), euro[:2]...))
	p2 := buildRTP(1001, 1300, 0xAAAAAAAA, false, 100, append(euro[2:], "B"...))
	res1, err := r.Receive(p1)
	if err != nil {
		t.Fatal(err)
	}
	if res1.Text != "A" {
		t.Fatalf("packet 1: got %q, want %q (the split rune must be held back)", res1.Text, "A")
	}
	res2, err := r.Receive(p2)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Text != "€B" {
		t.Fatalf("packet 2: got %q, want %q", res2.Text, "€B")
	}
	if got := r.Text(); got != "A€B" {
		t.Fatalf("assembled text = %q, want %q", got, "A€B")
	}
}

// TestReceiver_RejectsUnknownPayloadType proves an RTP packet whose
// payload type matches neither negotiated value is refused rather than
// guessed at.
func TestReceiver_RejectsUnknownPayloadType(t *testing.T) {
	r, err := NewReceiver(ReceiverConfig{PayloadTypeT140: 100, PayloadTypeRED: 98})
	if err != nil {
		t.Fatal(err)
	}
	pkt := buildRTP(1, 0, 1, false, 111, []byte("x"))
	if _, err := r.Receive(pkt); err == nil || !strings.Contains(err.Error(), "matches neither") {
		t.Fatalf("err = %v, want a payload-type mismatch error", err)
	}
}

// TestSenderConfig_Validation proves every redundancy misconfiguration
// is refused explicitly, never silently coerced into something the
// caller did not ask for.
func TestSenderConfig_Validation(t *testing.T) {
	base := SenderConfig{PayloadTypeT140: 100, MaxPacketBytes: 1200}
	cases := []struct {
		name string
		cfg  SenderConfig
		want string
	}{
		{"t140 pt not dynamic", SenderConfig{PayloadTypeT140: 10, MaxPacketBytes: 1200}, "not dynamic"},
		{"red pt not dynamic", SenderConfig{PayloadTypeT140: 100, PayloadTypeRED: 10, Generations: 1, MaxPacketBytes: 1200}, "not dynamic"},
		{"red equals t140", SenderConfig{PayloadTypeT140: 100, PayloadTypeRED: 100, Generations: 1, MaxPacketBytes: 1200}, "must differ"},
		{"red configured with 0 generations", SenderConfig{PayloadTypeT140: 100, PayloadTypeRED: 98, Generations: 0, MaxPacketBytes: 1200}, "at least 1 generation"},
		{"generations without red", SenderConfig{PayloadTypeT140: 100, Generations: 2, MaxPacketBytes: 1200}, "no red payload type is configured"},
		{"packet too small", SenderConfig{PayloadTypeT140: 100, MaxPacketBytes: 4}, "leaves no room"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := NewSender(c.cfg); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want containing %q", err, c.want)
			}
		})
	}
	if _, err := NewSender(base); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

// TestSender_TypeTextRejectsInvalidUTF8 proves malformed input is
// refused at the point the caller can act on it.
func TestSender_TypeTextRejectsInvalidUTF8(t *testing.T) {
	s := newTestSender(t, 0, 0)
	if err := s.TypeText(string([]byte{0xFF, 0xFE})); err == nil || !strings.Contains(err.Error(), "not valid UTF-8") {
		t.Fatalf("err = %v, want a UTF-8 error", err)
	}
}

// TestSender_MaxPacketBytesRefusesRatherThanTruncates proves a packet
// that would exceed the configured bound is refused, not truncated —
// dropping typed characters silently is the one failure mode this
// package exists to prevent.
func TestSender_MaxPacketBytesRefusesRatherThanTruncates(t *testing.T) {
	text := "this is far more than four octets of text"
	s, err := NewSender(SenderConfig{PayloadTypeT140: 100, MaxPacketBytes: rtpHeaderLen + 4})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TypeText(text); err != nil {
		t.Fatal(err)
	}
	if _, sent, err := s.Tick(); err == nil || sent || !strings.Contains(err.Error(), "exceeds MaxPacketBytes") {
		t.Fatalf("Tick() = (sent=%v, err=%v), want a MaxPacketBytes error and sent=false", sent, err)
	}
	// The typed text must still be there to retry, not silently
	// dropped along with the failed Tick.
	if got := s.Pending(); got != len(text) {
		t.Fatalf("Pending() = %d after a failed Tick, want %d (the typed text must survive to be retried)", got, len(text))
	}
	s.cfg.MaxPacketBytes = rtpHeaderLen + len(text)
	pkt, sent, err := s.Tick()
	if err != nil || !sent {
		t.Fatalf("retry after raising MaxPacketBytes: sent=%v err=%v", sent, err)
	}
	if string(pkt[rtpHeaderLen:]) != text {
		t.Fatalf("recovered packet payload = %q, want the full original text %q", pkt[rtpHeaderLen:], text)
	}
}
