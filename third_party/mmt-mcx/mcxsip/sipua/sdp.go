// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// sdp.go — SDP offer construction for MCPTT INVITEs (RFC 3264 §5,
// RFC 4566). The offer advertises one AMR-WB audio stream (TS 26.171,
// the MCPTT speech codec) plus telephone-event (RFC 4733) so the
// answerer can pick a payload type and the network can bind
// port-exact QoS to the RTP flow.
package sipua

import (
	"net"
	"strconv"

	"github.com/makemytechnology/mmt-mcx/sdp"
)

func itoa(n int) string { return strconv.Itoa(n) }

// AMR-WB dynamic payload types. The values are offer-local (RFC 3551
// §6: dynamic range 96–127); the answerer echoes the ones it keeps.
const (
	ptAMRWB    = 97
	ptTelEvent = 100
)

// buildAudioOffer renders a minimal single-stream AMR-WB audio offer
// originated by `user` on `ip:port`. octetAlign=1 mirrors the
// mandatory MCPTT AMR-WB fmtp (TS 26.171 / TS 24.229 media handling).
// session carries session-level attributes — the a=key-mgmt:mikey
// I_MESSAGE of a private call with end-to-end security (TS 24.379
// §6.2.1 item 4, RFC 4567 §3.1) is placed there so it governs every
// media line of the offer.
func buildAudioOffer(user string, ip net.IP, port int, session []sdp.Attribute) []byte {
	addr := "0.0.0.0"
	if ip != nil {
		addr = ip.String()
	}
	s := &sdp.Session{
		Version: 0,
		Origin: sdp.Origin{
			Username: user, SessionID: "0", SessionVer: "0",
			NetType: "IN", AddrType: "IP4", UnicastAddr: addr,
		},
		Name:       "FRMCS MCPTT",
		Connection: &sdp.Connection{NetType: "IN", AddrType: "IP4", Address: addr},
		Timings:    []sdp.Timing{{Start: 0, Stop: 0}},
		Attributes: session,
		Media: []sdp.MediaDesc{{
			Type:    "audio",
			Port:    port,
			Proto:   "RTP/AVP",
			Formats: []string{itoa(ptAMRWB), itoa(ptTelEvent)},
			Attributes: []sdp.Attribute{
				{Key: "rtpmap", Value: itoa(ptAMRWB) + " AMR-WB/16000"},
				{Key: "fmtp", Value: itoa(ptAMRWB) + " octet-align=1;mode-change-capability=2"},
				{Key: "rtpmap", Value: itoa(ptTelEvent) + " telephone-event/16000"},
				{Key: "fmtp", Value: itoa(ptTelEvent) + " 0-15"},
				{Key: "sendrecv", Value: ""},
			},
		}},
	}
	return sdp.Marshal(s)
}
