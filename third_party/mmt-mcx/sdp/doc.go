// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package sdp implements an RFC 4566 Session Description Protocol parser
// and builder, plus RFC 3264 offer / answer helpers.
//
// Why this lives in mmt-mcx: both the trackside VAS and the trackside /
// on-board CCTV services need SDP, and so does any other MCX plane. VAS terminates SIP
// INVITEs (TS 24.379) that carry SDP offers in their bodies and must
// respond with a 200 OK containing an answer. CCTV negotiates RTP
// transport with the trackside receiver via the SDP carried inside the
// FRMCS session setup (FFFIS §10.9 sessionParameters).
//
// Scope:
//
//   - Parser handles every "line" type a typical MCPTT or RTP/AVP SDP
//     carries: v= o= s= i= u= e= p= c= b= t= r= z= k= a= m=.
//   - Media descriptions include c=, b=, and a= within their scope.
//   - Round-trip preserves the original line order at the session level
//     and within each media block, so a parsed-and-re-emitted SDP keeps
//     its semantic shape (interop with strict peers).
//   - Helpers: AddAttribute, FindAttribute, ParseRtpmap, ParseFmtp,
//     CodecsByPT, AnswerFromOffer.
//
// Out of scope (deliberate):
//
//   - SDP grouping (RFC 5888) and BUNDLE attributes — relevant to
//     WebRTC, not to FRMCS MCPTT.
//   - DTLS / ICE / SDES key exchange — wire SRTP in xmldsig/eccsi flows
//     once SAKKE lands.
//   - SDP CAPNEG — overkill for the FRMCS profile.
//
// References:
//
//   - RFC 4566 — SDP: Session Description Protocol.
//   - RFC 3264 — An Offer/Answer Model with SDP.
//   - RFC 4585 — Extended RTP Profile for RTCP-Based Feedback (a=rtcp-fb).
//   - 3GPP TS 24.379 — MCPTT SIP signalling (uses SDP bodies).
package sdp
