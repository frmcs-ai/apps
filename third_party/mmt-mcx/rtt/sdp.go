// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/makemytechnology/mmt-mcx/sdp"
)

// SDP negotiation of a real-time text stream (RFC 4103 §7.2): one
// "m=text" section naming the dynamic text/t140 payload type and,
// when redundancy is offered, the RFC 2198 red payload type with an
// "a=fmtp" parameter that lists the encapsulated payload type once for
// every block a RED packet may carry. RFC 4103's own example offers
// two redundant generations plus the primary:
//
//	m=text 11000 RTP/AVP 98 100
//	a=rtpmap:98 t140/1000
//	a=rtpmap:100 red/1000
//	a=fmtp:100 98/98/98
const (
	encodingT140 = "t140"
	encodingRED  = "red"
)

func validateDynamicPT(name string, pt int) error {
	if pt < 96 || pt > 127 {
		return fmt.Errorf("rtt: %s payload type %d is not dynamic (RFC 3551 §6: 96..127)", name, pt)
	}
	return nil
}

// Offer describes the SDP offer of an RTT stream.
type Offer struct {
	Origin sdp.Origin
	IP     string
	Port   int
	// PayloadTypeT140 and PayloadTypeRED are the dynamic payload types
	// this endpoint proposes (RFC 3551 §6: 96..127).
	PayloadTypeT140 int
	// PayloadTypeRED 0 offers no redundancy at all (RFC 4103 §7.2's
	// "without redundancy" form).
	PayloadTypeRED int
	// Generations is the number of redundant generations offered when
	// PayloadTypeRED != 0 (RFC 4103 §4 recommends 2).
	Generations int
	// Direction, when set, is "sendonly", "recvonly" or "inactive"
	// (RFC 4566 §6); empty means sendrecv, RFC 4566's own default for
	// an omitted direction attribute.
	Direction string
}

// Build renders the offer.
func (o Offer) Build() ([]byte, error) {
	if o.IP == "" || o.Port <= 0 {
		return nil, errors.New("rtt: offer needs the client IP and a port")
	}
	if err := validateDynamicPT("text/t140", o.PayloadTypeT140); err != nil {
		return nil, err
	}
	formats := []string{strconv.Itoa(o.PayloadTypeT140)}
	m := sdp.MediaDesc{Type: "text", Port: o.Port, Proto: "RTP/AVP",
		Attributes: []sdp.Attribute{{Key: "rtpmap", Value: fmt.Sprintf("%d %s/%d", o.PayloadTypeT140, encodingT140, ClockRate)}}}
	switch {
	case o.PayloadTypeRED != 0:
		if err := validateDynamicPT("red", o.PayloadTypeRED); err != nil {
			return nil, err
		}
		if o.PayloadTypeRED == o.PayloadTypeT140 {
			return nil, errors.New("rtt: red and text/t140 payload types must differ")
		}
		if o.Generations < 1 {
			return nil, fmt.Errorf("rtt: a red payload type is offered but Generations is %d (RFC 4103 §4 needs at least 1 redundant generation)", o.Generations)
		}
		formats = append(formats, strconv.Itoa(o.PayloadTypeRED))
		fmtpParts := make([]string, o.Generations+1)
		for i := range fmtpParts {
			fmtpParts[i] = strconv.Itoa(o.PayloadTypeT140)
		}
		m.Attributes = append(m.Attributes,
			sdp.Attribute{Key: "rtpmap", Value: fmt.Sprintf("%d %s/%d", o.PayloadTypeRED, encodingRED, ClockRate)},
			sdp.Attribute{Key: "fmtp", Value: fmt.Sprintf("%d %s", o.PayloadTypeRED, strings.Join(fmtpParts, "/"))})
	case o.Generations != 0:
		return nil, fmt.Errorf("rtt: Generations is %d but no red payload type is offered", o.Generations)
	}
	m.Formats = formats
	if o.Direction != "" {
		if o.Direction != "sendonly" && o.Direction != "recvonly" && o.Direction != "inactive" {
			return nil, fmt.Errorf("rtt: direction %q (RFC 4566 §6 allows sendonly/recvonly/inactive)", o.Direction)
		}
		m.Attributes = append(m.Attributes, sdp.Attribute{Key: o.Direction})
	}
	s := &sdp.Session{Version: 0, Origin: o.Origin, Name: "RTT",
		Connection: &sdp.Connection{NetType: "IN", AddrType: "IP4", Address: o.IP}, Timings: []sdp.Timing{{}}, Media: []sdp.MediaDesc{m}}
	return sdp.Marshal(s), nil
}

// Parsed is what one side learns from the other's SDP (offer or
// answer).
type Parsed struct {
	IP             string
	Port           int
	T140           sdp.Rtpmap
	RED            *sdp.Rtpmap
	REDGenerations int
	Direction      string
}

