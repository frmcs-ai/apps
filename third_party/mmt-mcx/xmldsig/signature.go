// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmldsig

import "encoding/xml"

// W3C / 3GPP algorithm URIs.
const (
	// AlgCanonicalXML10 — inclusive canonical XML 1.0 (REC-xml-c14n-20010315).
	AlgCanonicalXML10 = "http://www.w3.org/TR/2001/REC-xml-c14n-20010315"
	// AlgSHA256 — SHA-256 message digest (xmlenc#sha256).
	AlgSHA256 = "http://www.w3.org/2001/04/xmlenc#sha256"
	// AlgHMACSHA256 — HMAC-SHA256 signature (xmldsig-more#hmac-sha256).
	AlgHMACSHA256 = "http://www.w3.org/2001/04/xmldsig-more#hmac-sha256"
	// AlgECDSASHA256 — ECDSA with SHA-256 signature.
	AlgECDSASHA256 = "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256"
)

// Namespace for the W3C XML Digital Signature elements.
const NamespaceDS = "http://www.w3.org/2000/09/xmldsig#"

// Signature is the <ds:Signature> element per W3C xmldsig-core.
type Signature struct {
	XMLName        xml.Name   `xml:"http://www.w3.org/2000/09/xmldsig# Signature"`
	SignedInfo     SignedInfo `xml:"SignedInfo"`
	SignatureValue string     `xml:"SignatureValue"`
	KeyInfo        *KeyInfo   `xml:"KeyInfo,omitempty"`
}

// SignedInfo describes what is signed and how.
type SignedInfo struct {
	XMLName                xml.Name               `xml:"SignedInfo"`
	CanonicalizationMethod CanonicalizationMethod `xml:"CanonicalizationMethod"`
	SignatureMethod        SignatureMethod        `xml:"SignatureMethod"`
	Reference              Reference              `xml:"Reference"`
}

// CanonicalizationMethod names the C14N algorithm URI.
type CanonicalizationMethod struct {
	Algorithm string `xml:"Algorithm,attr"`
}

// SignatureMethod names the signing algorithm URI. HMACOutputLength
// is used only for HMAC signatures (TS 33.180 D.2.2 mandates 256).
type SignatureMethod struct {
	Algorithm        string `xml:"Algorithm,attr"`
	HMACOutputLength int    `xml:"HMACOutputLength,omitempty"`
}

// Reference points at the signed element and carries its digest.
type Reference struct {
	URI          string       `xml:"URI,attr"`
	DigestMethod DigestMethod `xml:"DigestMethod"`
	DigestValue  string       `xml:"DigestValue"`
}

// DigestMethod names the digest algorithm URI.
type DigestMethod struct {
	Algorithm string `xml:"Algorithm,attr"`
}

// KeyInfo carries the key identifier or certificate the verifier
// should use. Exactly one of KeyName / X509Data is populated per the
// profile in use: HMAC sigs use KeyName; ECDSA sigs use X509Data.
type KeyInfo struct {
	XMLName  xml.Name  `xml:"http://www.w3.org/2000/09/xmldsig# KeyInfo"`
	KeyName  string    `xml:"KeyName,omitempty"`
	X509Data *X509Data `xml:"X509Data,omitempty"`
}

// X509Data carries an X.509 certificate per xmldsig-core §4.4.4.
type X509Data struct {
	X509Certificate string `xml:"X509Certificate"`
}
