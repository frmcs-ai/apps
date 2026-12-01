// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package media

import (
	"bufio"
	"bytes"
	"io"
	"math"
	"os"
	"testing"

	"github.com/makemytechnology/mmt-mcx/amrwb"
)

// The storage-stream parser against a hand-built stream: two frames of
// the highest mode, one of the lowest, exact sizes from SpeechBits.
func TestParseStorageStream(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString(StorageMagic)
	mk := func(ft uint8, fill byte) {
		n := (amrwb.SpeechBits[ft] + 7) / 8
		buf.WriteByte(ft<<3 | 0x04)
		buf.Write(bytes.Repeat([]byte{fill}, n))
	}
	mk(8, 0xAA)
	mk(8, 0xBB)
	mk(0, 0xCC)

	var got []amrwb.Frame
	if err := ParseStorageStream(bufio.NewReader(&buf),
		func(f amrwb.Frame) { got = append(got, f) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Type != 8 || got[2].Type != 0 {
		t.Fatalf("frames = %+v", got)
	}
	if len(got[0].Speech) != 60 || len(got[2].Speech) != 17 {
		// FT8 = 477 bits = 60 B; FT0 = 132 bits = 17 B (RFC 4867 Table 2a)
		t.Fatalf("sizes = %d, %d — the mode table drifted",
			len(got[0].Speech), len(got[2].Speech))
	}
	if !got[0].Quality {
		t.Fatal("Q bit lost in ToC parse")
	}
}

// A truncated frame must be an ERROR, not a silent short read: on the
// wire that is half a codec frame, and feeding it onward corrupts the
// decoder state for every later frame.
func TestParseStorageStreamTruncated(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString(StorageMagic)
	buf.WriteByte(8 << 3)
	buf.Write(make([]byte, 10)) // FT8 needs 60
	err := ParseStorageStream(bufio.NewReader(&buf), func(amrwb.Frame) {})
	if err == nil {
		t.Fatal("truncated frame parsed as success")
	}
}

// The mode table: RTP CMR/FT values must match bitrates exactly.
func TestModeForBitrate(t *testing.T) {
	ft, err := ModeForBitrate(23850)
	if err != nil || ft != 8 {
		t.Fatalf("23850 -> ft=%d err=%v, want 8", ft, err)
	}
	if _, err := ModeForBitrate(24000); err == nil {
		t.Fatal("non-AMR-WB bitrate accepted")
	}
}

// The tone source must put its energy where it claims: this is the same
// Goertzel the witnessed procedure runs at the far end, so the test
// doubles as calibration of the threshold used there.
func TestToneAndGoertzelAgree(t *testing.T) {
	src := NewToneSource(1000)
	buf := make([]byte, FrameBytesPCM*10) // 200 ms
	if _, err := io.ReadFull(src, buf); err != nil {
		t.Fatal(err)
	}
	pcm := BytesToPCM(buf)
	at := GoertzelPower(pcm, 1000)
	off := GoertzelPower(pcm, 2500)
	if at < 0.5 {
		t.Fatalf("power at 1 kHz = %f, want > 0.5 for a pure tone", at)
	}
	if off > 0.05 {
		t.Fatalf("power at 2.5 kHz = %f for a 1 kHz tone — Goertzel is broken", off)
	}
}

// WAV artifacts must be playable: header arithmetic, patched on close.
func TestWAVSink(t *testing.T) {
	p := t.TempDir() + "/w.wav"
	w, err := NewWAVSink(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, 3200)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 44+3200 {
		t.Fatalf("file = %d bytes, want 3244", len(b))
	}
	if string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("not a WAV: %q %q", b[0:4], b[8:12])
	}
	if got := uint32(b[40]) | uint32(b[41])<<8; got != 3200 {
		t.Fatalf("data size = %d, want 3200", got)
	}
}

// Full physical-codec round trip: tone -> ffmpeg AMR-WB encode ->
// frames -> ffmpeg decode -> PCM -> the tone is still there.
//
// This is the CODEC half of the physical claim, runnable wherever
// ffmpeg exists (the Pi and Jetson images; most CI). The TRANSDUCER
// half needs arecord/aplay and a human or a loopback cable — that is
// the witnessed procedure in docs/PHYSICAL-AUDIO.md, deliberately not
// a unit test.
func TestEncodeDecodeRoundTripThroughFFmpeg(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Skipf("no ffmpeg on this box: %v", err)
	}
	if err := eng.Probe(); err != nil {
		t.Skipf("ffmpeg lacks the AMR-WB encoder: %v", err)
	}
	enc, err := eng.StartEncoder(8) // 23.85 kbit/s
	if err != nil {
		t.Fatal(err)
	}
	src := NewToneSource(1000)
	pcmIn := make([]byte, FrameBytesPCM*50) // 1 s
	_, _ = io.ReadFull(src, pcmIn)
	go func() {
		_, _ = enc.Write(pcmIn)
		_ = enc.Close()
	}()
	var frames []amrwb.Frame
	for f := range enc.Frames {
		frames = append(frames, f)
	}
	if len(frames) < 40 {
		t.Fatalf("encoder produced %d frames from 1 s of PCM, want ~50", len(frames))
	}

	dec, err := eng.StartDecoder()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for _, f := range frames {
			_ = dec.WriteFrame(f)
		}
		_ = dec.Close()
	}()
	pcmOut, _ := io.ReadAll(dec.PCM)
	if len(pcmOut) < FrameBytesPCM*30 {
		t.Fatalf("decoder produced %d bytes, want >= %d", len(pcmOut), FrameBytesPCM*30)
	}
	power := GoertzelPower(BytesToPCM(pcmOut), 1000)
	if power < 0.3 {
		t.Fatalf("1 kHz power after codec round trip = %f — the audio did not "+
			"survive encode/decode; whatever is on the wire, it is not the input", power)
	}
	// And the codec is lossy — bit-identical output would mean the
	// "codec" was a passthrough, i.e. not AMR-WB at all.
	if len(pcmOut) >= len(pcmIn) && bytes.Equal(pcmIn[:1000], pcmOut[:1000]) {
		t.Fatal("output is bit-identical to input — passthrough, not a codec")
	}
	_ = math.Pi // keep math imported if assertions above change
}
