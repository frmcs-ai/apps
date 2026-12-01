// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package kmsmsg implements the KMS provisioning XML messages defined
// in 3GPP TS 33.180 v19.4.0 Annex D (normative). The KMS (Key
// Management Server) and its client exchange these messages over
// HTTPS POST against a `/keymanagement/identity/v1/...` tree.
//
// What's implemented:
//
//   - Request envelopes: KmsRequest, SignedKmsRequest (D.2.2).
//   - Response envelopes: KmsResponse, SignedKmsResponse (D.3.1).
//   - KMSMessage choice: KmsInit, KmsKeyProv, KmsCertCache (D.3.1).
//   - KmsCertificate (D.3.2) — root + external KMS certs.
//   - KmsKeySet (D.3.3) — per-user key material.
//   - Request paths and subdirectory constants (D.2.3–D.2.8).
//
// What's preserved but not parsed:
//
//   - XML Digital Signatures (<ds:Signature>) — kept as raw inner XML
//     so applications can feed them to an XML-dsig verifier.
//   - XML-encrypted key payloads (<xenc:EncryptedKey> inside
//     UserDecryptKey, UserSigningKeySSK, UserPubTokenPVT,
//     NewTransportKey, NewIntegrityKey) — kept as raw inner XML for
//     later processing by an XML-enc library.
//
// This scope matches what the `services/kms` and `services/pki`
// scaffolds need today: parse incoming requests, emit structured
// responses, and shuttle opaque signature / encrypted-key blobs
// through unchanged.
package kmsmsg
