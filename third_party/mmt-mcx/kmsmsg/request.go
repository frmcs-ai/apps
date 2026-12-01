// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"time"
)

// KmsRequest is the body of a KMS provisioning request — TS 33.180
// D.2.2 Table D.2.2-1.
type KmsRequest struct {
	XMLName      xml.Name   `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 KmsRequest"`
	ID           string     `xml:"Id,attr,omitempty"`
	Version      string     `xml:"Version,attr"`
	UserUri      string     `xml:"UserUri"`
	KmsUri       string     `xml:"KmsUri"`
	Time         time.Time  `xml:"Time"`
	ClientId     string     `xml:"ClientId,omitempty"`
	DeviceId     string     `xml:"DeviceId,omitempty"`
	ClientReqUrl string     `xml:"ClientReqUrl"`
	// KrrList: zero or more KMS Redirect Responses (only used when
	// POSTing to the /redirect subdirectory per D.2.8). Raw XML is
	// preserved — KRR parsing is out of this package's scope.
	KrrList     *RawXML     `xml:"KrrList,omitempty"`
	ClientError *ErrorType  `xml:"ClientError,omitempty"`
	TrkID       string      `xml:"urn:3gpp:ns:mcsecKMSInterface:extensions:1.0 TrK-ID,omitempty"`
	SignatureID string      `xml:"urn:3gpp:ns:mcsecKMSInterface:extensions:1.0 Signature-ID,omitempty"`
}

// SignedKmsRequest wraps a KmsRequest with an optional XML signature
// per TS 33.180 D.2.2 (SignedKmsRequestType in the schema).
type SignedKmsRequest struct {
	XMLName   xml.Name   `xml:"urn:3gpp:ns:mcsecKMSInterface:1.0 SignedKmsRequest"`
	ID        string     `xml:"Id,attr,omitempty"`
	Request   KmsRequest `xml:"KmsRequest"`
	Signature *Signature `xml:",omitempty"`
}

// NewKmsRequest constructs a KmsRequest with the mandatory Version
// attribute and the current time.
func NewKmsRequest(userUri, kmsUri, clientReqUrl string) KmsRequest {
	return KmsRequest{
		Version:      VersionKmsRequest,
		UserUri:      userUri,
		KmsUri:       kmsUri,
		Time:         time.Now().UTC(),
		ClientReqUrl: clientReqUrl,
	}
}
