// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package media

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
)

// Source produces S16LE 16 kHz mono PCM — the microphone side.
type Source interface {
	io.ReadCloser
}

// Sink consumes S16LE 16 kHz mono PCM — the speaker side.
type Sink interface {
	io.WriteCloser
}

// ---------------------------------------------------------------------
// ALSA capture / playback (arecord / aplay)
// ---------------------------------------------------------------------

// alsaProc wraps one arecord/aplay subprocess.
type alsaProc struct {
	cmd *exec.Cmd
	rw  io.Closer // the pipe we own
	io.Reader
	io.Writer
}

func (a *alsaProc) Close() error {
	if a.rw != nil {
		_ = a.rw.Close()
	}
	if a.cmd.Process != nil {
		_ = a.cmd.Process.Kill()
	}
	return a.cmd.Wait()
}

// OpenALSACapture starts arecord on the given device ("" = default).
//
// The subprocess boundary is the PHYSICAL boundary: everything on our
// side of the pipe is bytes; everything on arecord's side is a real
// ADC clocked by real hardware. That is what makes evidence produced
// through this path acoustic rather than synthetic.
func OpenALSACapture(device string) (Source, error) {
	if _, err := exec.LookPath("arecord"); err != nil {
		return nil, fmt.Errorf("media: arecord not found (install alsa-utils): %w", err)
	}
	args := []string{"-q", "-t", "raw", "-f", "S16_LE",
		"-r", fmt.Sprint(SampleRate), "-c", "1"}
	if device != "" {
		args = append(args, "-D", device)
	}
	cmd := exec.Command("arecord", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("media: start arecord: %w", err)
	}
	return &alsaProc{cmd: cmd, rw: stdout, Reader: stdout}, nil
}

// OpenALSAPlayback starts aplay on the given device ("" = default).
func OpenALSAPlayback(device string) (Sink, error) {
	if _, err := exec.LookPath("aplay"); err != nil {
		return nil, fmt.Errorf("media: aplay not found (install alsa-utils): %w", err)
	}
	args := []string{"-q", "-t", "raw", "-f", "S16_LE",
		"-r", fmt.Sprint(SampleRate), "-c", "1"}
	if device != "" {
		args = append(args, "-D", device)
	}
	cmd := exec.Command("aplay", args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("media: start aplay: %w", err)
	}
	return &alsaProc{cmd: cmd, rw: stdin, Writer: stdin}, nil
}

// ---------------------------------------------------------------------
// Tone source — a REAL encoder without a microphone
// ---------------------------------------------------------------------

// ToneSource generates an endless sine at freq Hz. It exists for the
// half-physical posture: the speech CODEC and the whole RTP/VAS chain
// run for real while only the transducer is absent (bench box, CI with
// ffmpeg). It must never be mistaken for acoustic evidence — the
// witnessed procedure requires ALSA capture — but a pure tone is
// exactly what the far end's spectral check wants to find.
type ToneSource struct {
	freq  float64
	amp   float64
	phase float64
}

func NewToneSource(freqHz float64) *ToneSource {
	return &ToneSource{freq: freqHz, amp: 0.35}
}

func (t *ToneSource) Read(p []byte) (int, error) {
	n := len(p) / 2 * 2
	step := 2 * math.Pi * t.freq / SampleRate
	for i := 0; i < n; i += 2 {
		v := int16(t.amp * 32767 * math.Sin(t.phase))
		binary.LittleEndian.PutUint16(p[i:], uint16(v))
		t.phase += step
		if t.phase > 2*math.Pi {
			t.phase -= 2 * math.Pi
		}
	}
	return n, nil
}

func (t *ToneSource) Close() error { return nil }

// ---------------------------------------------------------------------
// WAV sink — witnessed artifacts
// ---------------------------------------------------------------------

// WAVSink writes the received audio as a standard RIFF/WAVE file so a
// human can AUDITION what actually traversed the network — the
// "witnessed" half of witnessed audio verification. The header is
// patched with real sizes on Close, so a truncated capture is still a
// playable file up to the point it stopped.
type WAVSink struct {
	f    *os.File
	data int64
}

func NewWAVSink(path string) (*WAVSink, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	w := &WAVSink{f: f}
	if err := w.writeHeader(0); err != nil {
		_ = f.Close()
		return nil, err
	}
	return w, nil
}

func (w *WAVSink) writeHeader(dataLen uint32) error {
	if _, err := w.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], 36+dataLen)
	copy(h[8:], "WAVE")
	copy(h[12:], "fmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1) // PCM
	binary.LittleEndian.PutUint16(h[22:], 1) // mono
	binary.LittleEndian.PutUint32(h[24:], SampleRate)
	binary.LittleEndian.PutUint32(h[28:], SampleRate*2)
	binary.LittleEndian.PutUint16(h[32:], 2)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], dataLen)
	_, err := w.f.Write(h)
	return err
}

func (w *WAVSink) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	w.data += int64(n)
	return n, err
}

func (w *WAVSink) Close() error {
	if err := w.writeHeader(uint32(w.data)); err != nil {
		_ = w.f.Close()
		return err
	}
	return w.f.Close()
}

// ---------------------------------------------------------------------
// Goertzel — the measured half of witnessed verification
// ---------------------------------------------------------------------

// GoertzelPower returns the normalised power of freq Hz in the PCM
// block — the standard single-bin DFT. The witnessed procedure plays a
// known tone through the physical path and asserts its presence at the
// far end; "we heard it" becomes a number a certification artifact can
// carry, next to the WAV a human can replay.
func GoertzelPower(pcm []int16, freqHz float64) float64 {
	if len(pcm) == 0 {
		return 0
	}
	k := 2 * math.Cos(2*math.Pi*freqHz/SampleRate)
	var s0, s1, s2, total float64
	for _, v := range pcm {
		x := float64(v) / 32768
		s0 = x + k*s1 - s2
		s2, s1 = s1, s0
		total += x * x
	}
	power := s1*s1 + s2*s2 - k*s1*s2
	if total == 0 {
		return 0
	}
	// Normalise by block energy: 1.0 ≈ all energy at freq.
	return power / (total * float64(len(pcm)) / 2)
}

// BytesToPCM reinterprets S16LE bytes as samples (truncating odd tails).
func BytesToPCM(b []byte) []int16 {
	out := make([]int16, len(b)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return out
}
