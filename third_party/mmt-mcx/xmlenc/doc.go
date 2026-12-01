// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package xmlenc implements the subset of W3C XML-Encryption required
// by 3GPP TS 33.180 Annex D for carrying protected key material and
// ciphered payloads inside KMS messages:
//
//   - AES Key Wrap (RFC 3394) with a 256-bit KEK — algorithm URI
//     http://www.w3.org/2001/04/xmlenc#kw-aes256. Used to wrap/
//     unwrap Transport Keys (TrK), Integrity Keys (InK), SAKKE
//     receiver keys, ECCSI signing keys, and public validation
//     tokens exchanged between the KMS and its clients (D.3.1 +
//     D.3.3 KmsKeySet + D.3.5.1 KmsInitTkIkType / KmsKeyProvTkIkType).
//   - AES-128-GCM — algorithm URI
//     http://www.w3.org/2009/xmlenc11#aes128-gcm. Used to protect
//     entire KmsMessage payloads when the KMS operator requires
//     confidentiality (D.3.1 "When confidentiality is applied to
//     the KmsResponse payload (KmsMessage)...").
//
// Go types mirror the relevant <xenc:EncryptedKey> / <xenc:CipherData>
// elements so they can be marshalled with encoding/xml alongside the
// rest of the KMS schema.
//
// Stdlib-only: crypto/aes + crypto/cipher for AES-GCM; a pure-Go
// implementation of RFC 3394 lives in aeskw.go.
package xmlenc
