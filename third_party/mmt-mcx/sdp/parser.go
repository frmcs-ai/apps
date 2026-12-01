// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdp

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Session is the in-memory representation of an SDP document
// (RFC 4566 §5). Fields map directly to the spec line types.
type Session struct {
	Version    int           // v=
	Origin     Origin        // o=
	Name       string        // s=
	Info       string        // i= (optional, session-level)
	URI        string        // u=
	Email      []string      // e=
	Phone      []string      // p=
	Connection *Connection   // c= (session-level)
	Bandwidth  []Bandwidth   // b=
	Timings    []Timing      // t=
	Repeats    []string      // r=  (kept as raw values; rare in MCPTT/RTP usage)
	TimeZones  string        // z=  (kept raw)
	Key        string        // k=  (deprecated; kept raw)
	Attributes []Attribute   // a= (session-level)
	Media      []MediaDesc   // m= …
}

// Origin describes the "o=" line (RFC 4566 §5.2).
type Origin struct {
	Username    string
	SessionID   string
	SessionVer  string
	NetType     string // IN
	AddrType    string // IP4 / IP6
	UnicastAddr string
}

// Connection describes a "c=" line (RFC 4566 §5.7).
type Connection struct {
	NetType  string // IN
	AddrType string // IP4 / IP6
	Address  string // may include /TTL/MultiCount for IP4 multicast
}

// Bandwidth describes a "b=" line (RFC 4566 §5.8).
type Bandwidth struct {
	Type  string // CT, AS, RR, RS, …
	Value int
}

// Timing describes a "t=" line (RFC 4566 §5.9). 0,0 means permanent.
type Timing struct {
	Start, Stop int64
}

// Attribute describes an "a=" line — either "a=flag" or "a=key:value"
// (RFC 4566 §5.13). For flags Value is empty.
type Attribute struct {
	Key, Value string
}

// MediaDesc describes one "m=" block and everything that follows it
// up to the next m= or end of session.
type MediaDesc struct {
	Type       string      // audio, video, application, message, …
	Port       int
	PortCount  int         // m=video 49170/2 → 2; 0 when absent
	Proto      string      // RTP/AVP, RTP/SAVP, UDP, RTP/SAVPF, …
	Formats    []string    // payload type numbers (or names for non-RTP)
	Title      string      // i= within media
	Connection *Connection // c= within media (overrides session-level)
	Bandwidth  []Bandwidth // b= within media
	Key        string      // k= within media
	Attributes []Attribute // a= within media
}

// Errors returned by Parse.
var (
	ErrEmpty           = errors.New("sdp: empty document")
	ErrMissingVersion  = errors.New("sdp: missing v= line")
	ErrMissingOrigin   = errors.New("sdp: missing o= line")
	ErrMissingSession  = errors.New("sdp: missing s= line")
	ErrMalformedLine   = errors.New("sdp: malformed line")
)

// Parse decodes an SDP document. Accepts CRLF or LF line endings.
// Tolerant of trailing whitespace; strict about line-type ordering
// where the spec mandates it (v= must precede o=, etc.).
func Parse(b []byte) (*Session, error) {
	if len(b) == 0 {
		return nil, ErrEmpty
	}
	lines := splitLines(string(b))
	s := &Session{}
	var current *MediaDesc // when non-nil, lines append to this media block

	sawV, sawO, sawS, sawT := false, false, false, false

	for i, raw := range lines {
		line := strings.TrimRight(raw, " \t")
		if line == "" {
			continue
		}
		if len(line) < 2 || line[1] != '=' {
			return nil, fmt.Errorf("%w at line %d: %q", ErrMalformedLine, i+1, line)
		}
		typ := line[0]
		val := line[2:]

		switch typ {
		case 'v':
			n, err := strconv.Atoi(val)
			if err != nil {
				return nil, fmt.Errorf("sdp: v= not an integer: %q", val)
			}
			s.Version = n
			sawV = true
		case 'o':
			if !sawV {
				return nil, ErrMissingVersion
			}
			o, err := parseOrigin(val)
			if err != nil {
				return nil, err
			}
			s.Origin = o
			sawO = true
		case 's':
			if !sawO {
				return nil, ErrMissingOrigin
			}
			s.Name = val
			sawS = true
		case 'i':
			if current != nil {
				current.Title = val
			} else {
				s.Info = val
			}
		case 'u':
			s.URI = val
		case 'e':
			s.Email = append(s.Email, val)
		case 'p':
			s.Phone = append(s.Phone, val)
		case 'c':
			c, err := parseConnection(val)
			if err != nil {
				return nil, err
			}
			if current != nil {
				current.Connection = &c
			} else {
				s.Connection = &c
			}
		case 'b':
			b, err := parseBandwidth(val)
			if err != nil {
				return nil, err
			}
			if current != nil {
				current.Bandwidth = append(current.Bandwidth, b)
			} else {
				s.Bandwidth = append(s.Bandwidth, b)
			}
		case 't':
			if !sawS {
				return nil, ErrMissingSession
			}
			t, err := parseTiming(val)
			if err != nil {
				return nil, err
			}
			s.Timings = append(s.Timings, t)
			sawT = true
		case 'r':
			s.Repeats = append(s.Repeats, val)
		case 'z':
			s.TimeZones = val
		case 'k':
			if current != nil {
				current.Key = val
			} else {
				s.Key = val
			}
		case 'a':
			a := parseAttribute(val)
			if current != nil {
				current.Attributes = append(current.Attributes, a)
			} else {
				s.Attributes = append(s.Attributes, a)
			}
		case 'm':
			if !sawT {
				return nil, fmt.Errorf("sdp: m= before t=")
			}
			m, err := parseMedia(val)
			if err != nil {
				return nil, err
			}
			s.Media = append(s.Media, m)
			current = &s.Media[len(s.Media)-1]
		default:
			// Unknown line types are tolerated per RFC 4566 §5 ("lines
			// not understood SHOULD be ignored").
		}
	}
	if !sawV || !sawO || !sawS {
		return nil, fmt.Errorf("sdp: missing one of v=/o=/s=")
	}
	if !sawT {
		return nil, fmt.Errorf("sdp: missing t=")
	}
	return s, nil
}

