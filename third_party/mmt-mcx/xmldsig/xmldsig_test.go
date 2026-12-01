// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmldsig

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/xml"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestHMACSignVerify_Roundtrip(t *testing.T) {
	payload := []byte(`<KmsRequest Version="1.1.0"><UserUri>example.user@example.org</UserUri></KmsRequest>`)
	key := []byte("shared-integrity-key-32-bytes-ok")
	sig, err := SignHMAC(payload, ReferenceDefault, "ink.12.user@example.org", key)
	if err != nil {
		t.Fatal(err)
	}
	if sig.SignatureValue == "" {
		t.Fatal("empty signature value")
	}
	if err := VerifyHMAC(sig, payload, key); err != nil {
		t.Fatalf("verify: %v", err)
	}
}

func TestHMACVerify_WrongKey(t *testing.T) {
	payload := []byte(`<X/>`)
	sig, err := SignHMAC(payload, ReferenceDefault, "k1", []byte("secret-key-001"))
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyHMAC(sig, payload, []byte("secret-key-002")); err == nil {
		t.Fatal("expected verification to fail with wrong key")
	}
}

func TestHMACVerify_TamperedPayload(t *testing.T) {
	payload := []byte(`<X>a</X>`)
	sig, err := SignHMAC(payload, ReferenceDefault, "k", []byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyHMAC(sig, []byte(`<X>b</X>`), []byte("k")); err == nil {
		t.Fatal("expected verification to fail on tampered payload")
	}
}

func TestHMACSign_MarshalsValidXML(t *testing.T) {
	sig, err := SignHMAC([]byte(`<X/>`), ReferenceDefault, "key-one", []byte("kk"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := xml.Marshal(sig)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `xmlns="http://www.w3.org/2000/09/xmldsig#"`) {
		t.Fatalf("missing xmlns on Signature: %s", s)
	}
	if !strings.Contains(s, `Algorithm="http://www.w3.org/2001/04/xmldsig-more#hmac-sha256"`) {
		t.Fatalf("missing HMAC alg: %s", s)
	}
	if !strings.Contains(s, `<HMACOutputLength>256</HMACOutputLength>`) {
		t.Fatalf("missing HMACOutputLength: %s", s)
	}
	if !strings.Contains(s, `<KeyName>key-one</KeyName>`) {
		t.Fatalf("missing KeyName: %s", s)
	}

	// Round-trip back through Unmarshal and re-verify.
	var back Signature
	if err := xml.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if err := VerifyHMAC(back, []byte(`<X/>`), []byte("kk")); err != nil {
		t.Fatalf("verify after roundtrip: %v", err)
	}
}

func TestECDSASignVerify_Roundtrip(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := selfSigned(t, priv)

	payload := []byte(`<KmsRedirectResponse Version="1.0.0"/>`)
	sig, err := SignECDSA(payload, ReferenceDefault, priv, cert)
	if err != nil {
		t.Fatal(err)
	}
	if sig.KeyInfo == nil || sig.KeyInfo.X509Data == nil {
		t.Fatal("missing X509Data in ECDSA signature")
	}

	// Verify using the certificate embedded in the signature.
	if err := VerifyECDSA(sig, payload, nil); err != nil {
		t.Fatalf("verify embedded: %v", err)
	}
	// Verify using an explicit cert.
	if err := VerifyECDSA(sig, payload, cert); err != nil {
		t.Fatalf("verify explicit: %v", err)
	}
}

func TestECDSAVerify_Tampered(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	cert := selfSigned(t, priv)
	payload := []byte(`<X/>`)
	sig, _ := SignECDSA(payload, ReferenceDefault, priv, cert)
	if err := VerifyECDSA(sig, []byte(`<Y/>`), cert); err == nil {
		t.Fatal("expected verification to fail on tampered payload")
	}
}

func TestCanonicalElement_Deterministic(t *testing.T) {
	// Marshalling the same struct twice should yield identical bytes.
	type Sample struct {
		XMLName xml.Name `xml:"urn:test Sample"`
		Attr1   string   `xml:"a,attr"`
		Attr2   string   `xml:"b,attr"`
		Child   string   `xml:"child"`
	}
	v := Sample{Attr1: "one", Attr2: "two", Child: "payload"}
	a, err := CanonicalElement(v)
	if err != nil {
		t.Fatal(err)
	}
	b, err := CanonicalElement(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Fatalf("non-deterministic:\n%s\n%s", a, b)
	}
}

func selfSigned(t *testing.T, priv *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}
