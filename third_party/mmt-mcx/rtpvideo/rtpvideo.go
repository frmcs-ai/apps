// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rtpvideo is the RTP packetiser for H.264 / H.265 Annex-B video
// shared by the MCVideo clients of every plane (railway on-board CCTV,
// public-safety body-worn / vehicle video).
//
//   - RFC 3550 fixed header: V=2, P=0, X=0, CC=0, M=marker on the last
//     packet of a NAL unit, dynamic PT, 90 kHz clock, SSRC either random
//     (§8) or the Video SSRC granted by the MCVideo transmission control
//     server (TS 24.581 §9.2.5, §6.2.4.4.6 item 2).
//   - Annex-B NAL splitter (start codes 0x000001 / 0x00000001).
//   - H.264 packetisation per RFC 6184: §5.6 single NAL unit packet,
//     §5.8 Fragmentation Unit A.
//   - H.265 packetisation per RFC 7798: §4.4.1 single NAL unit packet,
//     §4.4.3 Fragmentation Unit.
//   - Optional SRTP through a Protector applied after packetisation
//     (RFC 3711 rollover counter tracked from the sequence number).
//
// Not implemented: STAP-A / AP aggregation, DON/DONL interleaving,
// a capture source (the caller hands in a file or FIFO that ffmpeg /
// gstreamer / v4l2 fills).
package rtpvideo

import (
	"bufio"
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// Codec selects the payload format.
type Codec int

const (
	CodecH264 Codec = iota // RFC 6184
	CodecH265              // RFC 7798
)

func (c Codec) String() string {
	switch c {
	case CodecH265:
		return "H265"
	default:
		return "H264"
	}
}

// ParseCodec accepts the SDP encoding names (RFC 6184 §8.1 "H264",
// RFC 7798 §7.1 "H265") and the common aliases avc / hevc.
func ParseCodec(name string) (Codec, error) {
	switch name {
	case "H264", "h264", "AVC", "avc":
		return CodecH264, nil
	case "H265", "h265", "HEVC", "hevc":
		return CodecH265, nil
	}
	return 0, fmt.Errorf("rtpvideo: codec %q is not H264 (RFC 6184) or H265 (RFC 7798)", name)
}

// Protector applies SRTP to a clear RTP packet given its rollover counter.
type Protector interface {
	Protect(rtp []byte, roc uint32) ([]byte, error)
}

// Config describes the emitted stream. Every value is explicit: the
// payload type comes from the SDP negotiation, the clock rate from the
// payload format (90000 for both codecs, RFC 6184 §8.2.1 / RFC 7798
// §7.1), the MTU from the deployment.
type Config struct {
	Codec       Codec
	PayloadType uint8
	ClockRate   uint32
	MTU         int // maximum RTP payload octets before fragmentation
	Protector   Protector
	// SSRC, when non-zero, replaces the random SSRC (the granted Video
	// SSRC of the Transmitting User).
	SSRC uint32
	// FrameRate is the nominal cadence used to advance the RTP timestamp
	// once per NAL unit (ticks = ClockRate / FrameRate); sources without
	// presentation timestamps need it.
	FrameRate uint32
}

func (c Config) validate() error {
	if c.PayloadType < 96 || c.PayloadType > 127 {
		return fmt.Errorf("rtpvideo: payload type %d is not dynamic (RFC 3551 §6: 96..127)", c.PayloadType)
	}
	if c.ClockRate != 90000 {
		return fmt.Errorf("rtpvideo: clock rate %d, video payload formats use 90000 (RFC 6184 §8.2.1, RFC 7798 §7.1)", c.ClockRate)
	}
	if c.MTU < 3 {
		return fmt.Errorf("rtpvideo: MTU %d leaves no room for a fragment (RFC 6184 §5.8 needs 2 + 1 octets)", c.MTU)
	}
	if c.FrameRate == 0 {
		return errors.New("rtpvideo: frame rate is required to pace the RTP timestamp")
	}
	return nil
}

// Publisher reads NAL units from a source and sends RTP to one address.
type Publisher struct {
	conn     *net.UDPConn
	dest     *net.UDPAddr
	source   io.ReadCloser
	sourceID string
	cfg      Config

	ssrc uint32

	mu        sync.Mutex
	seq       uint16
	roc       uint32
	built     uint64
	ts        uint32
	sent      int
	frames    int
	fragments int
	dropped   int
	lastSend  time.Time
	startTime time.Time
	running   bool
}

// NewPublisher binds a UDP socket toward destIP:destPort.
func NewPublisher(sourceID string, source io.ReadCloser, destIP net.IP, destPort int, cfg Config) (*Publisher, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if destIP == nil || destPort <= 0 || destPort > 65535 {
		return nil, errors.New("rtpvideo: destination IP and port are required")
	}
	conn, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, fmt.Errorf("rtpvideo: open udp: %w", err)
	}
	ssrc, seq, err := RandomIdentifiers()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if cfg.SSRC != 0 {
		ssrc = cfg.SSRC
	}
	return &Publisher{conn: conn, dest: &net.UDPAddr{IP: destIP, Port: destPort}, source: source, sourceID: sourceID, cfg: cfg, ssrc: ssrc, seq: seq, running: true, startTime: time.Now()}, nil
}