// ParseSDP finds the m=text section of body and validates it against
// RFC 4103 §7.2: exactly one text/t140 rtpmap at the negotiated 1000
// Hz clock rate, and — when a red rtpmap is present — an a=fmtp for it
// that lists the t140 payload type at least twice (the primary plus at
// least one redundant generation).
func ParseSDP(body []byte) (*Parsed, error) {
	s, err := sdp.Parse(body)
	if err != nil {
		return nil, fmt.Errorf("rtt: %w", err)
	}
	var text *sdp.MediaDesc
	for i := range s.Media {
		if s.Media[i].Type == "text" {
			if text != nil {
				return nil, errors.New("rtt: more than one m=text section")
			}
			text = &s.Media[i]
		}
	}
	if text == nil {
		return nil, errors.New("rtt: SDP carries no m=text section (RFC 4103 §7.2)")
	}
	p := &Parsed{Port: text.Port, Direction: text.Direction()}
	if s.Connection != nil {
		p.IP = s.Connection.Address
	}
	if text.Connection != nil {
		p.IP = text.Connection.Address
	}
	var haveT140 bool
	for _, rm := range text.Rtpmaps() {
		switch strings.ToLower(rm.Encoding) {
		case encodingT140:
			if haveT140 {
				return nil, errors.New("rtt: more than one text/t140 rtpmap")
			}
			if rm.ClockRate != ClockRate {
				return nil, fmt.Errorf("rtt: text/t140 clock rate %d, RFC 4103 §3.5 requires %d", rm.ClockRate, ClockRate)
			}
			p.T140 = rm
			haveT140 = true
		case encodingRED:
			if p.RED != nil {
				return nil, errors.New("rtt: more than one red rtpmap")
			}
			cp := rm
			p.RED = &cp
		}
	}
	if !haveT140 {
		return nil, errors.New("rtt: m=text section carries no text/t140 rtpmap (RFC 4103 §7.2)")
	}
	if p.RED != nil {
		if p.RED.ClockRate != ClockRate {
			return nil, fmt.Errorf("rtt: red clock rate %d, RFC 4103 §7.2 uses %d", p.RED.ClockRate, ClockRate)
		}
		var fmtpFound bool
		for _, f := range text.Fmtps() {
			if f.PayloadType != p.RED.PayloadType {
				continue
			}
			fmtpFound = true
			parts := strings.Split(f.Params, "/")
			if len(parts) < 2 {
				return nil, fmt.Errorf("rtt: a=fmtp:%d %q carries fewer than 2 generations (RFC 4103 §4 needs at least 1 redundant generation)", p.RED.PayloadType, f.Params)
			}
			for _, part := range parts {
				n, err := strconv.Atoi(part)
				if err != nil || n != p.T140.PayloadType {
					return nil, fmt.Errorf("rtt: a=fmtp:%d %q must list the negotiated text/t140 payload type %d for every generation (RFC 4103 §7.2)",
						p.RED.PayloadType, f.Params, p.T140.PayloadType)
				}
			}
			p.REDGenerations = len(parts) - 1
		}
		if !fmtpFound {
			return nil, fmt.Errorf("rtt: red payload type %d has no a=fmtp (RFC 4103 §7.2)", p.RED.PayloadType)
		}
	}
	return p, nil
}

// Answer describes the SDP answer to a Parsed offer.
type Answer struct {
	Origin sdp.Origin
	IP     string
	Port   int
	// UseRED accepts the offered redundancy; false answers text/t140
	// alone even when the offer proposed red (RFC 3264 §6.1 permits
	// answering with a subset of the offered formats).
	UseRED bool
}

// Build renders the answer, echoing the offer's text/t140 payload type
// and — when UseRED accepts it — the offer's red payload type and
// generation count unchanged: RFC 3264 negotiates by selecting a
// subset of what the offer proposed, not by asserting a different
// fmtp value unilaterally.
func (a Answer) Build(offer *Parsed) ([]byte, error) {
	if offer == nil {
		return nil, errors.New("rtt: answer needs the parsed offer")
	}
	if a.IP == "" || a.Port <= 0 {
		return nil, errors.New("rtt: answer needs the client IP and a port")
	}
	if a.UseRED && offer.RED == nil {
		return nil, errors.New("rtt: UseRED answers an offer that did not offer red")
	}
	formats := []string{strconv.Itoa(offer.T140.PayloadType)}
	m := sdp.MediaDesc{Type: "text", Port: a.Port, Proto: "RTP/AVP",
		Attributes: []sdp.Attribute{{Key: "rtpmap", Value: fmt.Sprintf("%d %s/%d", offer.T140.PayloadType, encodingT140, ClockRate)}}}
	if a.UseRED {
		formats = append(formats, strconv.Itoa(offer.RED.PayloadType))
		fmtpParts := make([]string, offer.REDGenerations+1)
		for i := range fmtpParts {
			fmtpParts[i] = strconv.Itoa(offer.T140.PayloadType)
		}
		m.Attributes = append(m.Attributes,
			sdp.Attribute{Key: "rtpmap", Value: fmt.Sprintf("%d %s/%d", offer.RED.PayloadType, encodingRED, ClockRate)},
			sdp.Attribute{Key: "fmtp", Value: fmt.Sprintf("%d %s", offer.RED.PayloadType, strings.Join(fmtpParts, "/"))})
	}
	m.Formats = formats
	switch offer.Direction { // RFC 3264 §6.1: the answer mirrors the offered direction
	case "sendonly":
		m.Attributes = append(m.Attributes, sdp.Attribute{Key: "recvonly"})
	case "recvonly":
		m.Attributes = append(m.Attributes, sdp.Attribute{Key: "sendonly"})
	case "inactive":
		m.Attributes = append(m.Attributes, sdp.Attribute{Key: "inactive"})
	}
	s := &sdp.Session{Version: 0, Origin: a.Origin, Name: "RTT",
		Connection: &sdp.Connection{NetType: "IN", AddrType: "IP4", Address: a.IP}, Timings: []sdp.Timing{{}}, Media: []sdp.MediaDesc{m}}
	return sdp.Marshal(s), nil
}
