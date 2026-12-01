// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package subset037 implements the FRMCS Communication Functional Module
// (CFM) transport profile from ERA Subset-037-3 v4.1.4.
//
// The normative implementation is the Class-D ALEPKT codec selected from
// Subset-098 by Subset-037-3 table 8, including its ten-octet header,
// CRC-CCITT-FALSE boundary checksum, published vectors, uint16 transport
// sequence, T-CONNECT/T-DATA/T-DISCONNECT primitive ordering, and the 5-second
// FRMCS connection-establishment deadline.
//
// Scope correction: Subset-037-3 explicitly states that it carries no safety
// responsibility. ETCS safety is provided by the separate Subset-037-2 Safety
// Functional Module and security by Subset-146. ATO does not acquire a
// Subset-098-style TTS layer merely by using Subset-037-3.
//
// PDU, Header, ConnectRequest, and DisconnectBody in pdu.go are retained only
// as a deprecated UDP test-harness compatibility envelope for existing bench
// callers. They are not the Subset-037-3 wire format and must not be used as
// production conformance evidence. New transport integrations use ALEPacket
// and CFMConnection over TCP/TLS.
package subset037
