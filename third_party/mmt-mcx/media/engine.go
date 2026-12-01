// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package media is an MC radio's PHYSICAL audio path: microphone
// capture, AMR-WB speech encoding, decoding, and speaker playback. It
// serves the railway cab radio and the public-safety responder /
// vehicle radios alike.
//
// # WHY THIS EXISTS
//
// Everything upstream of this package was already proven — SDP
// offer/answer negotiates AMR-WB, RFC 4867 framing round-trips, the
// MCPTT server binds its advertised port and parses what arrives into
// evidence. What none of that proves is ACOUSTICS: that a voice spoken
// into the radio's microphone becomes standard AMR-WB on the wire, and that
// AMR-WB arriving from the network becomes audible pressure at the
// speaker. "Synthetic speech bytes as hardware proof" is exactly what
// the tester's audio certification scope refuses.
//
// # DESIGN: FFMPEG AS THE CODEC, ALSA AS THE TRANSDUCER BOUNDARY
//
// The AMR-WB codec (G.722.2) is not reimplemented here. Encoding runs
// through ffmpeg's libvo_amrwbenc and decoding through ffmpeg's native
// amrwb decoder, both driven as subprocesses over pipes. That choice is
// deliberate:
//
//   - the codec bit-exactness burden stays with a widely-validated
//     implementation instead of a bespoke one;
//   - the GPL/patent posture stays outside our binary (exec, not link);
//   - the same engine binary runs on the Pi and Jetson images, which
//     already carry ffmpeg.
//
// Capture and playback go through arecord/aplay (alsa-utils) the same
// way — see alsa.go. A box without the binaries or devices fails
// loudly at Probe/start, never silently: a physical-audio path that
// quietly degrades to synthetic bytes would recreate the exact gap
// this package closes.
//
// # FRAME WIRE FORMAT
//
// ffmpeg speaks the AMR-WB STORAGE format (RFC 4867 §5): the magic
// "#!AMR-WB\n" then, per frame, one ToC byte (FT in bits 3..6, Q in
// bit 2) followed by the mode's speech bytes. The RTP payload needs
// individual frames, so the engine parses the storage stream into
// amrwb.Frame values (encode direction) and writes it back from frames
// (decode direction). Frame sizes come from amrwb.SpeechBits — one
// table, both directions.
package media

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/makemytechnology/mmt-mcx/amrwb"
)

// StorageMagic is the AMR-WB single-channel storage header, RFC 4867 §5.3.
const StorageMagic = "#!AMR-WB\n"

// SampleRate and frame geometry for AMR-WB: 16 kHz mono, 20 ms frames.
const (
	SampleRate      = 16000
	FrameSamples    = 320 // 20 ms at 16 kHz
	FrameBytesPCM   = FrameSamples * 2
	RTPTimestampInc = FrameSamples // RTP clock == sample clock (RFC 4867 §4.1)
)

// Modes maps the nine AMR-WB speech modes (FT 0..8) to their bitrates.
// Index == frame type == CMR value for that mode.
var Modes = [9]int{6600, 8850, 12650, 14250, 15850, 18250, 19850, 23050, 23850}

// ModeForBitrate returns the frame type for an exact AMR-WB bitrate.
func ModeForBitrate(bps int) (uint8, error) {
	for ft, b := range Modes {
		if b == bps {
			return uint8(ft), nil
		}
	}
	return 0, fmt.Errorf("media: %d bps is not an AMR-WB mode (want one of %v)", bps, Modes)
}

// Engine locates the external binaries once and answers capability
// questions before any call is placed.
type Engine struct {
	FFmpeg string // path to ffmpeg
	// EncoderName is the ffmpeg encoder used for AMR-WB. libvo_amrwbenc
	// is the only AMR-WB encoder mainline ffmpeg ships; overridable for
	// a vendor build that carries a qualified codec instead.
	EncoderName string
}

// NewEngine locates ffmpeg. It does NOT verify the encoder — call
// Probe for that, so a playback-only deployment (decoder is always
// built in) can run on an ffmpeg without libvo_amrwbenc.
func NewEngine() (*Engine, error) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("media: ffmpeg not found in PATH — the physical "+
			"audio path cannot run without it: %w", err)
	}
	return &Engine{FFmpeg: path, EncoderName: "libvo_amrwbenc"}, nil
}

// Probe verifies the encoder is present in this ffmpeg build. The
// decoder ("amrwb") is native and always compiled in.
func (e *Engine) Probe() error {
	out, err := exec.Command(e.FFmpeg, "-hide_banner", "-encoders").Output()
	if err != nil {
		return fmt.Errorf("media: ffmpeg -encoders: %w", err)
	}
	if !strings.Contains(string(out), e.EncoderName) {
		return fmt.Errorf("media: ffmpeg at %s has no %s encoder — install an "+
			"ffmpeg built with --enable-libvo-amrwbenc (Debian/RPi OS: the "+
			"stock ffmpeg package carries it)", e.FFmpeg, e.EncoderName)
	}
	return nil
}