// RandomIdentifiers draws a non-zero SSRC and an initial sequence
// number from the CSPRNG (RFC 3550 §5.1, §8).
func RandomIdentifiers() (uint32, uint16, error) {
	var b [6]byte
	for {
		if _, err := cryptorand.Read(b[:]); err != nil {
			return 0, 0, fmt.Errorf("rtpvideo: random SSRC/sequence: %w", err)
		}
		ssrc := binary.BigEndian.Uint32(b[:4])
		if ssrc != 0 {
			return ssrc, binary.BigEndian.Uint16(b[4:]), nil
		}
	}
}

// SSRC is the stream's synchronisation source.
func (p *Publisher) SSRC() uint32 { return p.ssrc }

// Start begins the read + publish loop.
func (p *Publisher) Start() { go p.pumpLoop() }

// Stop closes the source and the UDP socket.
func (p *Publisher) Stop() {
	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return
	}
	p.running = false
	p.mu.Unlock()
	_ = p.source.Close()
	_ = p.conn.Close()
}

func (p *Publisher) isRunning() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running
}

// Stats returns a status snapshot.
func (p *Publisher) Stats() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]any{
		"source": p.sourceID, "dest": p.dest.String(), "ssrc": p.ssrc, "codec": p.cfg.Codec.String(), "pt": p.cfg.PayloadType, "mtu": p.cfg.MTU,
		"srtp": p.cfg.Protector != nil, "roc": p.roc, "frames": p.frames, "packets": p.sent, "fragments": p.fragments, "dropped": p.dropped,
		"last_send": p.lastSend.Format(time.RFC3339Nano), "uptime_s": int(time.Since(p.startTime).Seconds()),
	}
}

func (p *Publisher) pumpLoop() {
	br := bufio.NewReaderSize(p.source, 1<<16)
	for p.isRunning() {
		nal, err := ReadNAL(br)
		if err != nil {
			if err == io.EOF || !p.isRunning() {
				return
			}
			continue
		}
		payloads := Packetize(p.cfg, nal)
		if len(payloads) == 0 {
			p.bumpDropped()
			continue
		}
		// One NAL = one RTP timestamp, advanced at the configured cadence.
		p.mu.Lock()
		p.ts += p.cfg.ClockRate / p.cfg.FrameRate
		p.frames++
		p.mu.Unlock()
		for i, payload := range payloads {
			pkt, err := p.WirePacket(payload, i == len(payloads)-1)
			if err != nil {
				p.bumpDropped()
				continue
			}
			if _, err := p.conn.WriteToUDP(pkt, p.dest); err != nil {
				p.bumpDropped()
				continue
			}
			p.mu.Lock()
			p.sent++
			if len(payloads) > 1 {
				p.fragments++
			}
			p.lastSend = time.Now()
			p.mu.Unlock()
		}
	}
}

