// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmlenc

import "encoding/xml"

// XML Encryption namespace URIs.
const (
	NamespaceXEnc = "http://www.w3.org/2001/04/xmlenc#"
	NamespaceDS   = "http://www.w3.org/2000/09/xmldsig#"
)

// Algorithm URIs used by TS 33.180.
const (
	// AlgAES256KW — RFC 3394 AES Key Wrap with 256-bit KEK. Used to
	// wrap TrK/InK/SAKKE/ECCSI key material in KMS messages.
	AlgAES256KW = "http://www.w3.org/2001/04/xmlenc#kw-aes256"

	// AlgAES128GCM — AES-128 in Galois/Counter Mode. Used to
	// encrypt KmsResponse payloads when confidentiality is required
	// (TS 33.180 D.3.1).
	AlgAES128GCM = "http://www.w3.org/2009/xmlenc11#aes128-gcm"

	// TypeEncryptedKey is the xsi:type for <EncryptedKey> when it
	// carries a wrapped symmetric key.
	TypeEncryptedKey = "http://www.w3.org/2001/04/xmlenc#EncryptedKey"

	// TypeContent is the xsi:type for <EncryptedData> when it
	// carries encrypted XML content.
	TypeContent = "http://www.w3.org/2001/04/xmlenc#Content"
)

// EncryptionMethod identifies the algorithm URI.
type EncryptionMethod struct {
	XMLName   xml.Name `xml:"http://www.w3.org/2001/04/xmlenc# EncryptionMethod"`
	Algorithm string   `xml:"Algorithm,attr"`
}

// KeyInfo carries a KeyName referencing the KEK by identifier. Used
// both inside <EncryptedKey> (KEK → wrapping key) and inside
// <EncryptedData> (which key was used for content encryption).
type KeyInfo struct {
	XMLName xml.Name `xml:"http://www.w3.org/2000/09/xmldsig# KeyInfo"`
	KeyName string   `xml:"KeyName,omitempty"`
}

// CipherData holds the base64 ciphertext.
type CipherData struct {
	XMLName     xml.Name `xml:"http://www.w3.org/2001/04/xmlenc# CipherData"`
	CipherValue string   `xml:"CipherValue"`
}

// EncryptedKey is an <xenc:EncryptedKey> element carrying a wrapped
// symmetric key. Used inside KMS EncKeyContentType to transport
// SAKKE/ECCSI/TrK/InK key material.
type EncryptedKey struct {
	XMLName          xml.Name         `xml:"http://www.w3.org/2001/04/xmlenc# EncryptedKey"`
	Type             string           `xml:"Type,attr,omitempty"`
	EncryptionMethod EncryptionMethod `xml:"EncryptionMethod"`
	KeyInfo          *KeyInfo         `xml:"KeyInfo,omitempty"`
	CipherData       CipherData       `xml:"CipherData"`
	// CarriedKeyName names the wrapped key for the receiver — e.g.
	// the SAKKE KEK identifier or new TrK-ID in a KmsKeyProv message.
	CarriedKeyName string `xml:"CarriedKeyName,omitempty"`
}

// EncryptedData is an <xenc:EncryptedData> element carrying ciphered
// XML content. Used to wrap an entire <KmsMessage> when the KMS
// needs to encrypt its payload (TS 33.180 D.3.1 "confidentiality
// applied to the KmsResponse payload").
type EncryptedData struct {
	XMLName          xml.Name         `xml:"http://www.w3.org/2001/04/xmlenc# EncryptedData"`
	Type             string           `xml:"Type,attr,omitempty"`
	EncryptionMethod EncryptionMethod `xml:"EncryptionMethod"`
	KeyInfo          *KeyInfo         `xml:"KeyInfo,omitempty"`
	CipherData       CipherData       `xml:"CipherData"`
}
