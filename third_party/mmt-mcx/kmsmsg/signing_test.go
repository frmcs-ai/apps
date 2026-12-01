// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"
)

func TestSignRequest_RoundTrip(t *testing.T) {
	req := KmsRequest{
		Version:      VersionKmsRequest,
		UserUri:      "example.user@example.org",
		KmsUri:       "kms.example.org",
		Time:         time.Date(2026, 4, 21, 10, 0, 0, 0, time.UTC),
		ClientReqUrl: "https://kms.example.org/keymanagement/identity/v1/init",
	}
	key := []byte("shared-integrity-key-v1")

	sr, err := SignRequest(req, "ink.12.user@example.org", key)
	if err != nil {
		t.Fatal(err)
	}
	if sr.Signature == nil {
		t.Fatal("no Signature attached")
	}

	// Marshal and unmarshal the SignedKmsRequest.
	out, err := xml.Marshal(sr)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `Algorithm="http://www.w3.org/2001/04/xmldsig-more#hmac-sha256"`) {
		t.Fatalf("HMAC algorithm not in output: %s", out)
	}

	var back SignedKmsRequest
	if err := xml.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if err := VerifyRequest(back, key); err != nil {
		t.Fatalf("verify: %v", err)
	}

	// Wrong key must fail.
	if err := VerifyRequest(back, []byte("wrong-key")); err == nil {
		t.Fatal("expected wrong-key verification to fail")
	}
}

func TestSignResponse_RoundTrip(t *testing.T) {
	resp := NewKmsResponse("example.user@example.org", "kms.example.org")
	resp.ClientReqUrl = "https://kms.example.org/keymanagement/identity/v1/init"
	resp.Message = &KMSMessage{
		Init: &KmsInit{
			Version: VersionKmsInit,
			Certificate: &KmsCertificate{
				Version:       VersionKmsCert11,
				Role:          RoleRoot,
				KmsUri:        "kms.example.org",
				UserIdFormat:  "2",
				UserKeyPeriod: 2592000,
				UserKeyOffset: 0,
				PubEncKey:     "029A2F",
				PubAuthKey:    "029A2F",
				ParameterSet:  1,
			},
		},
	}
	key := []byte("integrity-key-42")

	sr, err := SignResponse(resp, "ink.42@example.org", key)
	if err != nil {
		t.Fatal(err)
	}
	out, err := xml.Marshal(sr)
	if err != nil {
		t.Fatal(err)
	}
	var back SignedKmsResponse
	if err := xml.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if err := VerifyResponse(back, key); err != nil {
		t.Fatalf("verify: %v", err)
	}
}