func (p *Publisher) bumpDropped() {
	p.mu.Lock()
	p.dropped++
	p.mu.Unlock()
}

// BuildPacket returns the clear RTP packet for a payload.
func (p *Publisher) BuildPacket(payload []byte, marker bool) []byte {
	pkt, _ := p.nextPacket(payload, marker)
	return pkt
}

// nextPacket returns the clear packet and the rollover counter of its
// sequence number: the first sequence is always ROC 0 and each uint16
// wrap increments ROC once (RFC 3711 §3.3.1).
func (p *Publisher) nextPacket(payload []byte, marker bool) ([]byte, uint32) {
	p.mu.Lock()
	p.seq++
	if p.built > 0 && p.seq == 0 {
		p.roc++
	}
	p.built++
	seq, ts, roc := p.seq, p.ts, p.roc
	p.mu.Unlock()
	buf := make([]byte, 12+len(payload))
	buf[0] = 0x80 // V=2, P=0, X=0, CC=0
	pt := p.cfg.PayloadType & 0x7F
	if marker {
		buf[1] = 0x80 | pt
	} else {
		buf[1] = pt
	}
	binary.BigEndian.PutUint16(buf[2:4], seq)
	binary.BigEndian.PutUint32(buf[4:8], ts)
	binary.BigEndian.PutUint32(buf[8:12], p.ssrc)
	copy(buf[12:], payload)
	return buf, roc
}

// WirePacket returns the packet as sent: clear, or SRTP-protected.
func (p *Publisher) WirePacket(payload []byte, marker bool) ([]byte, error) {
	pkt, roc := p.nextPacket(payload, marker)
	if p.cfg.Protector == nil {
		return pkt, nil
	}
	return p.cfg.Protector.Protect(pkt, roc)
}

// NewTestPublisher builds a publisher without a socket for codec /
// header tests (seq, ts and SSRC preset).
func NewTestPublisher(cfg Config, ssrc uint32, seq uint16, ts uint32) *Publisher {
	return &Publisher{cfg: cfg, ssrc: ssrc, seq: seq, ts: ts}
}

// SetROCState presets the sequence / built counters (tests of the
// rollover handling).
func (p *Publisher) SetROCState(seq uint16, built uint64) {
	p.mu.Lock()
	p.seq, p.built = seq, built
	p.mu.Unlock()
}

// ROC returns the current rollover counter.
func (p *Publisher) ROC() uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.roc
}

// ── packetisers ─────────────────────────────────────────────────────────

// Packetize splits a NAL unit into RTP payloads per the configured
// codec; nil for an empty NAL or an MTU too small to fragment.
func Packetize(cfg Config, nal []byte) [][]byte {
	if len(nal) == 0 {
		return nil
	}
	switch cfg.Codec {
	case CodecH265:
		return PacketizeH265(nal, cfg.MTU)
	default:
		return PacketizeH264(nal, cfg.MTU)
	}
}

// PacketizeH264 implements RFC 6184 §5.6 (single NAL unit packet) and
// §5.8 (FU-A) for NAL units larger than mtu.
func PacketizeH264(nal []byte, mtu int) [][]byte {
	if len(nal) <= mtu {
		out := make([]byte, len(nal))
		copy(out, nal)
		return [][]byte{out}
	}
	if len(nal) < 1 {
		return nil
	}
	header := nal[0]
	body := nal[1:]
	nalType := header & 0x1F
	fuIndicator := (header & 0xE0) | 28 // F + NRI kept, Type 28 = FU-A
	bodyMTU := mtu - 2
	if bodyMTU < 1 {
		return nil
	}
	var out [][]byte
	for offset := 0; offset < len(body); {
		end := offset + bodyMTU
		if end > len(body) {
			end = len(body)
		}
		fuHeader := nalType
		if offset == 0 {
			fuHeader |= 0x80 // S
		}
		if end == len(body) {
			fuHeader |= 0x40 // E
		}
		pkt := make([]byte, 2+end-offset)
		pkt[0], pkt[1] = fuIndicator, fuHeader
		copy(pkt[2:], body[offset:end])
		out = append(out, pkt)
		offset = end
	}
	return out
}

