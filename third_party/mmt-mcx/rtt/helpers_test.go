// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import "encoding/binary"

// buildRTP assembles a bare RTP packet (RFC 3550 §5.1, no CSRC or
// extension) for tests that drive Receiver directly without going
// through Sender.
func buildRTP(seq uint16, ts uint32, ssrc uint32, marker bool, pt uint8, payload []byte) []byte {
	pkt := make([]byte, rtpHeaderLen+len(payload))
	pkt[0] = 0x80
	if marker {
		pkt[1] = 0x80 | pt
	} else {
		pkt[1] = pt & 0x7F
	}
	binary.BigEndian.PutUint16(pkt[2:4], seq)
	binary.BigEndian.PutUint32(pkt[4:8], ts)
	binary.BigEndian.PutUint32(pkt[8:12], ssrc)
	copy(pkt[12:], payload)
	return pkt
}
