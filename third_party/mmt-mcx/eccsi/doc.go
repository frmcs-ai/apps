// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package eccsi implements ECCSI — Elliptic Curve-based Certificate-
// less Signatures for Identity-based Encryption — per IETF RFC 6507.
// ECCSI is the identity-based signing scheme used by the 3GPP MC
// service (TS 33.180 §5) for signing SIP/MCData payloads and KMS
// Key Provisioning messages.
//
// What's implemented:
//
//   - KMS root setup (RFC 6507 §4.1 "KPAK / KSAK" key-pair).
//   - Per-user Signing Secret Key (SSK) and Public Validation Token
//     (PVT) generation by the KMS (§4.2).
//   - Signature generation (§5.2.1) over a message + identifier.
//   - Signature verification (§5.2.2) using (KPAK, PVT, identifier).
//
// The curve used is NIST P-256 — the parameter set n=1 referenced
// in TS 33.180 F.2 KMS Certificate UserIdFormat = "2". All big-int
// arithmetic lives in crypto/elliptic + math/big; no external deps.
//
// SAKKE (RFC 6508) is a companion identity-based encryption scheme
// that requires a pairing-friendly curve. The Go standard library
// does not provide one, so SAKKE is deferred until an approved
// pairing library can be vendored or written (tracked as a separate
// deferred item in memory).
package eccsi