// PacketizeH265 implements RFC 7798 §4.4.1 (single NAL unit packet) and
// §4.4.3 (FU) for NAL units larger than mtu. The two-octet PayloadHdr
// copies the NAL header with Type = 49 (FU); the FU header carries
// S/E and the original six-bit type.
func PacketizeH265(nal []byte, mtu int) [][]byte {
	if len(nal) <= mtu {
		out := make([]byte, len(nal))
		copy(out, nal)
		return [][]byte{out}
	}
	if len(nal) < 2 {
		return nil
	}
	hdr0, hdr1 := nal[0], nal[1]
	body := nal[2:]
	origType := (hdr0 >> 1) & 0x3F
	payHdr0 := (hdr0 & 0x81) | (49 << 1)
	bodyMTU := mtu - 3
	if bodyMTU < 1 {
		return nil
	}
	var out [][]byte
	for offset := 0; offset < len(body); {
		end := offset + bodyMTU
		if end > len(body) {
			end = len(body)
		}
		fuHeader := origType
		if offset == 0 {
			fuHeader |= 0x80
		}
		if end == len(body) {
			fuHeader |= 0x40
		}
		pkt := make([]byte, 3+end-offset)
		pkt[0], pkt[1], pkt[2] = payHdr0, hdr1, fuHeader
		copy(pkt[3:], body[offset:end])
		out = append(out, pkt)
		offset = end
	}
	return out
}

// ── Annex-B reader ──────────────────────────────────────────────────────

// ReadNAL returns the next NAL unit of an Annex-B stream (start codes
// 0x000001 / 0x00000001, identical for H.264 and H.265).
func ReadNAL(br *bufio.Reader) ([]byte, error) {
	if err := skipToStart(br); err != nil {
		return nil, err
	}
	var nal []byte
	for {
		peek, perr := br.Peek(3)
		if len(peek) >= 3 && peek[0] == 0 && peek[1] == 0 && peek[2] == 1 {
			if len(nal) > 0 && nal[len(nal)-1] == 0 {
				nal = nal[:len(nal)-1] // the zero belongs to a 4-octet start code
			}
			return nal, nil
		}
		if perr != nil && perr != bufio.ErrBufferFull {
			nal = append(nal, peek...)
			if _, err := br.Discard(len(peek)); err != nil && err != io.EOF {
				return nil, err
			}
			if len(nal) == 0 {
				return nil, io.EOF
			}
			return nal, nil
		}
		b, err := br.ReadByte()
		if err != nil {
			if err == io.EOF && len(nal) > 0 {
				return nal, nil
			}
			return nil, err
		}
		nal = append(nal, b)
		if len(nal) > 1<<20 {
			return nil, errors.New("rtpvideo: NAL unit exceeds 1 MiB")
		}
	}
}

func skipToStart(br *bufio.Reader) error {
	zero := 0
	for {
		b, err := br.ReadByte()
		if err != nil {
			return err
		}
		switch b {
		case 0x00:
			zero++
		case 0x01:
			if zero >= 2 {
				return nil
			}
			zero = 0
		default:
			zero = 0
		}
	}
}

// OpenSource opens a regular file or FIFO holding the Annex-B stream.
func OpenSource(path string) (io.ReadCloser, error) {
	return os.OpenFile(path, os.O_RDONLY, 0)
}
