// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"time"
)

// KmsKeySet represents a KMS Key Set — TS 33.180 D.3.3.2 Table
// D.3.3.2-1. Holds user-specific key material (SAKKE decryption key,
// ECCSI signing key SSK, public validation token PVT) for a user
// identified by UserUri / UserID, valid over a key period.
//
// The three key fields carry XML-encrypted payloads
// (<xenc:EncryptedKey>) per the security extension in Annex D. They
// are preserved as EncKeyContent raw inner XML so a downstream
// XML-enc library can decrypt them with the shared TrK.
type KmsKeySet struct {
	XMLName           xml.Name       `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 KmsKeySet"`
	ID                string         `xml:"Id,attr,omitempty"`
	Version           string         `xml:"Version,attr"`
	KmsUri            string         `xml:"KmsUri"`
	CertUri           string         `xml:"CertUri,omitempty"`
	Issuer            string         `xml:"Issuer,omitempty"`
	UserUri           string         `xml:"UserUri"`
	// UserID is the base64-encoded UID (TS 33.180 F.2.1).
	UserID            string         `xml:"UserID"`
	ValidFrom         *time.Time     `xml:"ValidFrom,omitempty"`
	ValidTo           *time.Time     `xml:"ValidTo,omitempty"`
	KeyPeriodNo       int            `xml:"KeyPeriodNo"`
	Revoked           *bool          `xml:"Revoked,omitempty"`
	UserDecryptKey    *EncKeyContent `xml:"UserDecryptKey,omitempty"`
	UserSigningKeySSK *EncKeyContent `xml:"UserSigningKeySSK,omitempty"`
	UserPubTokenPVT   *EncKeyContent `xml:"UserPubTokenPVT,omitempty"`
}
