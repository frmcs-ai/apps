// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcvideo

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/makemytechnology/mmt-mcx/sdp"
)

// SDP of an MCVideo session (TS 24.281 §6.2.1 offer, §6.2.2 answer)
// with the media plane control channel of TS 24.581 §4.3 and the fmtp
// attributes of §14: an "m=audio" and an "m=video" section (each with
// its "i=" component line), and an "m=application <port> udp MCVideo"
// section whose "a=fmtp:MCVideo" carries mc_transmission_ssrc and, for
// an implicit transmission request, mc_implicit_request (and
// mc_granted when the answerer grants it in the 200 OK, §14.3.4).

const (
	ControlFormat        = "MCVideo"
	AudioComponentTitle  = "audio component of MCVideo"
	VideoComponentTitle  = "video component of MCVideo"
	fmtpImplicitRequest  = "mc_implicit_request"
	fmtpGranted          = "mc_granted"
	fmtpTransmissionSSRC = "mc_transmission_ssrc"
	fmtpPriority         = "mc_priority"
)

// VideoCodec names the RTP payload of the offered video stream.
type VideoCodec struct {
	PayloadType int    // dynamic PT, 96..127 (RFC 3551 §6)
	Encoding    string // "H264" or "H265" (RFC 6184 / RFC 7798)
	Fmtp        string // codec fmtp parameters, e.g. "packetization-mode=1"
}

func (c VideoCodec) validate() error {
	if c.PayloadType < 96 || c.PayloadType > 127 {
		return fmt.Errorf("mcvideo: video payload type %d is not dynamic (RFC 3551 §6: 96..127)", c.PayloadType)
	}
	switch c.Encoding {
	case "H264", "H265":
	default:
		return fmt.Errorf("mcvideo: video encoding %q is not H264 (RFC 6184) or H265 (RFC 7798)", c.Encoding)
	}
	return nil
}

// AudioCodec names the RTP payload of the audio stream.
type AudioCodec struct {
	PayloadType int
	Encoding    string // e.g. "AMR-WB"
	ClockRate   int
	Fmtp        string
}

// Offer describes the SDP offer of §6.2.1.
type Offer struct {
	Origin    sdp.Origin
	IP        string // c= address for every media section
	AudioPort int
	Audio     AudioCodec
	VideoPort int
	Video     VideoCodec
	// ControlPort is the RTCP port of the media plane control channel
	// (TS 24.581 §4.3.3.1); 0 omits transmission control.
	ControlPort int
	// TransmissionSSRC is the RTCP SSRC the answerer must use in the
	// transmission control messages it sends to the offerer (§14.2.7).
	TransmissionSSRC uint32
	// ImplicitRequest includes mc_implicit_request (§14.2.5; TS 24.281
	// §6.4). GrantedAcceptable includes mc_granted (§14.2.4) so the
	// answerer may grant in the 200 OK.
	ImplicitRequest   bool
	GrantedAcceptable bool
	// Priority, when non-zero, is the mc_priority requested (§14.2.3).
	Priority uint8
	// KeyMgmt, when set, is the MIKEY-SAKKE I_MESSAGE for the
	// a=key-mgmt:mikey attribute (§6.2.1 item 5, RFC 4567).
	KeyMgmtBase64 string
	// Direction is "sendonly" for a locally initiated ambient viewing
	// call, "recvonly" for a remotely initiated one (§6.2.1 item 3c);
	// empty for sendrecv.
	Direction string
}

