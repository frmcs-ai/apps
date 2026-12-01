// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package subset098 implements the Safe Application Intermediate (SAI)
// sub-layer and the Class-D ALE profile from UNISIG Subset-098 v3.0.0.
//
// The SAI wire header is the standard one-octet message type, uint16 sequence
// number, and mutually exclusive TTS or EC defence fields. It does not contain
// SenderID/ReceiverID fields or a trailing CRC. Integrity and authentication
// are supplied by the Euroradio Safety Layer below SAI; ALEPKT alone uses the
// published FCS-16 header-boundary checksum.
//
// This package provides SAI TTS/EC codecs, strict configurable sequence
// defence, timestamp validity checks using the specified 10 ms units, and
// fail-closed clock-offset bounds. The full five-message clock-offset exchange
// and EC-cycle scheduler belong to a connection-level SAI runtime and must be
// completed before claiming a live RBC-RBC safe connection.
//
// Subset-037-3 selects the Subset-098 Class-D ALE packetisation for FRMCS CFM
// transport; that codec and primitive state machine live in package subset037.
package subset098
