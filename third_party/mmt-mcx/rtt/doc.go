// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rtt implements real-time text (RTT) for mission-critical and
// next-generation emergency calling: the ITU-T T.140 character and
// control-code conventions, the RFC 4103 RTP payload format for text
// conversation, and the RFC 2198 redundant-payload scheme RFC 4103
// reuses to survive packet loss on the lossy links MC and NG911
// traffic actually runs over.
//
// Real-time text is mandated for next-generation emergency calling and
// is the estate's only accessibility feature for deaf and
// hard-of-hearing users (docs/PS-FEATURE-GAPS-2026-09-07.md §1.6, §4).
// Its value depends entirely on the redundancy scheme implemented
// here: without it, one lost UDP packet loses characters permanently
// and silently, which is not an acceptable failure mode for either an
// emergency channel or an accessibility feature.
//
//   - t140.go:     the ITU-T T.140 character conventions this package
//     acts on — clause 6 character repertoire (ISO 10646 / Unicode),
//     clause 7 control codes (Backspace deletes the preceding
//     character; the new-line conventions), clause 8 UTF-8 coding, and
//     the Addendum 1 missing-text marker (U+FFFD) RFC 4103 §5.3
//     requires for an unrecoverable loss. A streaming decoder
//     reassembles a character whose UTF-8 encoding is split across two
//     transmission units, and a Buffer applies Backspace and the
//     byte-order-mark rule to the assembled character stream.
//   - red.go:      the generic RFC 2198 redundant RTP payload codec
//     (header-block layout, primary-block-last convention) that RFC
//     4103 reuses unchanged for text.
//   - sender.go:   buffers text typed by the local user and builds one
//     RFC 4103 RTP packet per transmission interval, carrying the
//     configured number of redundant generations of prior primary
//     blocks alongside the new one.
//   - receiver.go: reassembles the character stream from primary and
//     redundant blocks in RTP sequence-number order, recovering text
//     that was lost in transit whenever a later packet's redundancy
//     still covers it, and reporting — never hiding — a loss the
//     redundancy could not cover.
//   - sdp.go:      the RFC 4103 §7.2 SDP offer/answer for the
//     text/t140 and (RFC 2198) red payload types.
//
// Transport-agnostic, in the same sense mcdata is: this package builds
// and parses RTP octets and SDP bodies, but it opens no socket and
// runs no SIP dialog. Deliberately out of scope: the SIP session that
// negotiates and carries this RTT stream, and the emergency-call
// routing (NG911 / MC emergency alert) that would invoke it — both
// belong to the consuming product plane.
package rtt
