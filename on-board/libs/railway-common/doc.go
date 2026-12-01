// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package railwaycommon is the import root for on-board (TOBA) FRMCS
// helpers that are specific to the on-board side.
//
// Scope split between this module and the sibling track-side module
// (../../../track-side/libs/railway-common):
//
//   - obapp       — OB_APP reference point client (FFFIS §9). Lives
//     here; the trackside counterpart is tsapp (FFFIS §10).
//   - frmcsapp    — service bootstrap tailored to OB_APP Local Binding.
//     Trackside has its own copy against tsapp.
//   - mcxid / mcxauth / kmsmsg / kmssrv / xmldsig / xmlenc / eccsi
//     / subset037 / subset098 / subset147 — REUSED FROM TRACKSIDE via
//     go.work use directives. They are bit-identical on both FRMCS
//     sides: the specs they implement (3GPP TS 23.280 §8 identifiers,
//     TS 33.180 Annex B OIDC, TS 33.180 Annex D KMS XML, W3C XML-Dsig
//     / Enc, RFC 6507 ECCSI, ERA Subset-037-3 / 098 / 147) are
//     endpoint-agnostic.
//
// If an on-board deviation from the shared code ever becomes
// necessary, fork the package here rather than branching inside the
// trackside copy.
package railwaycommon
