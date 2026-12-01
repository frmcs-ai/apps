// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"github.com/makemytechnology/mmt-mcx/xmldsig"
	"github.com/makemytechnology/mmt-mcx/xmlenc"
)

// XML namespaces per TS 33.180 Annex D.
const (
	NamespaceKMS       = "urn:3gpp:ns:mcsecKMSInterface:1.0"
	NamespaceKMSExt    = "urn:3gpp:ns:mcsecKMSInterface:extensions:1.0"
	NamespaceKMSKRR    = "urn:3gpp:ns:mcsecKMSKRR:1.0"
	NamespaceXMLDsig   = "http://www.w3.org/2000/09/xmldsig#"
	NamespaceXMLEnc    = "http://www.w3.org/2001/04/xmlenc#"
	NamespaceXSI       = "http://www.w3.org/2001/XMLSchema-instance"
	NamespaceXSISchema = "http://www.w3.org/2001/XMLSchema"
)

// Version strings per TS 33.180 Annex D.
const (
	VersionKmsRequest  = "1.1.0" // D.2.2 KmsRequest
	VersionKmsResponse = "1.0.0" // D.3.1 KmsResponse
	VersionKmsInit     = "1.0.0" // D.3.1 KmsInit
	VersionKmsKeyProv  = "1.0.0" // D.3.1 KmsKeyProv
	VersionKmsCertCache = "1.0.0" // D.3.1 KmsCertCache
	VersionKmsKeySet   = "1.1.0" // D.3.3 KmsKeySet
	VersionKmsCert11   = "1.1.0" // D.3.2 KmsCertificate (original)
	VersionKmsCert12   = "1.2.0" // D.3.2 KmsCertificate (security gateway)
)

// KMS certificate role values per D.3.2.2 Role attribute.
const (
	RoleRoot     = "Root"
	RoleExternal = "External"
)

// RequestPath names the "/keymanagement/identity/v1/..." subdirectory
// for each KMS request type (TS 33.180 D.2.3–D.2.8). Join with the
// domain-specific root to form the full URL.
const (
	PathInit      = "init"      // D.2.3 KMS Initialize
	PathKeyprov   = "keyprov"   // D.2.4 KMS KeyProvision
	PathCertCache = "certcache" // D.2.5 KMS CertCache
	PathCert      = "cert"      // D.2.6 KMS Cert
	PathLookup    = "lookup"    // D.2.7 KMS Discovery Lookup
	PathRedirect  = "redirect"  // D.2.8 KMS Redirect Upload
)

// RawXML preserves an XML fragment verbatim. Used for elements whose
// internal structure is governed by a different specification (XML
// Digital Signature, XML Encryption) and should pass through this
// package unchanged.
type RawXML struct {
	InnerXML []byte `xml:",innerxml"`
}

// Signature is a type alias for the XML Digital Signature element
// parsed and produced by the xmldsig package. Kept as a name in this
// package so existing references (e.g. in request.go / response.go /
// certificate.go) continue to work.
type Signature = xmldsig.Signature

// EncKeyContent holds an <EncKeyContentType> value containing an
// <xenc:EncryptedKey>. Used by KmsKeySet (UserDecryptKey,
// UserSigningKeySSK, UserPubTokenPVT) and by KmsInitTkIkType /
// KmsKeyProvTkIkType (NewTransportKey, NewIntegrityKey) to carry
// wrapped key material.
//
// The AES-KW / AES-GCM algorithms are implemented in the xmlenc
// package; construct an EncKeyContent via xmlenc.WrapEncryptedKey and
// recover the plaintext with (*EncryptedKey).Unwrap.
type EncKeyContent struct {
	XsiType      string               `xml:"http://www.w3.org/2001/XMLSchema-instance type,attr,omitempty"` // "EncKeyContentType"
	EncryptedKey *xmlenc.EncryptedKey `xml:",omitempty"`
}

// ErrorType is the KMS error payload (D.3.5.1 ErrorType).
type ErrorType struct {
	ErrorCode int    `xml:"ErrorCode"`
	ErrorMsg  string `xml:"ErrorMsg"`
}
