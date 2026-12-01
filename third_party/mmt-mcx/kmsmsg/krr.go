// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"time"

	"github.com/makemytechnology/mmt-mcx/xmldsig"
)

// krrBody holds the field set shared by KmsRedirectResponse and
// ReceivedKmsRedirectResponse (TS 33.180 D.4.4 XSD reuses the same
// content model under two element names).
type krrBody struct {
	ID              string     `xml:"Id,attr,omitempty"`
	Version         string     `xml:"Version,attr"`
	Time            time.Time  `xml:"Time"`
	KRRCreatorUri   string     `xml:"KRRCreatorUri"`
	InitiatorUri    string     `xml:"InitiatorUri"`
	InitiatorKmsUri string     `xml:"InitiatorKmsUri"`
	ReceiverUri     string     `xml:"ReceiverUri"`
	ReceiverKmsUri  string     `xml:"ReceiverKmsUri"`
	InitiatorKmsList KmsUriList `xml:"InitiatorKmsList"`
	ReceiverKmsList  KmsUriList `xml:"ReceiverKmsList"`
	Received         *ReceivedKmsRedirectResponse `xml:"ReceivedKmsRedirectResponse,omitempty"`
	Signature        *xmldsig.Signature `xml:",omitempty"`
}

// KmsRedirectResponse is a KRR — the XML MIME body returned in a SIP
// 488 "Not Acceptable Here" to a MIKEY I_MESSAGE when the peer's KMS
// URI is not acceptable (TS 33.180 D.4). The rejecting entity
// proposes alternative KMS URIs via ReceiverKmsList so the MIKEY
// initiator can retry with a compatible KMS.
//
// Lives in namespace urn:3gpp:ns:mcsecKMSKRR:1.0. Signed with
// ECDSA-SHA256 per D.4.2 when authenticity is required.
type KmsRedirectResponse struct {
	XMLName xml.Name `xml:"urn:3gpp:ns:mcsecKMSKRR:1.0 KmsRedirectResponse"`
	krrBody
}

// ReceivedKmsRedirectResponse is an embedded KRR that a processor
// includes when it is rewriting a received KRR into a new one
// (D.4.1). Identical content model to KmsRedirectResponse but with
// a different element name.
type ReceivedKmsRedirectResponse struct {
	XMLName xml.Name `xml:"ReceivedKmsRedirectResponse"`
	krrBody
}

// KmsUriList is the inner element used by InitiatorKmsList and
// ReceiverKmsList. It carries zero or more acceptable KMS URIs.
type KmsUriList struct {
	KmsUri []string `xml:"KmsUri"`
}

// Version string for KmsRedirectResponse per TS 33.180 D.4.
const VersionKmsRedirectResponse = "1.0.0"

// NewKmsRedirectResponse seeds a KRR with the required Version + Time
// fields. Callers populate the identity fields + ReceiverKmsList.
func NewKmsRedirectResponse(creatorURI string) KmsRedirectResponse {
	return KmsRedirectResponse{
		krrBody: krrBody{
			Version:       VersionKmsRedirectResponse,
			Time:          time.Now().UTC(),
			KRRCreatorUri: creatorURI,
		},
	}
}
