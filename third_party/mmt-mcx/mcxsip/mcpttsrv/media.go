// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/amrwb"
)

type mediaServer struct {
	mu                sync.RWMutex
	conn              *net.UDPConn
	forwardConn       *net.UDPConn
	forwardAddr       string
	configuredForward string
	jsonl             *os.File
	packets           uint64
	frames            uint64
	bytes             uint64
	rejected          uint64
	forwarded         uint64
	forwardErrors     uint64
	lastAt            time.Time
	lastSSRC          uint32
}

func startMediaServer(ctx context.Context, logger *log.Logger, host string, port int, jsonlPath, forwardAddr string) (*mediaServer, error) {
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("MCPTT AMR-WB RTP bind %s: %w", addr, err)
	}
	s := &mediaServer{conn: conn}
	if forwardAddr != "" {
		forwardUDP, err := net.ResolveUDPAddr("udp", forwardAddr)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("MCPTT AMR-WB playback forward address %q: %w", forwardAddr, err)
		}
		forwardConn, err := net.DialUDP("udp", nil, forwardUDP)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("MCPTT AMR-WB playback forward %s: %w", forwardUDP, err)
		}
		s.forwardConn = forwardConn
		s.forwardAddr = forwardUDP.String()
		s.configuredForward = forwardUDP.String()
	}
	if jsonlPath != "" {
		f, err := os.OpenFile(jsonlPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			if s.forwardConn != nil {
				_ = s.forwardConn.Close()
			}
			conn.Close()
			return nil, fmt.Errorf("MCPTT AMR-WB JSONL: %w", err)
		}
		s.jsonl = f
	}
	go s.serve(ctx, logger)
	return s, nil
}

func (s *mediaServer) serve(ctx context.Context, logger *log.Logger) {
	go func() {
		<-ctx.Done()
		_ = s.conn.Close()
		s.mu.Lock()
		if s.forwardConn != nil {
			_ = s.forwardConn.Close()
		}
		if s.jsonl != nil {
			_ = s.jsonl.Close()
			s.jsonl = nil
		}
		s.mu.Unlock()
	}()
	buf := make([]byte, 65535)
	for {
		n, from, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() == nil {
				logger.Printf("MCPTT AMR-WB RTP read: %v", err)
			}
			return
		}
		if err := s.accept(from, buf[:n]); err != nil {
			s.mu.Lock()
			s.rejected++
			s.mu.Unlock()
			logger.Printf("MCPTT AMR-WB RTP reject from %s: %v", from, err)
		}
	}
}

type rtpAudioRecord struct {
	At          time.Time `json:"at"`
	Source      string    `json:"source"`
	ForwardedTo string    `json:"forwardedTo,omitempty"`
	PayloadType uint8     `json:"payloadType"`
	Sequence    uint16    `json:"sequence"`
	Timestamp   uint32    `json:"timestamp"`
	SSRC        uint32    `json:"ssrc"`
	CMR         uint8     `json:"cmr"`
	// MKI is the SRTP master key identifier (the PCK-ID) the packet
	// was authenticated under; absent only when e2e security is off.
	MKI    string           `json:"mki,omitempty"`
	Frames []rtpFrameRecord `json:"frames"`
}

type rtpFrameRecord struct {
	Type      uint8  `json:"frameType"`
	Quality   bool   `json:"quality"`
	SpeechB64 string `json:"speechBase64"`
}

// SetForward changes the playback forward target at run time (the IWF
// leg of an interworked group call); "" clears it. The configured
// -" + cfg.Prefix + "-amrwb-forward-addr is restored when cleared only if it was set.
func (s *mediaServer) SetForward(addr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.forwardConn != nil && s.forwardAddr != s.configuredForward {
		_ = s.forwardConn.Close()
		s.forwardConn, s.forwardAddr = nil, ""
	}
	if addr == "" {
		addr = s.configuredForward
	}
	if addr == "" || addr == s.forwardAddr {
		return nil
	}
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return err
	}
	c, err := net.DialUDP("udp", nil, ua)
	if err != nil {
		return err
	}
	if s.forwardConn != nil {
		_ = s.forwardConn.Close()
	}
	s.forwardConn, s.forwardAddr = c, ua.String()
	return nil
}

