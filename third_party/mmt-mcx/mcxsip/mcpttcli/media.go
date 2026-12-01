// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// media.go — the voice service's PHYSICAL media session.
//
// Before this file the service negotiated AMR-WB in SDP and then sent
// nothing: the deferred-work register called the shipped state "RTP
// framing and MCPTT server reception, not physical acoustics". This closes the
// on-board half:
//
//	microphone (arecord) ─► AMR-WB encode (ffmpeg) ─► RFC 4867
//	  octet-aligned ─► RTP/UDP ─► negotiated remote (MCPTT server)
//	RTP on voice-rtp-port ─► RFC 4867 parse ─► AMR-WB decode ─►
//	  speaker (aplay) and/or witnessed WAV artifact
//
// The transducers and the codec are REAL (subprocess boundaries to
// alsa-utils and ffmpeg — see railway-common/media); what remains
// synthetic-capable is the SOURCE selection: -audio-capture=tone runs
// the genuine codec+RTP chain from a generated tone for bench boxes
// with no microphone. That mode is labelled in /status precisely so it
// can never masquerade as acoustic evidence.
package mcpttcli

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/makemytechnology/mmt-mcx/amrwb"
	"github.com/makemytechnology/mmt-mcx/mcxsip/sipua"
	"github.com/makemytechnology/mmt-mcx/media"
)

const rtpPayloadType = 97 // must match sipua's SDP offer (ptAMRWB)

// MediaSession supervises one uplink and one downlink pump, keyed to
// the SIP dialog's negotiated remote endpoint.
type MediaSession struct {
	ua     *sipua.UAC
	logger *log.Logger
	e2e    *E2EKeying // nil ⇒ clear RTP (explicit "off" policy)

	mu      sync.Mutex
	cancel  context.CancelFunc
	remote  string
	running bool

	// counters, exported into /status
	txPackets atomic.Int64
	txFrames  atomic.Int64
	rxPackets atomic.Int64
	rxFrames  atomic.Int64
	rxBad     atomic.Int64
	txSRTP    atomic.Int64 // packets protected
	rxSRTP    atomic.Int64 // packets authenticated
	rxAuthBad atomic.Int64 // packets failing SRTP authentication
	unkeyed   atomic.Int64 // media sessions refused for want of key material
}

func NewMediaSession(ua *sipua.UAC, logger *log.Logger, e2e *E2EKeying) *MediaSession {
	return &MediaSession{ua: ua, logger: logger, e2e: e2e}
}

// Run polls the dialog state and starts/stops the pumps as calls come
// and go. Polling (500 ms) rather than event wiring keeps sipua's
// surface unchanged; call setup latency is SIP-bounded, not poll-bounded.
func (m *MediaSession) Run(ctx context.Context) {
	if cfg.Audio.Capture == "off" && cfg.Audio.Playback == "off" {
		return
	}
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			m.stop()
			return
		case <-t.C:
			callID, ip, port, _, ok := m.ua.ActiveCall()
			// Bench override: FRMCS_MEDIA_REMOTE=host:port drives the
			// media engine straight at a peer with no SIP dialog, for
			// demo/audio-loopback.sh (PHYSICAL-AUDIO.md level 2). Never
			// set in a real deployment, where the negotiated answer is
			// authoritative.
			if r := os.Getenv("FRMCS_MEDIA_REMOTE"); r != "" && !ok {
				m.mu.Lock()
				cur := m.remote
				m.mu.Unlock()
				if cur != r {
					m.stop()
					m.start(ctx, r, "")
				}
				continue
			}
			m.mu.Lock()
			cur := m.remote
			m.mu.Unlock()
			want := ""
			if ok {
				want = fmt.Sprintf("%s:%d", ip, port)
			}
			if want == cur {
				continue
			}
			m.stop()
			if want != "" {
				m.start(ctx, want, callID)
			}
		}
	}
}

func (m *MediaSession) stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.remote = ""
	m.running = false
}

func (m *MediaSession) start(parent context.Context, remote, callID string) {
	// Under the "required" policy media only flows with the call's
	// SRTP contexts; there is no clear fallback (TS 33.180 §7.5).
	var ck *CallKeys
	if m.e2e != nil {
		var ok bool
		if ck, ok = m.e2e.Contexts(callID); !ok {
			m.unkeyed.Add(1)
			m.logger.Printf("mcptt media: call %q has no key material; media not started (e2e security required)", callID)
			return
		}
	}
	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	m.cancel, m.remote, m.running = cancel, remote, true
	m.mu.Unlock()
	m.logger.Printf("mcptt media: session up -> %s (capture=%s playback=%s mode=%d)",
		remote, cfg.Audio.Capture, cfg.Audio.Playback, cfg.Audio.Mode)
	if cfg.Audio.Capture != "off" {
		go m.uplink(ctx, remote, ck)
	}
	if cfg.Audio.Playback != "off" {
		go m.downlink(ctx, ck)
	}
}

