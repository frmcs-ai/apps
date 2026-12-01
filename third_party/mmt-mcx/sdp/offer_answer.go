// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdp

import (
	"fmt"
	"strconv"
	"strings"
)

// Rtpmap is a parsed "a=rtpmap:<pt> <encoding>/<clock>[/<channels>]" attribute.
type Rtpmap struct {
	PayloadType int
	Encoding    string // "PCMA", "PCMU", "opus", "H264", "H265"
	ClockRate   int    // 8000 / 48000 / 90000
	Channels    int    // 0 if unspecified
}

// Fmtp is a parsed "a=fmtp:<pt> <params>" attribute.
type Fmtp struct {
	PayloadType int
	Params      string
}

// ParseRtpmap turns "97 H264/90000" into a Rtpmap.
func ParseRtpmap(v string) (Rtpmap, error) {
	parts := strings.Fields(v)
	if len(parts) != 2 {
		return Rtpmap{}, fmt.Errorf("sdp: rtpmap needs 2 tokens: %q", v)
	}
	pt, err := strconv.Atoi(parts[0])
	if err != nil {
		return Rtpmap{}, fmt.Errorf("sdp: rtpmap pt: %w", err)
	}
	codec := parts[1]
	var enc string
	var clock, ch int
	if i := strings.IndexByte(codec, '/'); i > 0 {
		enc = codec[:i]
		rest := codec[i+1:]
		if j := strings.IndexByte(rest, '/'); j > 0 {
			c, err1 := strconv.Atoi(rest[:j])
			cnum, err2 := strconv.Atoi(rest[j+1:])
			if err1 != nil || err2 != nil {
				return Rtpmap{}, fmt.Errorf("sdp: rtpmap clock/channels: %q", v)
			}
			clock, ch = c, cnum
		} else {
			c, err := strconv.Atoi(rest)
			if err != nil {
				return Rtpmap{}, fmt.Errorf("sdp: rtpmap clock: %q", v)
			}
			clock = c
		}
	} else {
		enc = codec
	}
	return Rtpmap{PayloadType: pt, Encoding: enc, ClockRate: clock, Channels: ch}, nil
}

// ParseFmtp turns "97 profile-level-id=42c01e" into an Fmtp.
func ParseFmtp(v string) (Fmtp, error) {
	parts := strings.SplitN(v, " ", 2)
	if len(parts) != 2 {
		return Fmtp{}, fmt.Errorf("sdp: fmtp needs 2 tokens: %q", v)
	}
	pt, err := strconv.Atoi(parts[0])
	if err != nil {
		return Fmtp{}, fmt.Errorf("sdp: fmtp pt: %w", err)
	}
	return Fmtp{PayloadType: pt, Params: parts[1]}, nil
}

// Rtpmaps returns every "a=rtpmap:" attribute on a media block, parsed.
func (m MediaDesc) Rtpmaps() []Rtpmap {
	var out []Rtpmap
	for _, a := range m.Attributes {
		if a.Key != "rtpmap" {
			continue
		}
		if rm, err := ParseRtpmap(a.Value); err == nil {
			out = append(out, rm)
		}
	}
	return out
}

// Fmtps returns every "a=fmtp:" attribute on a media block, parsed.
func (m MediaDesc) Fmtps() []Fmtp {
	var out []Fmtp
	for _, a := range m.Attributes {
		if a.Key != "fmtp" {
			continue
		}
		if f, err := ParseFmtp(a.Value); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// Direction returns the media's send/recv direction from the standard
// attributes. Defaults to "sendrecv" per RFC 4566 §6.
func (m MediaDesc) Direction() string {
	for _, a := range m.Attributes {
		switch a.Key {
		case "sendrecv", "sendonly", "recvonly", "inactive":
			return a.Key
		}
	}
	return "sendrecv"
}

// AnswerFromOffer builds an RFC 3264-compatible answer for offer.
//
// For each m= line in offer:
//   - If picker returns a payload type that exists in the offer's
//     formats, the answer includes only that PT (plus its rtpmap/fmtp
//     attributes from the offer).
//   - If picker returns -1, the m= line is rejected (port set to 0)
//     per RFC 3264 §6.
//
// The answer reuses session-level c=, t=, and o= (with SessionVer
// optionally bumped) from the offer's structure.
//
// Direction inversion: sendrecv → sendrecv, sendonly → recvonly,
// recvonly → sendonly, inactive → inactive (RFC 3264 §6.1).
func AnswerFromOffer(offer *Session, picker func(MediaDesc) int) *Session {
	ans := &Session{
		Version: offer.Version,
		Origin: Origin{
			Username:    offer.Origin.Username,
			SessionID:   offer.Origin.SessionID,
			SessionVer:  bumpVersion(offer.Origin.SessionVer),
			NetType:     offer.Origin.NetType,
			AddrType:    offer.Origin.AddrType,
			UnicastAddr: offer.Origin.UnicastAddr,
		},
		Name:       offer.Name,
		Connection: offer.Connection,
		Timings:    offer.Timings,
	}
	for _, m := range offer.Media {
		ans.Media = append(ans.Media, answerMedia(m, picker(m)))
	}
	return ans
}

func answerMedia(offer MediaDesc, chosenPT int) MediaDesc {
	if chosenPT < 0 {
		return MediaDesc{Type: offer.Type, Port: 0, Proto: offer.Proto, Formats: []string{"0"}}
	}
	ptStr := strconv.Itoa(chosenPT)
	ans := MediaDesc{
		Type:       offer.Type,
		Port:       offer.Port,
		PortCount:  offer.PortCount,
		Proto:      offer.Proto,
		Formats:    []string{ptStr},
		Connection: offer.Connection,
	}
	for _, a := range offer.Attributes {
		switch a.Key {
		case "rtpmap", "fmtp", "rtcp-fb":
			// Only carry forward attributes that mention the chosen PT.
			if strings.HasPrefix(a.Value, ptStr+" ") || strings.HasPrefix(a.Value, ptStr+"/") {
				ans.Attributes = append(ans.Attributes, a)
			}
		case "sendrecv", "sendonly", "recvonly", "inactive":
			ans.Attributes = append(ans.Attributes, Attribute{Key: invertDirection(a.Key)})
		case "ptime", "maxptime", "rtcp", "rtcp-mux":
			ans.Attributes = append(ans.Attributes, a)
		}
	}
	return ans
}

func invertDirection(d string) string {
	switch d {
	case "sendonly":
		return "recvonly"
	case "recvonly":
		return "sendonly"
	default:
		return d
	}
}

func bumpVersion(s string) string {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return s
	}
	return strconv.FormatInt(n+1, 10)
}

// FirstFormatPT returns the first integer payload type in m.Formats.
// Returns -1 when none parses. Convenience for picker closures.
func (m MediaDesc) FirstFormatPT() int {
	for _, f := range m.Formats {
		if n, err := strconv.Atoi(f); err == nil {
			return n
		}
	}
	return -1
}

// PickPTByCodec returns a picker closure that selects the first PT
// in the offer whose rtpmap encoding (case-insensitive) matches one
// of the wanted codecs. Returns -1 if no PT matches.
func PickPTByCodec(wanted ...string) func(MediaDesc) int {
	want := map[string]bool{}
	for _, c := range wanted {
		want[strings.ToUpper(c)] = true
	}
	return func(m MediaDesc) int {
		for _, rm := range m.Rtpmaps() {
			if want[strings.ToUpper(rm.Encoding)] {
				return rm.PayloadType
			}
		}
		return -1
	}
}
