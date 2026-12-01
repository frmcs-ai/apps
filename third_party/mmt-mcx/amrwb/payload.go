// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package amrwb

import "fmt"

// SpeechBits is RFC 4867 Table 2a for AMR-WB frame types 0..15.
var SpeechBits = [16]int{132, 177, 253, 285, 317, 365, 397, 461, 477, 40, -1, -1, -1, -1, 0, 0}

type Frame struct {
	Type    uint8
	Quality bool
	Speech  []byte
}

func speechBytes(ft uint8) (int, error) {
	if ft > 15 || SpeechBits[ft] < 0 {
		return 0, fmt.Errorf("amrwb: reserved frame type %d", ft)
	}
	return (SpeechBits[ft] + 7) / 8, nil
}

// MarshalOctetAligned builds CMR + TOC entries + speech frames.
func MarshalOctetAligned(cmr uint8, frames []Frame) ([]byte, error) {
	if cmr > 15 {
		return nil, fmt.Errorf("amrwb: CMR %d exceeds 4 bits", cmr)
	}
	if len(frames) == 0 {
		return nil, fmt.Errorf("amrwb: at least one frame is required")
	}
	out := make([]byte, 1+len(frames))
	out[0] = cmr << 4
	for i, f := range frames {
		n, err := speechBytes(f.Type)
		if err != nil {
			return nil, err
		}
		if len(f.Speech) != n {
			return nil, fmt.Errorf("amrwb: FT=%d speech is %d bytes, want %d", f.Type, len(f.Speech), n)
		}
		if i < len(frames)-1 {
			out[1+i] |= 0x80
		}
		out[1+i] |= f.Type << 3
		if f.Quality {
			out[1+i] |= 0x04
		}
		out = append(out, f.Speech...)
	}
	return out, nil
}

// ParseOctetAligned decodes the RFC 4867 octet-aligned form negotiated by
// the MCPTT SDP (`octet-align=1`).
func ParseOctetAligned(payload []byte) (uint8, []Frame, error) {
	if len(payload) < 2 {
		return 0, nil, fmt.Errorf("amrwb: payload too short")
	}
	if payload[0]&0x0F != 0 {
		return 0, nil, fmt.Errorf("amrwb: non-zero CMR padding bits")
	}
	cmr := payload[0] >> 4
	pos := 1
	var frames []Frame
	for {
		if pos >= len(payload) {
			return 0, nil, fmt.Errorf("amrwb: truncated TOC")
		}
		toc := payload[pos]
		pos++
		if toc&0x03 != 0 {
			return 0, nil, fmt.Errorf("amrwb: non-zero TOC padding bits")
		}
		ft := (toc >> 3) & 0x0F
		if _, err := speechBytes(ft); err != nil {
			return 0, nil, err
		}
		frames = append(frames, Frame{Type: ft, Quality: toc&0x04 != 0})
		if toc&0x80 == 0 {
			break
		}
		if len(frames) > 64 {
			return 0, nil, fmt.Errorf("amrwb: too many interleaved frames")
		}
	}
	for i := range frames {
		n, _ := speechBytes(frames[i].Type)
		if pos+n > len(payload) {
			return 0, nil, fmt.Errorf("amrwb: truncated FT=%d speech frame", frames[i].Type)
		}
		frames[i].Speech = append([]byte(nil), payload[pos:pos+n]...)
		pos += n
	}
	if pos != len(payload) {
		return 0, nil, fmt.Errorf("amrwb: %d trailing bytes", len(payload)-pos)
	}
	return cmr, frames, nil
}