// ── Uplink: source → encoder → RFC 4867 → RTP ────────────────────────

func (m *MediaSession) uplink(ctx context.Context, remote string, ck *CallKeys) {
	raddr, err := net.ResolveUDPAddr("udp", remote)
	if err != nil {
		m.logger.Printf("mcptt media: uplink resolve %s: %v", remote, err)
		return
	}
	conn, err := net.DialUDP("udp", &net.UDPAddr{Port: cfg.RTPPort}, raddr)
	if err != nil {
		// The downlink shares the port; fall back to an ephemeral
		// source so a bind race does not kill the uplink.
		conn, err = net.DialUDP("udp", nil, raddr)
		if err != nil {
			m.logger.Printf("mcptt media: uplink dial: %v", err)
			return
		}
	}
	defer conn.Close()

	// frames is the encoded AMR-WB frame stream feeding the RTP pump:
	// the real codec for alsa/tone, or a fixed frame pattern for the
	// codec-free bench source.
	var frames <-chan amrwb.Frame
	switch cfg.Audio.Capture {
	case "alsa", "tone":
		var src media.Source
		if cfg.Audio.Capture == "alsa" {
			src, err = media.OpenALSACapture(cfg.Audio.ALSACaptureDevice)
		} else {
			src = media.NewToneSource(cfg.Audio.ToneHz)
		}
		if err != nil {
			m.logger.Printf("mcptt media: capture: %v", err)
			return
		}
		defer src.Close()

		eng, err := media.NewEngine()
		if err != nil {
			m.logger.Printf("mcptt media: %v", err)
			return
		}
		if err := eng.Probe(); err != nil {
			m.logger.Printf("mcptt media: %v", err)
			return
		}
		enc, err := eng.StartEncoder(uint8(cfg.Audio.Mode))
		if err != nil {
			m.logger.Printf("mcptt media: encoder: %v", err)
			return
		}

		// PCM pump: source → encoder, 20 ms blocks. The ALSA clock
		// paces the alsa path; the tone path is paced here so a bench
		// box does not encode faster than real time.
		go func() {
			defer enc.Close()
			buf := make([]byte, media.FrameBytesPCM)
			paced := cfg.Audio.Capture == "tone"
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				if paced {
					<-tick.C
				}
				if _, err := io.ReadFull(src, buf); err != nil {
					m.logger.Printf("mcptt media: capture read: %v", err)
					return
				}
				if _, err := enc.Write(buf); err != nil {
					return
				}
			}
		}()
		frames = enc.Frames
	case "pattern":
		frames = patternFrames(ctx)
	default:
		m.logger.Printf("mcptt media: unknown -audio-capture=%q", cfg.Audio.Capture)
		return
	}

	// RTP pump: one frame per packet (RFC 4867 §4.4.2 minimal mode).
	ssrc := rand.Uint32()
	seq := uint16(rand.Uint32())
	ts := rand.Uint32()
	hdr := make([]byte, 12)
	for f := range frames {
		payload, err := amrwb.MarshalOctetAligned(uint8(cfg.Audio.Mode), []amrwb.Frame{f})
		if err != nil {
			m.logger.Printf("mcptt media: marshal: %v", err)
			continue
		}
		hdr[0] = 0x80
		hdr[1] = rtpPayloadType
		binary.BigEndian.PutUint16(hdr[2:], seq)
		binary.BigEndian.PutUint32(hdr[4:], ts)
		binary.BigEndian.PutUint32(hdr[8:], ssrc)
		pkt := append(hdr[:12:12], payload...)
		if ck != nil {
			// SRTP AEAD_AES_128_GCM with the PCK-ID as MKI (TS 33.180 §7.5).
			var err error
			if pkt, err = ck.protect(pkt, seq); err != nil {
				m.logger.Printf("mcptt media: srtp protect: %v", err)
				return
			}
			m.txSRTP.Add(1)
		}
		if _, err := conn.Write(pkt); err != nil {
			m.logger.Printf("mcptt media: rtp send: %v", err)
			return
		}
		seq++
		ts += media.RTPTimestampInc
		m.txPackets.Add(1)
		m.txFrames.Add(1)
	}
}

