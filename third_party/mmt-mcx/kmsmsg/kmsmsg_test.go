// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/xmlenc"
)

func TestKmsRequest_Roundtrip(t *testing.T) {
	in := KmsRequest{
		Version:      VersionKmsRequest,
		UserUri:      "example.user@example.org",
		KmsUri:       "kms.example.org",
		Time:         time.Date(2026, 4, 21, 10, 5, 52, 0, time.UTC),
		ClientId:     "client-1",
		ClientReqUrl: "https://kms.example.org/keymanagement/identity/v1/init",
	}
	b, err := xml.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	// Namespace is attached to the root element.
	if !strings.Contains(string(b), `xmlns="urn:3gpp:ns:mcsecKMSInterface:1.0"`) {
		t.Fatalf("namespace missing: %s", b)
	}
	if !strings.Contains(string(b), `Version="1.1.0"`) {
		t.Fatalf("version attr: %s", b)
	}

	var out KmsRequest
	if err := xml.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.UserUri != in.UserUri || out.KmsUri != in.KmsUri || !out.Time.Equal(in.Time) {
		t.Fatalf("roundtrip mismatch\n got  %+v\n want %+v", out, in)
	}
}

func TestKmsResponse_KmsInit(t *testing.T) {
	validFrom := time.Date(2000, 1, 26, 0, 0, 0, 0, time.UTC)
	validTo := time.Date(2025, 1, 26, 23, 59, 59, 0, time.UTC)
	resp := KmsResponse{
		Version:      VersionKmsResponse,
		UserUri:      "example.user@example.org",
		KmsUri:       "kms.example.org",
		KmsId:        "KMSProvider12345",
		Time:         time.Date(2026, 4, 21, 10, 5, 52, 0, time.UTC),
		ClientReqUrl: "http://kms.example.org/keymanagement/identity/v1/init",
		Message: &KMSMessage{
			Init: &KmsInit{
				Version: VersionKmsInit,
				Certificate: &KmsCertificate{
					Version:       VersionKmsCert11,
					Role:          RoleRoot,
					CertUri:       "cert1.kms.example.org",
					KmsUri:        "kms.example.org",
					Issuer:        "www.example.org",
					ValidFrom:     &validFrom,
					ValidTo:       &validTo,
					Revoked:       BoolPtr(false),
					UserIdFormat:  "2",
					UserKeyPeriod: 2592000,
					UserKeyOffset: 0,
					PubEncKey:     "029A2F",
					PubAuthKey:    "029A2F",
					ParameterSet:  1,
					KmsDomainList: &KmsDomainList{Domain: []string{"sec1.example.org", "sec2.example.org"}},
				},
			},
		},
	}

	if err := resp.Message.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := xml.MarshalIndent(resp, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)

	mustContain(t, s, `<KmsResponse`)
	mustContain(t, s, `Version="1.0.0"`)
	mustContain(t, s, `<KmsCertificate`)
	mustContain(t, s, `Role="Root"`)
	mustContain(t, s, `<UserIdFormat>2</UserIdFormat>`)
	mustContain(t, s, `<KmsDomain>sec1.example.org</KmsDomain>`)

	// Roundtrip.
	var parsed KmsResponse
	if err := xml.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Message == nil || parsed.Message.Init == nil || parsed.Message.Init.Certificate == nil {
		t.Fatalf("missing Init.Certificate after roundtrip: %+v", parsed)
	}
	gotCert := parsed.Message.Init.Certificate
	if gotCert.Role != RoleRoot || gotCert.KmsUri != "kms.example.org" || gotCert.PubEncKey != "029A2F" {
		t.Fatalf("cert roundtrip: %+v", gotCert)
	}
	if gotCert.KmsDomainList == nil || len(gotCert.KmsDomainList.Domain) != 2 {
		t.Fatalf("KmsDomainList: %+v", gotCert.KmsDomainList)
	}
}

func TestKMSMessage_ChoiceInvariant(t *testing.T) {
	cases := []struct {
		name string
		m    KMSMessage
		ok   bool
	}{
		{"init only", KMSMessage{Init: &KmsInit{}}, true},
		{"keyprov only", KMSMessage{KeyProv: &KmsKeyProv{}}, true},
		{"certcache only", KMSMessage{CertCache: &KmsCertCache{}}, true},
		{"none", KMSMessage{}, false},
		{"two", KMSMessage{Init: &KmsInit{}, KeyProv: &KmsKeyProv{}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.m.Validate()
			if tc.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestKmsKeySet_EncryptedKeyRoundtrip(t *testing.T) {
	// Build a KeySet whose UserDecryptKey carries an xmlenc.EncryptedKey.
	kek := make([]byte, 32)
	for i := range kek {
		kek[i] = byte(i)
	}
	plaintext := []byte("0123456789abcdef") // 16-byte "SAKKE receiver secret"
	ek, err := xmlenc.WrapEncryptedKey(plaintext, kek, "tk.12.user@example.org", "uk.42.user@example.org")
	if err != nil {
		t.Fatal(err)
	}

	keySet := KmsKeySet{
		Version:     VersionKmsKeySet,
		KmsUri:      "kms.example.org",
		UserUri:     "example.user@example.org",
		UserID:      "ABCDEF0123456789",
		KeyPeriodNo: 1514,
		UserDecryptKey: &EncKeyContent{
			XsiType:      "EncKeyContentType",
			EncryptedKey: &ek,
		},
	}
	b, err := xml.Marshal(keySet)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	mustContain(t, s, `<UserDecryptKey`)
	mustContain(t, s, `Algorithm="http://www.w3.org/2001/04/xmlenc#kw-aes256"`)
	mustContain(t, s, `<CarriedKeyName>uk.42.user@example.org</CarriedKeyName>`)

	var back KmsKeySet
	if err := xml.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.UserDecryptKey == nil || back.UserDecryptKey.EncryptedKey == nil {
		t.Fatal("UserDecryptKey/EncryptedKey lost on roundtrip")
	}
	recovered, err := back.UserDecryptKey.EncryptedKey.Unwrap(kek)
	if err != nil {
		t.Fatal(err)
	}
	if string(recovered) != string(plaintext) {
		t.Fatalf("unwrap mismatch: got %q want %q", recovered, plaintext)
	}
}

func TestNewKmsRequest_SetsVersionAndTime(t *testing.T) {
	before := time.Now().UTC().Add(-time.Second)
	req := NewKmsRequest("user@ex.org", "kms.ex.org", "https://kms.ex.org/init")
	after := time.Now().UTC().Add(time.Second)
	if req.Version != VersionKmsRequest {
		t.Fatalf("version: %q", req.Version)
	}
	if req.Time.Before(before) || req.Time.After(after) {
		t.Fatalf("time out of window: %v", req.Time)
	}
}

func mustContain(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Fatalf("substring not found: %q\nin:\n%s", needle, haystack)
	}
}
