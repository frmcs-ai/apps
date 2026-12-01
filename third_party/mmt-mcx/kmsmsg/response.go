// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"fmt"
	"time"
)

// KmsResponse is the body of a KMS provisioning response — TS 33.180
// D.3.1 Table D.3.1-1.
type KmsResponse struct {
	XMLName      xml.Name    `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 KmsResponse"`
	ID           string      `xml:"Id,attr,omitempty"`
	Version      string      `xml:"Version,attr"`
	UserUri      string      `xml:"UserUri"`
	KmsUri       string      `xml:"KmsUri"`
	KmsId        string      `xml:"KmsId,omitempty"`
	Time         time.Time   `xml:"Time"`
	ClientReqUrl string      `xml:"ClientReqUrl,omitempty"`
	Message      *KMSMessage `xml:"KmsMessage,omitempty"`
	KmsError     *ErrorType  `xml:"KmsError,omitempty"`
	TrkID        string      `xml:"urn:3gpp:ns:mcsecKMSInterface:extensions:1.0 TrK-ID,omitempty"`
	SignatureID  string      `xml:"urn:3gpp:ns:mcsecKMSInterface:extensions:1.0 Signature-ID,omitempty"`
}

// SignedKmsResponse wraps a KmsResponse with an optional XML
// signature per TS 33.180 D.3.1 (SignedKmsResponseType).
type SignedKmsResponse struct {
	XMLName   xml.Name    `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 SignedKmsResponse"`
	ID        string      `xml:"Id,attr,omitempty"`
	Response  KmsResponse `xml:"KmsResponse"`
	Signature *Signature  `xml:",omitempty"`
}

// KMSMessage is the KMSMessage choice type (D.3.1): exactly one of
// Init / KeyProv / CertCache is set for a valid response.
type KMSMessage struct {
	XMLName   xml.Name      `xml:"KmsMessage"`
	Init      *KmsInit      `xml:",omitempty"`
	KeyProv   *KmsKeyProv   `xml:",omitempty"`
	CertCache *KmsCertCache `xml:",omitempty"`
}

// Validate enforces the choice invariant (exactly one field set).
func (m KMSMessage) Validate() error {
	n := 0
	if m.Init != nil {
		n++
	}
	if m.KeyProv != nil {
		n++
	}
	if m.CertCache != nil {
		n++
	}
	if n != 1 {
		return fmt.Errorf("kmsmsg: KMSMessage has %d choices set, want exactly 1", n)
	}
	return nil
}

// KmsInit is the response body for a KMS Initialize request
// (TS 33.180 D.3.1, schema KmsInitType / KmsInitTkIkType). Exactly one
// of Certificate or SignedCertificate is present; NewTransportKey and
// NewIntegrityKey are populated when the KmsInitTkIkType extension is
// used to deliver a fresh TrK / InK to the client.
type KmsInit struct {
	XMLName           xml.Name              `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 KmsInit"`
	ID                string                `xml:"Id,attr,omitempty"`
	Version           string                `xml:"Version,attr"`
	XsiType           string                `xml:"http://www.w3.org/2001/XMLSchema-instance type,attr,omitempty"`
	Certificate       *KmsCertificate       `xml:",omitempty"`
	SignedCertificate *SignedKmsCertificate `xml:",omitempty"`
	NewTransportKey   []EncKeyContent       `xml:"NewTransportKey,omitempty"`
	NewIntegrityKey   []EncKeyContent       `xml:"NewIntegrityKey,omitempty"`
}

// KmsKeyProv is the response body for a KMS KeyProvision request
// (TS 33.180 D.3.1, schema KmsKeyProvType / KmsKeyProvTkIkType).
type KmsKeyProv struct {
	XMLName         xml.Name        `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 KmsKeyProv"`
	ID              string          `xml:"Id,attr,omitempty"`
	Version         string          `xml:"Version,attr"`
	XsiType         string          `xml:"http://www.w3.org/2001/XMLSchema-instance type,attr,omitempty"`
	KeySets         []KmsKeySet     `xml:"KmsKeySet"`
	NewTransportKey []EncKeyContent `xml:"NewTransportKey,omitempty"`
	NewIntegrityKey []EncKeyContent `xml:"NewIntegrityKey,omitempty"`
}

// KmsCertCache is the response body for a KMS CertCache or KMS Cert
// request (TS 33.180 D.3.1, schema KmsCertCacheType). Contains
// external KMS certificates — signed or unsigned.
type KmsCertCache struct {
	XMLName            xml.Name               `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 KmsCertCache"`
	ID                 string                 `xml:"Id,attr,omitempty"`
	Version            string                 `xml:"Version,attr"`
	CacheNum           int                    `xml:"CacheNum,attr,omitempty"`
	SignedCertificates []SignedKmsCertificate `xml:"SignedKmsCertificate,omitempty"`
	Certificates       []KmsCertificate       `xml:"KmsCertificate,omitempty"`
}

// NewKmsResponse constructs a KmsResponse with the mandatory Version
// attribute set and Time stamped to now (UTC).
func NewKmsResponse(userUri, kmsUri string) KmsResponse {
	return KmsResponse{
		Version: VersionKmsResponse,
		UserUri: userUri,
		KmsUri:  kmsUri,
		Time:    time.Now().UTC(),
	}
}