func parseOrigin(v string) (Origin, error) {
	parts := strings.Fields(v)
	if len(parts) != 6 {
		return Origin{}, fmt.Errorf("sdp: o= expects 6 tokens, got %d (%q)", len(parts), v)
	}
	return Origin{
		Username:    parts[0],
		SessionID:   parts[1],
		SessionVer:  parts[2],
		NetType:     parts[3],
		AddrType:    parts[4],
		UnicastAddr: parts[5],
	}, nil
}

func parseConnection(v string) (Connection, error) {
	parts := strings.Fields(v)
	if len(parts) != 3 {
		return Connection{}, fmt.Errorf("sdp: c= expects 3 tokens, got %d (%q)", len(parts), v)
	}
	return Connection{NetType: parts[0], AddrType: parts[1], Address: parts[2]}, nil
}

func parseBandwidth(v string) (Bandwidth, error) {
	i := strings.IndexByte(v, ':')
	if i < 0 {
		return Bandwidth{}, fmt.Errorf("sdp: b= missing ':' (%q)", v)
	}
	n, err := strconv.Atoi(v[i+1:])
	if err != nil {
		return Bandwidth{}, fmt.Errorf("sdp: b= value not integer (%q)", v)
	}
	return Bandwidth{Type: v[:i], Value: n}, nil
}

func parseTiming(v string) (Timing, error) {
	parts := strings.Fields(v)
	if len(parts) != 2 {
		return Timing{}, fmt.Errorf("sdp: t= expects 2 tokens, got %d (%q)", len(parts), v)
	}
	start, err1 := strconv.ParseInt(parts[0], 10, 64)
	stop, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return Timing{}, fmt.Errorf("sdp: t= integers required (%q)", v)
	}
	return Timing{Start: start, Stop: stop}, nil
}

func parseAttribute(v string) Attribute {
	i := strings.IndexByte(v, ':')
	if i < 0 {
		return Attribute{Key: v}
	}
	return Attribute{Key: v[:i], Value: v[i+1:]}
}

func parseMedia(v string) (MediaDesc, error) {
	parts := strings.Fields(v)
	if len(parts) < 4 {
		return MediaDesc{}, fmt.Errorf("sdp: m= expects >=4 tokens, got %d (%q)", len(parts), v)
	}
	m := MediaDesc{Type: parts[0], Proto: parts[2], Formats: parts[3:]}
	// Port may be "9" or "49170/2".
	if slash := strings.IndexByte(parts[1], '/'); slash > 0 {
		p, err := strconv.Atoi(parts[1][:slash])
		if err != nil {
			return MediaDesc{}, fmt.Errorf("sdp: m= port not integer (%q)", parts[1])
		}
		count, err := strconv.Atoi(parts[1][slash+1:])
		if err != nil {
			return MediaDesc{}, fmt.Errorf("sdp: m= port-count not integer (%q)", parts[1])
		}
		m.Port = p
		m.PortCount = count
	} else {
		p, err := strconv.Atoi(parts[1])
		if err != nil {
			return MediaDesc{}, fmt.Errorf("sdp: m= port not integer (%q)", parts[1])
		}
		m.Port = p
	}
	return m, nil
}

// splitLines accepts CRLF or LF endings (RFC 4566 §6 says CRLF, but
// every real implementation tolerates LF).
func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.Split(s, "\n")
}
