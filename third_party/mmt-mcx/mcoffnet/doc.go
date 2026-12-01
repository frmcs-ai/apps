// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcoffnet implements off-network (direct-mode) mission-critical
// push-to-talk: group call setup and release, floor control, and
// emergency / imminent-peril handling between MCPTT clients that have no
// serving MC system in the path — 3GPP TS 24.379 clause 15 ("Off-network
// procedures") and TS 24.380 clause 10 ("Off-network floor control
// procedures"), running over the ProSe direct-communication bearer of
// TS 23.303 clause 4.
//
// # What was verified against primary text, and what was not
//
// This module's specs/ directory (checked before writing a line of this
// package) holds ETSI/ERA railway signalling documents and 3GPP
// conformance-test suites (32290, 33511-33516, 36579, 38141, 38523); it
// does not hold TS 24.379, TS 24.380 or TS 23.303 themselves. Two things
// follow from that, stated the way mciwf.go states its own gaps:
//
//   - The floor-control wire format is NOT reconstructed here. Off-network
//     floor control reuses the mmt-mcx/mcpttfloor codec verbatim — the
//     RTCP APP field encoding of TS 24.380 clause 8 that the on-network
//     server (mcxsip/mcpttsrv) also speaks — because TS 24.380 defines one
//     set of floor-control messages and fields and clause 10 layers
//     off-network arbitration on top of them, not a second encoding. That
//     reuse decision, not the byte layout, is this package's own; nothing
//     in this module could confirm it against clause 10's text directly.
//
//   - Everything else here — the group-call announcement/re-announcement
//     procedure, the distributed call-control role and its handover, the
//     off-network floor arbitration state machine, its timers, and
//     emergency pre-emption — is this package's substantiated
//     reconstruction of the off-network operational model from the
//     publicly documented MCPTT architecture (TS 23.179/23.280 scope
//     descriptions of off-network operation) and from the shared
//     floor-control primitives already in this module, NOT a transcription
//     of TS 24.379 clause 15 or TS 24.380 clause 10 IE tables, which this
//     package could not read. In particular:
//
//   - The outer transport envelope (envelope.go) — message type, group
//     and call identifiers, controller identity, sequence number,
//     emergency/imminent-peril flags — is this package's own framing,
//     not a claimed reproduction of a normative "MONP" octet layout.
//
//   - The off-network floor timers (floor.go: announceInterval,
//     controllerTimeout, floorMaxHold) are named descriptively rather
//     than with the TS 24.380 clause 10 timer identifiers (T2xx/TFxx),
//     because the clause 10 timer table could not be read. The
//     *behaviour* each timer produces — periodic call re-announcement so
//     a late joiner can find an ongoing call, detecting a silent
//     controller and reassigning the call-control role, and reclaiming a
//     floor a talker has held too long — is what clause 10 is understood
//     to require; the exact default durations and identifiers are not.
//
//   - This package's arbitration model designates the current
//     call-controlling peer as the floor arbitrator for that call (every
//     other participant sends its floor requests to the controller and
//     accepts its grants). TS 24.380 clause 10 may define a more general
//     peer-to-peer arbitration that does not assume a single arbitrating
//     peer; this package could not confirm or rule that out. What clause
//     10 is understood to require functionally — priority-ordered
//     arbitration with pre-emption and no server in the path — is
//     implemented; the exact distributed algorithm is this package's own.
//
// A reviewer with access to TS 24.379 clause 15 and TS 24.380 clause 10
// should treat the identifiers and constants above as provisional and
// reconcile them against the primary text; the estate's stated preference
// (PS-FEATURE-GAPS-2026-09-07.md §6, "honest refusal as a pattern") is a
// documented hole over an invented one.
//
// # What this package does not implement at all
//
//   - UE-to-network relay and UE-to-UE relay (TS 23.303 clause 5) — this
//     package is direct peer-to-peer only.
//   - Off-network private call and off-network SDS — only group call and
//     its floor control are in scope here (PS-FEATURE-GAPS-2026-09-07.md
//     §1.1 names group off-network PTT as the gap; private call and data
//     off-network are a further gap this package does not close).
//   - Off-network security (TS 33.180's off-network key distribution) —
//     frames on the bench transport are sent in clear; a deployment would
//     need the off-network PCK/GMK material this module's mikey/mcgms
//     packages do not yet distribute over a serverless bearer.
//   - A real PC5/ProSe sidelink radio bearer — bearer_pc5.go's adapter
//     refuses to start; see its doc comment.
//   - Active discovery (a late joiner announcing itself and soliciting an
//     immediate response) — this package's late-joiner support is purely
//     passive: a joiner waits for the controller's next periodic
//     re-announcement. MsgGroupCallProbe is reserved for that and unused.
package mcoffnet
