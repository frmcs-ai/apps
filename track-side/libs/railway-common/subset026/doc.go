// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package subset026 implements the ERTMS/ETCS Euroradio message envelope and
// the Baseline 4 radio-message schemas from ERA SUBSET-026-7/8 v4.0.0.
//
// The codec is bit exact (most-significant bit first), validates L_MESSAGE and
// L_PACKET, implements all 67 chapter-7 packet-body schemas, and processes
// chapter-8 Eurobalise/Euroloop user data including balise-group consistency.
// ReferenceEngine supplies deterministic non-vital application semantics for
// integration tests. Physical air-gap coding, braking/odometry hardware and SIL
// certification remain deployment and independent-assurance boundaries.
package subset026