// ── Downlink: RTP → RFC 4867 → decoder → sink ────────────────────────

func (m *MediaSession) downlink(ctx context.Context, ck *CallKeys) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{Port: cfg.RTPPort})
	if err != nil {
		m.logger.Printf("mcptt media: downlink bind :%d: %v", cfg.RTPPort, err)
		return
	}
	defer pc.Close()
	go func() { <-ctx.Done(); pc.Close() }()

	var sink media.Sink
	switch cfg.Audio.Playback {
	case "alsa":
		sink, err = media.OpenALSAPlayback(cfg.Audio.ALSAPlaybackDevice)
	case "wav":
		sink, err = media.NewWAVSink(fmt.Sprintf("%s/voice-rx-%d.wav",
			cfg.Audio.WAVDir, time.Now().Unix()))
	default:
		m.logger.Printf("mcptt media: unknown -audio-playback=%q", cfg.Audio.Playback)
		return
	}
	if err != nil {
		m.logger.Printf("mcptt media: playback: %v", err)
		return
	}
	defer sink.Close()

	eng, err := media.NewEngine()
	if err != nil {
		m.logger.Printf("mcptt media: %v", err)
		return
	}
	dec, err := eng.StartDecoder()
	if err != nil {
		m.logger.Printf("mcptt media: decoder: %v", err)
		return
	}
	defer dec.Close()
	go func() {
		if _, err := io.Copy(sink, dec.PCM); err != nil && ctx.Err() == nil {
			m.logger.Printf("mcptt media: playback write: %v", err)
		}
	}()

	buf := make([]byte, 2048)
	for {
		n, _, err := pc.ReadFromUDP(buf)
		if err != nil {
			return // closed on ctx.Done
		}
		if n < 13 || buf[0]>>6 != 2 {
			m.rxBad.Add(1)
			continue
		}
		pkt := buf[:n]
		if ck != nil {
			// Authenticate and decrypt before anything is parsed
			// (TS 33.180 §7.5.2); a packet that fails is dropped.
			seq := binary.BigEndian.Uint16(pkt[2:4])
			plain, err := ck.unprotect(pkt, seq)
			if err != nil {
				m.rxAuthBad.Add(1)
				continue
			}
			m.rxSRTP.Add(1)
			pkt = plain
		}
		if pt := pkt[1] & 0x7F; pt != rtpPayloadType {
			m.rxBad.Add(1)
			continue
		}
		_, frames, err := amrwb.ParseOctetAligned(pkt[12:])
		if err != nil {
			m.rxBad.Add(1)
			continue
		}
		m.rxPackets.Add(1)
		for _, f := range frames {
			if err := dec.WriteFrame(f); err != nil {
				m.logger.Printf("mcptt media: decode: %v", err)
				return
			}
			m.rxFrames.Add(1)
		}
	}
}

// Stats feeds /status. The capture mode is part of the record so a
// tone-mode run can never be presented as acoustic evidence.
func (m *MediaSession) Stats() map[string]any {
	m.mu.Lock()
	remote, running := m.remote, m.running
	m.mu.Unlock()
	return map[string]any{
		"media": map[string]any{
			"capture":     cfg.Audio.Capture,
			"playback":    cfg.Audio.Playback,
			"mode":        cfg.Audio.Mode,
			"running":     running,
			"remote":      remote,
			"tx_packets":  m.txPackets.Load(),
			"tx_frames":   m.txFrames.Load(),
			"rx_packets":  m.rxPackets.Load(),
			"rx_frames":   m.rxFrames.Load(),
			"tx_srtp":     m.txSRTP.Load(),
			"rx_srtp":     m.rxSRTP.Load(),
			"rx_auth_bad": m.rxAuthBad.Load(),
			"unkeyed":     m.unkeyed.Load(),
			"rx_bad":      m.rxBad.Load(),
		},
	}
}

// patternFrames is the codec-free bench source: one AMR-WB mode-8
// frame (RFC 4867 §4.4.2 octet-aligned, TS 26.201 FT 8 = 477 speech
// bits in 60 octets) every 20 ms, with a fixed alternating bit pattern
// as its payload. It exercises the RTP and SRTP path with genuine
// frame framing when no codec runtime is present; it is never
// acoustic evidence.
func patternFrames(ctx context.Context) <-chan amrwb.Frame {
	out := make(chan amrwb.Frame)
	go func() {
		defer close(out)
		speech := make([]byte, 60)
		for i := range speech {
			speech[i] = 0xA5
		}
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				select {
				case out <- amrwb.Frame{Type: 8, Quality: true, Speech: speech}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}
