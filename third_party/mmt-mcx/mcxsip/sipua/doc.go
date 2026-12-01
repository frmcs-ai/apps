// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package sipua is a lightweight SIP User Agent Client (UAC) around the
// vendored RFC 3261 stack for MC clients that ORIGINATE calls: cab
// radios and on-board VAS sub-apps on the railway plane, responder and
// vehicle radios on the public-safety plane. The application obtains a
// bearer its own way (an OB_APP session, a PS site network); this
// package composes the INVITE and drives the INVITE/BYE dialogs.
//
// What it does:
//
//   - Builds a SIP INVITE carrying the MCPTT Resource-Priority header
//     per 3GPP TS 24.379 §6.2.8 (emergency > imminent-peril > normal) and
//     sends it over UDP to the configured SIP peer.
//   - SDP offer/answer: a configured media port produces an AMR-WB offer
//     and successful answers are parsed into the dialog status. A zero
//     media port keeps the TS 24.379 pre-established / delayed-offer
//     mode for deployments whose IMS core owns media negotiation.
//   - Answers a peer's BYE (RFC 3261 §15.1.2) and reports it through
//     OnRemoteBye so the application can stop media and release keys.
//
// Deliberately outside this call-control package:
//
//   - Audio RTP/SRTP sender and receiver: SDP endpoints are negotiated,
//     but microphone/speaker framing lives in the application's media
//     session (see mmt-mcx/media for the physical audio path).
//   - REGISTER: the UE is assumed registered out-of-band or via a
//     separate authentication client; sipua only drives INVITE/BYE.
//
// Resource-Priority tags map to MCPTT priorities as documented in
// Priority below; the terminating MCPTT server classifies on the same
// tags.
package sipua
