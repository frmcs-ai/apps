// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"
)

func TestKmsRedirectResponse_Roundtrip(t *testing.T) {
	krr := KmsRedirectResponse{
		krrBody: krrBody{
			Version:         VersionKmsRedirectResponse,
			ID:              "0123456789abcdef",
			Time:            time.Date(2026, 1, 26, 11, 15, 43, 0, time.UTC),
			KRRCreatorUri:   "example:processor.2@example.org",
			InitiatorUri:    "example:initiator@example.org",
			InitiatorKmsUri: "kms.init.example.org",
			ReceiverUri:     "example:receiver@example.org",
			ReceiverKmsUri:  "kms.reject.example.org",
			InitiatorKmsList: KmsUriList{},
			ReceiverKmsList: KmsUriList{
				KmsUri: []string{"kms.option1.example.org"},
			},
		},
	}

	b, err := xml.Marshal(krr)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `xmlns="urn:3gpp:ns:mcsecKMSKRR:1.0"`) {
		t.Fatalf("namespace missing: %s", s)
	}
	if !strings.Contains(s, `Version="1.0.0"`) {
		t.Fatalf("version attr missing: %s", s)
	}
	if !strings.Contains(s, `<KmsUri>kms.option1.example.org</KmsUri>`) {
		t.Fatalf("KmsUri not emitted: %s", s)
	}

	var back KmsRedirectResponse
	if err := xml.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.KRRCreatorUri != krr.KRRCreatorUri || back.ReceiverKmsUri != krr.ReceiverKmsUri {
		t.Fatalf("roundtrip mismatch\n got  %+v\n want %+v", back, krr)
	}
	if len(back.ReceiverKmsList.KmsUri) != 1 || back.ReceiverKmsList.KmsUri[0] != "kms.option1.example.org" {
		t.Fatalf("receiver list: %+v", back.ReceiverKmsList)
	}
}

func TestNewKmsRedirectResponse(t *testing.T) {
	before := time.Now().UTC().Add(-time.Second)
	krr := NewKmsRedirectResponse("processor@example.org")
	after := time.Now().UTC().Add(time.Second)
	if krr.Version != VersionKmsRedirectResponse {
		t.Fatalf("version: %q", krr.Version)
	}
	if krr.Time.Before(before) || krr.Time.After(after) {
		t.Fatalf("time out of window: %v", krr.Time)
	}
	if krr.KRRCreatorUri != "processor@example.org" {
		t.Fatalf("creator: %q", krr.KRRCreatorUri)
	}
}