// Build renders the offer.
func (o Offer) Build() ([]byte, error) {
	if o.IP == "" || o.AudioPort <= 0 || o.VideoPort <= 0 {
		return nil, errors.New("mcvideo: offer needs the client IP, an audio port and a video port (TS 24.281 §6.2.1 items 1–3)")
	}
	if err := o.Video.validate(); err != nil {
		return nil, err
	}
	if o.Audio.PayloadType < 96 || o.Audio.Encoding == "" || o.Audio.ClockRate <= 0 {
		return nil, errors.New("mcvideo: offer needs the audio codec (dynamic PT, encoding, clock rate)")
	}
	if o.ControlPort > 0 && o.TransmissionSSRC == 0 {
		return nil, errors.New("mcvideo: a media plane control channel needs mc_transmission_ssrc (TS 24.581 §14.2.7)")
	}
	if o.ControlPort == 0 && o.ImplicitRequest {
		return nil, errors.New("mcvideo: mc_implicit_request needs the media plane control channel (TS 24.281 §6.4)")
	}
	s := &sdp.Session{Version: 0, Origin: o.Origin, Name: "MCVideo", Connection: &sdp.Connection{NetType: "IN", AddrType: "IP4", Address: o.IP}, Timings: []sdp.Timing{{}}}
	if o.KeyMgmtBase64 != "" {
		s.Attributes = append(s.Attributes, sdp.Attribute{Key: "key-mgmt", Value: "mikey " + o.KeyMgmtBase64})
	}
	audio := sdp.MediaDesc{Type: "audio", Port: o.AudioPort, Proto: "RTP/AVP", Formats: []string{strconv.Itoa(o.Audio.PayloadType)}, Title: AudioComponentTitle,
		Attributes: []sdp.Attribute{{Key: "rtpmap", Value: fmt.Sprintf("%d %s/%d", o.Audio.PayloadType, o.Audio.Encoding, o.Audio.ClockRate)}}}
	if o.Audio.Fmtp != "" {
		audio.Attributes = append(audio.Attributes, sdp.Attribute{Key: "fmtp", Value: fmt.Sprintf("%d %s", o.Audio.PayloadType, o.Audio.Fmtp)})
	}
	video := sdp.MediaDesc{Type: "video", Port: o.VideoPort, Proto: "RTP/AVP", Formats: []string{strconv.Itoa(o.Video.PayloadType)}, Title: VideoComponentTitle,
		Attributes: []sdp.Attribute{{Key: "rtpmap", Value: fmt.Sprintf("%d %s/90000", o.Video.PayloadType, o.Video.Encoding)}}}
	if o.Video.Fmtp != "" {
		video.Attributes = append(video.Attributes, sdp.Attribute{Key: "fmtp", Value: fmt.Sprintf("%d %s", o.Video.PayloadType, o.Video.Fmtp)})
	}
	if o.Direction != "" {
		if o.Direction != "sendonly" && o.Direction != "recvonly" {
			return nil, fmt.Errorf("mcvideo: direction %q (TS 24.281 §6.2.1 item 3c allows sendonly/recvonly)", o.Direction)
		}
		video.Attributes = append(video.Attributes, sdp.Attribute{Key: o.Direction})
	}
	s.Media = []sdp.MediaDesc{audio, video}
	if o.ControlPort > 0 {
		params := []string{}
		if o.ImplicitRequest {
			params = append(params, fmtpImplicitRequest)
		}
		if o.GrantedAcceptable {
			params = append(params, fmtpGranted)
		}
		if o.Priority > 0 {
			params = append(params, fmt.Sprintf("%s=%d", fmtpPriority, o.Priority))
		}
		params = append(params, fmt.Sprintf("%s=%d", fmtpTransmissionSSRC, o.TransmissionSSRC))
		s.Media = append(s.Media, sdp.MediaDesc{Type: "application", Port: o.ControlPort, Proto: "udp", Formats: []string{ControlFormat},
			Attributes: []sdp.Attribute{{Key: "fmtp", Value: ControlFormat + " " + strings.Join(params, ";")}}})
	}
	return sdp.Marshal(s), nil
}

// Parsed is what the answerer learns from an offer, or the offerer
// from an answer.
type Parsed struct {
	IP                string
	AudioPort         int
	Audio             sdp.Rtpmap
	VideoPort         int
	Video             sdp.Rtpmap
	VideoFmtp         string
	ControlPort       int
	TransmissionSSRC  uint32
	HasControl        bool
	ImplicitRequest   bool
	Granted           bool
	GrantedAcceptable bool
	Priority          uint8
	KeyMgmtBase64     string
	Direction         string
}

