// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"time"
)

// KmsCertificate represents a KMS Certificate — TS 33.180 D.3.2.2
// Table D.3.2.2-1. "Root" certificates belong to the issuing KMS;
// "External" certificates are those of other KMSs cached for
// inter-domain communication.
type KmsCertificate struct {
	XMLName           xml.Name   `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 KmsCertificate"`
	ID                string     `xml:"Id,attr,omitempty"`
	Version           string     `xml:"Version,attr"`
	Role              string     `xml:"Role,attr"`
	IsSecurityGateway *bool      `xml:"IsSecurityGateway,attr,omitempty"`
	CertUri           string     `xml:"CertUri,omitempty"`
	KmsUri            string     `xml:"KmsUri"`
	Issuer            string     `xml:"Issuer,omitempty"`
	ValidFrom         *time.Time `xml:"ValidFrom,omitempty"`
	ValidTo           *time.Time `xml:"ValidTo,omitempty"`
	Revoked           *bool      `xml:"Revoked,omitempty"`
	// UserIdFormat MUST be "2" per TS 33.180 D.3.2.2 (MC system uses
	// the UID generation scheme of F.2.1).
	UserIdFormat  string `xml:"UserIdFormat"`
	UserKeyPeriod int    `xml:"UserKeyPeriod"`
	UserKeyOffset int    `xml:"UserKeyOffset"`
	// PubEncKey is the SAKKE "Z_T" public key (RFC 6508), hex-encoded.
	PubEncKey string `xml:"PubEncKey,omitempty"`
	// PubAuthKey is the ECCSI "KPAK" public key (RFC 6507), hex-encoded.
	PubAuthKey    string         `xml:"PubAuthKey"`
	ParameterSet  int            `xml:"ParameterSet,omitempty"`
	KmsDomainList *KmsDomainList `xml:"KmsDomainList,omitempty"`
}

// KmsDomainList is a container element holding one or more KmsDomain
// URIs associated with a KMS certificate.
type KmsDomainList struct {
	Domain []string `xml:"KmsDomain"`
}

// SignedKmsCertificate wraps a KmsCertificate with an ECDSA-SHA256
// XML signature (TS 33.180 D.3.5.1). Used inside a KmsCertCache.
type SignedKmsCertificate struct {
	XMLName     xml.Name       `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 SignedKmsCertificate"`
	ID          string         `xml:"Id,attr,omitempty"`
	Certificate KmsCertificate `xml:"KmsCertificate"`
	Signature   *Signature     `xml:",omitempty"`
}

// BoolPtr / TimePtr / UintPtr helpers so callers don't need to take
// the address of a literal inline when populating optional fields.
func BoolPtr(b bool) *bool           { return &b }
func TimePtr(t time.Time) *time.Time { return &t }