// ---------------------------------------------------------------------
// Encoder: PCM in → amrwb.Frame out
// ---------------------------------------------------------------------

// Encoder wraps one long-running ffmpeg process that converts S16LE
// 16 kHz mono PCM on stdin into an AMR-WB storage stream on stdout,
// which is parsed into individual frames.
type Encoder struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	Frames <-chan amrwb.Frame
	// Err is readable after Frames closes.
	err  error
	done chan struct{}
}

// StartEncoder launches the encode pipeline at the given mode.
func (e *Engine) StartEncoder(mode uint8) (*Encoder, error) {
	if int(mode) >= len(Modes) {
		return nil, fmt.Errorf("media: mode %d out of range", mode)
	}
	cmd := exec.Command(e.FFmpeg,
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", "s16le", "-ar", fmt.Sprint(SampleRate), "-ac", "1", "-i", "pipe:0",
		"-c:a", e.EncoderName, "-b:a", fmt.Sprint(Modes[mode]),
		"-f", "amr", "pipe:1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("media: start encoder: %w", err)
	}
	frames := make(chan amrwb.Frame, 16)
	enc := &Encoder{cmd: cmd, stdin: stdin, Frames: frames, done: make(chan struct{})}
	go func() {
		defer close(frames)
		defer close(enc.done)
		err := ParseStorageStream(bufio.NewReader(stdout), func(f amrwb.Frame) {
			frames <- f
		})
		werr := cmd.Wait()
		if err == nil && werr != nil {
			err = fmt.Errorf("media: encoder exited: %w (%s)", werr,
				strings.TrimSpace(stderr.String()))
		}
		enc.err = err
	}()
	return enc, nil
}

// Write feeds PCM (any length; framing is ffmpeg's problem).
func (c *Encoder) Write(pcm []byte) (int, error) { return c.stdin.Write(pcm) }

// Close ends the PCM stream; Frames drains then closes.
func (c *Encoder) Close() error {
	err := c.stdin.Close()
	<-c.done
	if c.err != nil {
		return c.err
	}
	return err
}

// ---------------------------------------------------------------------
// Decoder: amrwb.Frame in → PCM out
// ---------------------------------------------------------------------

// Decoder wraps one long-running ffmpeg process converting an AMR-WB
// storage stream on stdin into S16LE 16 kHz mono PCM on stdout.
type Decoder struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	// PCM is ffmpeg's stdout: read decoded audio from here.
	PCM io.ReadCloser
}

// StartDecoder launches the decode pipeline and writes the storage
// magic so frames can follow immediately.
func (e *Engine) StartDecoder() (*Decoder, error) {
	cmd := exec.Command(e.FFmpeg,
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", "amr", "-i", "pipe:0",
		"-f", "s16le", "-ar", fmt.Sprint(SampleRate), "-ac", "1", "pipe:1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("media: start decoder: %w", err)
	}
	if _, err := io.WriteString(stdin, StorageMagic); err != nil {
		_ = cmd.Process.Kill()
		return nil, err
	}
	return &Decoder{cmd: cmd, stdin: stdin, PCM: stdout}, nil
}

// WriteFrame appends one received frame to the decode stream in
// storage format (ToC byte + speech bytes).
func (d *Decoder) WriteFrame(f amrwb.Frame) error {
	toc := f.Type << 3
	if f.Quality {
		toc |= 0x04
	}
	if _, err := d.stdin.Write([]byte{toc}); err != nil {
		return err
	}
	_, err := d.stdin.Write(f.Speech)
	return err
}

// Close ends the frame stream and reaps ffmpeg.
func (d *Decoder) Close() error {
	_ = d.stdin.Close()
	return d.cmd.Wait()
}

// ---------------------------------------------------------------------
// Storage-format stream parsing (shared by encoder output and files)
// ---------------------------------------------------------------------

// ParseStorageStream reads an AMR-WB storage stream (RFC 4867 §5):
// magic, then ToC+speech per frame, calling emit per frame until EOF.
func ParseStorageStream(r *bufio.Reader, emit func(amrwb.Frame)) error {
	magic := make([]byte, len(StorageMagic))
	if _, err := io.ReadFull(r, magic); err != nil {
		if err == io.EOF {
			return nil // empty stream: no audio produced, not a parse error
		}
		return fmt.Errorf("media: read storage magic: %w", err)
	}
	if string(magic) != StorageMagic {
		return fmt.Errorf("media: bad storage magic %q", magic)
	}
	for {
		toc, err := r.ReadByte()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		ft := (toc >> 3) & 0x0F
		if ft > 15 || amrwb.SpeechBits[ft] < 0 {
			return fmt.Errorf("media: reserved frame type %d in storage stream", ft)
		}
		n := (amrwb.SpeechBits[ft] + 7) / 8
		speech := make([]byte, n)
		if _, err := io.ReadFull(r, speech); err != nil {
			return fmt.Errorf("media: truncated frame (FT=%d, want %d bytes): %w", ft, n, err)
		}
		emit(amrwb.Frame{Type: ft, Quality: toc&0x04 != 0, Speech: speech})
	}
}
