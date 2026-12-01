// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package xmldsig implements the subset of W3C XML-Signature Syntax
// and Processing required by 3GPP TS 33.180 Annex D and D.4:
//
//   - HMAC-SHA256 signing/verification of a <KmsRequest> or
//     <KmsResponse> element, using the shared Integrity Key (InK) or
//     Transport Key (TrK). Profile per TS 33.180 D.2.2 / D.3.1.
//   - ECDSA-SHA256 signing/verification of a <KmsRedirectResponse>,
//     with an X.509 certificate inside <ds:KeyInfo><X509Data>. Profile
//     per TS 33.180 D.4.2.
//   - Deterministic element serialisation suitable as inputs to the
//     digest and SignedInfo canonicalisation steps for the closed
//     KMS XML schemas. (Full XML Canonicalisation per REC-xml-c14n-
//     20010315 is NOT implemented — the KMS / KRR schemas have simple
//     flat element structure with a single default namespace, so a
//     namespace-stable, attribute-sorted encoder is sufficient for
//     round-trip signing within this codebase and any peer that
//     follows the same serialisation convention.)
//
// Everything is stdlib-only. Key material is supplied by the caller:
//
//   - HMAC: []byte (TS 33.180 refers to the key as InK or TrK; 256
//     bits recommended per D.2.2).
//   - ECDSA: *ecdsa.PrivateKey on a curve supported by crypto/ecdsa,
//     typically elliptic.P256().
//
// Callers that need a spec-exact XML-C14N output to interop with
// third-party KMS implementations should substitute a proper C14N
// library before digesting; the digest input is exposed via
// CanonicalElement for that purpose.
package xmldsig
