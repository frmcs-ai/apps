// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package sakke implements RFC 6508 and RFC 6509 Parameter Set 1 for the
// FRMCS KMS and on-board media-security path using only the Go standard
// library.
//
// SAKKE Parameter Set 1 is a 1024-bit supersingular pairing construction. It
// is not wire-compatible with a generic BLS curve. The native runtime performs
// the published RFC 6508 Appendix A known-answer tests before declaring itself
// healthy and rejects invalid curve or subgroup points at operational inputs.
package sakke
