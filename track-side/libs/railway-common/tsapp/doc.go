// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package tsapp is a client for the FRMCS TS_APP reference point,
// connecting a trackside Railway Application to a FRMCS Trackside
// Gateway per UIC FRMCS FFFIS v2.1.0 (FFFIS-7950).
//
// Reference points and layering:
//
//   - Trackside Application <-- TS_APP --> FRMCS Trackside Gateway
//     (SRS §6.4.1.2, FFFIS §10)
//   - Transport: HTTP/2 (RFC 9113) over TLS 1.3 (RFC 8446) with mutual
//     X.509 certificate authentication (FFFIS §6.6, §6.7).
//   - Body: JSON (RFC 8259), Content-Type "application/json"
//     (FFFIS §10.5).
//   - Notifications: Server-Sent Events; each "data:" field carries a
//     JSON-encoded TsEventType value (FFFIS §10.9.1.8, Annex B).
//
// API URI form (FFFIS §10.3.1):
//
//	{apiRoot}/tsapp/{apiVersion}/<ResourceName>
//
// where {apiRoot} is "https://<localIdApiRoot>" — the IP or FQDN of the
// Trackside Gateway — and {apiVersion} is "v0.1" for FFFIS v2.1.0
// (§10.2.3i).
//
// Types in this package mirror the normative ASN.1 definitions in
// FFFIS Annex B. The original ASN.1 source is preserved in
// ./spec/tsapp.asn1.
package tsapp