// ParseSDP validates an MCVideo SDP (offer or answer) against §6.2.1 /
// §6.2.2: exactly one audio and one video section, the video codec
// H264 or H265, and a well-formed control channel when present.
func ParseSDP(body []byte) (*Parsed, error) {
	s, err := sdp.Parse(body)
	if err != nil {
		return nil, fmt.Errorf("mcvideo: %w", err)
	}
	p := &Parsed{}
	if s.Connection != nil {
		p.IP = s.Connection.Address
	}
	for _, a := range s.Attributes {
		if a.Key == "key-mgmt" && strings.HasPrefix(a.Value, "mikey ") {
			p.KeyMgmtBase64 = strings.TrimPrefix(a.Value, "mikey ")
		}
	}
	var audio, video, control *sdp.MediaDesc
	for i := range s.Media {
		m := &s.Media[i]
		switch m.Type {
		case "audio":
			if audio != nil {
				return nil, errors.New("mcvideo: more than one m=audio section (TS 24.281 §6.2.1 item 2)")
			}
			audio = m
		case "video":
			if video != nil {
				return nil, errors.New("mcvideo: more than one m=video section (TS 24.281 §6.2.1 item 3)")
			}
			video = m
		case "application":
			if len(m.Formats) == 1 && m.Formats[0] == ControlFormat {
				control = m
			}
		}
	}
	if audio == nil || video == nil {
		return nil, errors.New("mcvideo: SDP needs an m=audio and an m=video section (TS 24.281 §6.2.1 items 2–3)")
	}
	p.AudioPort = audio.Port
	if maps := audio.Rtpmaps(); len(maps) > 0 {
		p.Audio = maps[0]
	}
	if audio.Connection != nil {
		p.IP = audio.Connection.Address
	}
	p.VideoPort = video.Port
	maps := video.Rtpmaps()
	if len(maps) == 0 {
		return nil, errors.New("mcvideo: m=video carries no a=rtpmap")
	}
	p.Video = maps[0]
	if p.Video.Encoding != "H264" && p.Video.Encoding != "H265" {
		return nil, fmt.Errorf("mcvideo: video encoding %q is not H264 or H265", p.Video.Encoding)
	}
	for _, f := range video.Fmtps() {
		if f.PayloadType == p.Video.PayloadType {
			p.VideoFmtp = f.Params
		}
	}
	p.Direction = video.Direction()
	if video.Connection != nil {
		p.IP = video.Connection.Address
	}
	if control != nil {
		if control.Proto != "udp" {
			return nil, fmt.Errorf("mcvideo: control channel proto %q, want udp (TS 24.581 Table 4.3.3.1-1)", control.Proto)
		}
		p.HasControl = true
		p.ControlPort = control.Port
		for _, a := range control.Attributes {
			if a.Key != "fmtp" || !strings.HasPrefix(a.Value, ControlFormat+" ") {
				continue
			}
			for _, param := range strings.Split(strings.TrimPrefix(a.Value, ControlFormat+" "), ";") {
				k, v, _ := strings.Cut(strings.TrimSpace(param), "=")
				switch k {
				case fmtpImplicitRequest:
					p.ImplicitRequest = true
				case fmtpGranted:
					p.Granted, p.GrantedAcceptable = true, true
				case fmtpTransmissionSSRC:
					n, err := strconv.ParseUint(v, 10, 32)
					if err != nil {
						return nil, fmt.Errorf("mcvideo: mc_transmission_ssrc %q (TS 24.581 §14.2.7)", v)
					}
					p.TransmissionSSRC = uint32(n)
				case fmtpPriority:
					n, err := strconv.ParseUint(v, 10, 8)
					if err != nil {
						return nil, fmt.Errorf("mcvideo: mc_priority %q (TS 24.581 §14.2.3)", v)
					}
					p.Priority = uint8(n)
				}
			}
		}
		if p.TransmissionSSRC == 0 {
			return nil, errors.New("mcvideo: control channel without mc_transmission_ssrc (TS 24.581 §4.3.3.1, §14.2.7)")
		}
	}
	return p, nil
}

// Answer describes the SDP answer of §6.2.2 to a parsed offer.
type Answer struct {
	Origin      sdp.Origin
	IP          string
	AudioPort   int
	VideoPort   int
	ControlPort int
	// TransmissionSSRC is the RTCP SSRC the offerer must use toward the
	// answerer (§14.3.9); required when the offer had a control channel.
	TransmissionSSRC uint32
	// Grant includes mc_granted: the implicit request is granted in this
	// answer (§14.3.4); only valid when the offer carried mc_granted.
	Grant bool
	// Priority is the negotiated mc_priority (§14.3.3), 0 to omit.
	Priority uint8
}

