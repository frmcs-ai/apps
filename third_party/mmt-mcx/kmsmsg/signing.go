// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"fmt"

	"github.com/makemytechnology/mmt-mcx/xmldsig"
)

// SignRequest attaches an HMAC-SHA256 <ds:Signature> to req using key
// and keyName (typically the InK-ID of the shared Integrity Key per
// TS 33.180 D.2.2). Returns a SignedKmsRequest ready to marshal.
//
// The signed payload is the canonical form of req's KmsRequest
// element; the Signature-ID element in the extension namespace is
// also populated with keyName for symmetry with the schema.
func SignRequest(req KmsRequest, keyName string, key []byte) (SignedKmsRequest, error) {
	req.SignatureID = keyName
	payload, err := xmldsig.CanonicalElement(req)
	if err != nil {
		return SignedKmsRequest{}, fmt.Errorf("kmsmsg: canonicalise request: %w", err)
	}
	sig, err := xmldsig.SignHMAC(payload, xmldsig.ReferenceDefault, keyName, key)
	if err != nil {
		return SignedKmsRequest{}, err
	}
	return SignedKmsRequest{Request: req, Signature: &sig}, nil
}

// VerifyRequest validates the HMAC-SHA256 signature on sr against
// the supplied key. keyLookup, if non-nil, is used to fetch the key
// by the Signature's KeyName — that lets the verifier maintain a
// keyring rather than pass the single key in.
func VerifyRequest(sr SignedKmsRequest, key []byte) error {
	if sr.Signature == nil {
		return fmt.Errorf("kmsmsg: SignedKmsRequest has no Signature")
	}
	payload, err := xmldsig.CanonicalElement(sr.Request)
	if err != nil {
		return err
	}
	return xmldsig.VerifyHMAC(*sr.Signature, payload, key)
}

// SignResponse attaches an HMAC-SHA256 <ds:Signature> to resp. See
// SignRequest for the parameter meanings.
func SignResponse(resp KmsResponse, keyName string, key []byte) (SignedKmsResponse, error) {
	resp.SignatureID = keyName
	payload, err := xmldsig.CanonicalElement(resp)
	if err != nil {
		return SignedKmsResponse{}, fmt.Errorf("kmsmsg: canonicalise response: %w", err)
	}
	sig, err := xmldsig.SignHMAC(payload, xmldsig.ReferenceDefault, keyName, key)
	if err != nil {
		return SignedKmsResponse{}, err
	}
	return SignedKmsResponse{Response: resp, Signature: &sig}, nil
}

// VerifyResponse validates the HMAC-SHA256 signature on sr.
func VerifyResponse(sr SignedKmsResponse, key []byte) error {
	if sr.Signature == nil {
		return fmt.Errorf("kmsmsg: SignedKmsResponse has no Signature")
	}
	payload, err := xmldsig.CanonicalElement(sr.Response)
	if err != nil {
		return err
	}
	return xmldsig.VerifyHMAC(*sr.Signature, payload, key)
}

// Ensure we still reference encoding/xml for build-time validation
// that the struct tags compile.
var _ = xml.Marshal
