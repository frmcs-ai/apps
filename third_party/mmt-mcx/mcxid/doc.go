// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package mcxid defines the Mission Critical application-plane
// identifier types specified in 3GPP TS 23.280 §8 (v19.10.0). These
// identifiers cross every trackside FRMCS service that interacts with
// the MCX core — MC user identity for authentication, MC service
// user identity for application-layer addressing, MC service group
// identity for group calls, MC system identity for federation, and
// Functional Alias for role-based addressing.
//
// Conformance notes:
//
//   - MC service ID, MC service group ID, MC system ID, and
//     Functional Alias SHALL be URIs (RFC 3986). TS 23.280 §8.1.2,
//     §8.1.3, §8.1.4, §8.1.5.
//   - MC ID is opaque to the MC services — it is used against the
//     Identity Management Server only (§8.1.1; see TS 33.180 §5.1).
//     Uniqueness to the IdMS is required but there is no prescribed
//     URI form.
//   - Functional Alias URIs use the home MC system functional alias
//     controlling server as the host component (§8.1.5).
//
// The types are distinct named strings so that the Go type checker
// catches cross-identifier misuse (e.g. passing an MC ID where an MC
// Service ID is expected).
package mcxid