func (s *mediaServer) accept(from *net.UDPAddr, packet []byte) error {
	var mki string
	if e2eRef != nil {
		// SRTP first (TS 33.180 §7.5.2): the MKI selects the call's
		// context; a packet that does not authenticate, or that is not
		// SRTP at all, is rejected before any AMR-WB parsing.
		plain, id, err := e2eRef.unprotect(packet)
		if err != nil {
			return err
		}
		packet, mki = plain, mkiHex(id)
	}
	pt, seq, ts, ssrc, payload, err := parseRTP(packet)
	if err != nil {
		return err
	}
	cmr, frames, err := amrwb.ParseOctetAligned(payload)
	if err != nil {
		return err
	}
	rec := rtpAudioRecord{At: time.Now().UTC(), Source: from.String(), PayloadType: pt, Sequence: seq, Timestamp: ts, SSRC: ssrc, CMR: cmr, MKI: mki}
	if voiceFloor != nil && !voiceFloor.ObserveRTP(ssrc, rec.At) {
		return fmt.Errorf("SSRC %d has no floor permission", ssrc)
	}
	for _, f := range frames {
		rec.Frames = append(rec.Frames, rtpFrameRecord{Type: f.Type, Quality: f.Quality, SpeechB64: base64.StdEncoding.EncodeToString(f.Speech)})
	}
	forwarded := false
	forwardFailed := false
	s.mu.RLock()
	fc, fa := s.forwardConn, s.forwardAddr
	s.mu.RUnlock()
	if fc != nil {
		if _, err := fc.Write(packet); err != nil {
			forwardFailed = true
		} else {
			forwarded = true
			rec.ForwardedTo = fa
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packets++
	s.frames += uint64(len(frames))
	s.bytes += uint64(len(packet))
	s.lastAt = rec.At
	s.lastSSRC = ssrc
	if forwarded {
		s.forwarded++
	}
	if forwardFailed {
		s.forwardErrors++
	}
	if s.jsonl != nil {
		if err := json.NewEncoder(s.jsonl).Encode(rec); err != nil {
			return err
		}
	}
	return nil
}

func parseRTP(packet []byte) (pt uint8, seq uint16, ts, ssrc uint32, payload []byte, err error) {
	if len(packet) < 12 || packet[0]>>6 != 2 {
		err = fmt.Errorf("invalid RTP v2 header")
		return
	}
	cc := int(packet[0] & 0x0F)
	header := 12 + 4*cc
	if len(packet) < header {
		err = fmt.Errorf("truncated RTP CSRC list")
		return
	}
	if packet[0]&0x10 != 0 {
		if len(packet) < header+4 {
			err = fmt.Errorf("truncated RTP extension")
			return
		}
		extWords := int(binary.BigEndian.Uint16(packet[header+2 : header+4]))
		header += 4 + 4*extWords
		if len(packet) < header {
			err = fmt.Errorf("truncated RTP extension body")
			return
		}
	}
	end := len(packet)
	if packet[0]&0x20 != 0 {
		pad := int(packet[len(packet)-1])
		if pad == 0 || pad > end-header {
			err = fmt.Errorf("invalid RTP padding")
			return
		}
		end -= pad
	}
	if end <= header {
		err = fmt.Errorf("empty RTP payload")
		return
	}
	pt = packet[1] & 0x7F
	seq = binary.BigEndian.Uint16(packet[2:4])
	ts = binary.BigEndian.Uint32(packet[4:8])
	ssrc = binary.BigEndian.Uint32(packet[8:12])
	payload = packet[header:end]
	return
}

func (s *mediaServer) Snapshot() map[string]any {
	if s == nil {
		return map[string]any{"ready": false}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	last := ""
	listen := ""
	if !s.lastAt.IsZero() {
		last = s.lastAt.Format(time.RFC3339Nano)
	}
	if s.conn != nil {
		listen = s.conn.LocalAddr().String()
	}
	return map[string]any{
		"ready":           true,
		"listen":          listen,
		"packets":         s.packets,
		"frames":          s.frames,
		"bytes":           s.bytes,
		"rejected":        s.rejected,
		"lastAt":          last,
		"lastSSRC":        s.lastSSRC,
		"octetAligned":    true,
		"playbackForward": s.forwardAddr,
		"forwarded":       s.forwarded,
		"forwardErrors":   s.forwardErrors,
	}
}
