// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package obapp is a client for the FRMCS OB_APP reference point,
// connecting an on-board Railway Application to the On-Board FRMCS
// per UIC FRMCS FFFIS v2.1.0 (FFFIS-7950) §9.
//
// Reference points and layering:
//
//   - On-Board Application <-- OB_APP --> On-Board FRMCS
//     (SRS §6.4.1.1, FFFIS §5.1, §9)
//   - Transport: HTTP/2 (RFC 9113) over TLS 1.3 (RFC 8446) with mutual
//     X.509 certificate authentication (FFFIS §6.3, §6.7).
//   - Body: JSON (RFC 8259), Content-Type "application/json"
//     (FFFIS §9.7).
//   - Notifications: Server-Sent Events; each "data:" field carries a
//     JSON-encoded ObEventType value (FFFIS §9.11.1.8, Annex A).
//
// API URI form (FFFIS §9.5.1):
//
//	{apiRoot}/obapp/{apiVersion}/<ResourceName>
//
// where {apiRoot} is "https://<localIdApiRoot>" — the IP or FQDN of
// the On-Board FRMCS as seen on the train IP network — and
// {apiVersion} is "v0.1" for FFFIS v2.1.0 (§9.4.3i).
//
// Features that exist on OB_APP but not on TS_APP:
//
//   - ftdAvlNotif — FRMCS Transport Domain availability (§9.11.1.11).
//     Absent on trackside since the gateway is infrastructure.
//   - Notification channels — location reporting subscription with
//     periodic / distance / cell-change modes (§9.11.3). The on-board
//     unit is mobile, so these channels are only meaningful here.
//   - nwTransition flag — on FTD/FSD availability events to distinguish
//     network-transition-induced changes from service failures.
//   - frmcsDomain / servingCellId / GNSS attributes on
//     LocReportNotifData (§9.4.1 rows 29-38).
//
// Types in this package mirror the normative ASN.1 definitions in
// FFFIS Annex A. See ./spec/obapp.asn1 for the original source.
package obapp