// Build renders the answer for the given offer: the audio and video
// streams accepted with the offered codecs (§6.2.2 items 1, 3, 4), the
// control channel echoed with mc_implicit_request when the offer had
// it (§14.3.5) and the answerer's SSRC.
func (a Answer) Build(offer *Parsed) ([]byte, error) {
	if offer == nil {
		return nil, errors.New("mcvideo: answer needs the parsed offer")
	}
	if a.IP == "" || a.AudioPort <= 0 || a.VideoPort <= 0 {
		return nil, errors.New("mcvideo: answer needs the client IP, an audio port and a video port (TS 24.281 §6.2.2 items 2–4)")
	}
	s := &sdp.Session{Version: 0, Origin: a.Origin, Name: "MCVideo", Connection: &sdp.Connection{NetType: "IN", AddrType: "IP4", Address: a.IP}, Timings: []sdp.Timing{{}}}
	audio := sdp.MediaDesc{Type: "audio", Port: a.AudioPort, Proto: "RTP/AVP", Formats: []string{strconv.Itoa(offer.Audio.PayloadType)}, Title: AudioComponentTitle}
	if offer.Audio.Encoding != "" {
		v := fmt.Sprintf("%d %s/%d", offer.Audio.PayloadType, offer.Audio.Encoding, offer.Audio.ClockRate)
		if offer.Audio.Channels > 0 {
			v += "/" + strconv.Itoa(offer.Audio.Channels)
		}
		audio.Attributes = append(audio.Attributes, sdp.Attribute{Key: "rtpmap", Value: v})
	}
	video := sdp.MediaDesc{Type: "video", Port: a.VideoPort, Proto: "RTP/AVP", Formats: []string{strconv.Itoa(offer.Video.PayloadType)}, Title: VideoComponentTitle,
		Attributes: []sdp.Attribute{{Key: "rtpmap", Value: fmt.Sprintf("%d %s/90000", offer.Video.PayloadType, offer.Video.Encoding)}}}
	if offer.VideoFmtp != "" {
		video.Attributes = append(video.Attributes, sdp.Attribute{Key: "fmtp", Value: fmt.Sprintf("%d %s", offer.Video.PayloadType, offer.VideoFmtp)})
	}
	switch offer.Direction { // RFC 3264 §6.1: the answer mirrors the direction
	case "sendonly":
		video.Attributes = append(video.Attributes, sdp.Attribute{Key: "recvonly"})
	case "recvonly":
		video.Attributes = append(video.Attributes, sdp.Attribute{Key: "sendonly"})
	}
	s.Media = []sdp.MediaDesc{audio, video}
	if offer.HasControl {
		if a.ControlPort <= 0 || a.TransmissionSSRC == 0 {
			return nil, errors.New("mcvideo: the offer negotiated a control channel; the answer needs its port and mc_transmission_ssrc (TS 24.581 §14.3.1, §14.3.9)")
		}
		if a.Grant && !offer.GrantedAcceptable {
			return nil, errors.New("mcvideo: mc_granted may only answer an offer that carried mc_granted (TS 24.581 §14.3.4)")
		}
		params := []string{}
		if offer.ImplicitRequest {
			params = append(params, fmtpImplicitRequest) // §14.3.5
		}
		if a.Grant {
			params = append(params, fmtpGranted)
		}
		if a.Priority > 0 {
			params = append(params, fmt.Sprintf("%s=%d", fmtpPriority, a.Priority))
		}
		params = append(params, fmt.Sprintf("%s=%d", fmtpTransmissionSSRC, a.TransmissionSSRC))
		s.Media = append(s.Media, sdp.MediaDesc{Type: "application", Port: a.ControlPort, Proto: "udp", Formats: []string{ControlFormat},
			Attributes: []sdp.Attribute{{Key: "fmtp", Value: ControlFormat + " " + strings.Join(params, ";")}}})
	}
	return sdp.Marshal(s), nil
}
