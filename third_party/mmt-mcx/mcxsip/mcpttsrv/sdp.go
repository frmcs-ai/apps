// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// sdp.go — SDP offer/answer for inbound MCPTT INVITEs (RFC 3264 and
// TS 24.380 clause 4.3.3 media-plane control negotiation).
package mcpttsrv

import (
	"strconv"
	"strings"

	"github.com/makemytechnology/mmt-mcx/sdp"
)

type callMedia struct {
	ip      string
	rtpPort int

	audioSSRC     uint32
	floorIP       string
	floorPort     int
	floorSSRC     uint32 // SSRC allocated by the client for packets it receives
	floorQueueing bool
	floorPriority int
}

var answerCodecs = []string{"AMR-WB", "AMR", "PCMA", "PCMU"}

// parseOffer extracts both the RTP audio endpoint and the TS 24.380 RTCP APP
// media-plane control endpoint. ok reports a syntactically valid SDP offer.
func parseOffer(contentType, body string) (callMedia, bool) {
	if !strings.Contains(strings.ToLower(contentType), "application/sdp") || body == "" {
		return callMedia{}, false
	}
	session, err := sdp.Parse([]byte(body))
	if err != nil {
		return callMedia{}, false
	}
	out := callMedia{}
	for _, m := range session.Media {
		ip := mediaIP(session, m)
		switch {
		case m.Type == "audio" && m.Port != 0 && out.rtpPort == 0:
			out.ip, out.rtpPort = ip, m.Port
			for _, a := range m.Attributes {
				if a.Key != "ssrc" {
					continue
				}
				first := strings.Fields(a.Value)
				if len(first) > 0 {
					if n, err := strconv.ParseUint(first[0], 10, 32); err == nil {
						out.audioSSRC = uint32(n)
					}
				}
			}
		case m.Type == "application" && strings.EqualFold(m.Proto, "udp") &&
			containsFold(m.Formats, "MCPTT") && m.Port != 0:
			out.floorIP, out.floorPort = ip, m.Port
			for _, a := range m.Attributes {
				if a.Key != "fmtp" {
					continue
				}
				token, params, ok := strings.Cut(strings.TrimSpace(a.Value), " ")
				if !ok || !strings.EqualFold(token, "MCPTT") {
					continue
				}
				for _, raw := range strings.Split(params, ";") {
					param := strings.TrimSpace(raw)
					switch {
					case strings.EqualFold(param, "mc_queueing"):
						out.floorQueueing = true
					case strings.HasPrefix(strings.ToLower(param), "mc_floor_ssrc="):
						n, err := strconv.ParseUint(strings.TrimSpace(strings.SplitN(param, "=", 2)[1]), 10, 32)
						if err == nil {
							out.floorSSRC = uint32(n)
						}
					case strings.HasPrefix(strings.ToLower(param), "mc_priority="):
						n, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(param, "=", 2)[1]))
						if err == nil && n >= 0 && n <= 255 {
							out.floorPriority = n
						}
					}
				}
			}
		}
	}
	return out, out.rtpPort > 0 || out.floorPort > 0
}

func mediaIP(session *sdp.Session, media sdp.MediaDesc) string {
	if media.Connection != nil {
		return media.Connection.Address
	}
	if session.Connection != nil {
		return session.Connection.Address
	}
	return ""
}

func containsFold(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(value, wanted) {
			return true
		}
	}
	return false
}

// buildAnswer retains the historical audio-only helper used by unit tests.
func buildAnswer(offerBody, localIP string, localPort int) string {
	return buildAnswerWithFloor(offerBody, localIP, localPort, 0, 0)
}

// buildAnswerWithFloor selects AMR-WB (or a declared fallback) and, when the
// offer contains m=application ... udp MCPTT, negotiates the dedicated RTCP
// APP control channel and mc_floor_ssrc exactly as TS 24.380 clause 4.3.3
// requires.
func buildAnswerWithFloor(offerBody, localIP string, audioPort, floorPort int, serverReceiveSSRC uint32) string {
	offer, err := sdp.Parse([]byte(offerBody))
	if err != nil {
		return ""
	}
	ans := sdp.AnswerFromOffer(offer, func(m sdp.MediaDesc) int {
		if m.Type != "audio" {
			return -1
		}
		return sdp.PickPTByCodec(answerCodecs...)(m)
	})
	if ans == nil {
		return ""
	}
	ans.Origin.UnicastAddr = localIP
	ans.Connection = &sdp.Connection{NetType: "IN", AddrType: "IP4", Address: localIP}
	accepted := false
	for i, offered := range offer.Media {
		if i >= len(ans.Media) {
			break
		}
		switch {
		case offered.Type == "audio" && ans.Media[i].Port != 0:
			ans.Media[i].Port = audioPort
			ans.Media[i].Connection = nil
			accepted = true
		case offered.Type == "application" && strings.EqualFold(offered.Proto, "udp") &&
			containsFold(offered.Formats, "MCPTT") && floorPort > 0 && serverReceiveSSRC != 0:
			ans.Media[i] = sdp.MediaDesc{
				Type: "application", Port: floorPort, Proto: "udp", Formats: []string{"MCPTT"},
				Attributes: []sdp.Attribute{{Key: "fmtp", Value: "MCPTT mc_queueing;mc_priority=255;mc_floor_ssrc=" + strconv.FormatUint(uint64(serverReceiveSSRC), 10)}},
			}
			accepted = true
		}
	}
	if !accepted {
		return ""
	}
	return string(sdp.Marshal(ans))
}
