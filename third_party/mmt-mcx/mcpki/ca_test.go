// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpki

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/keycustody"
	"golang.org/x/crypto/ocsp"
)

var testNow = time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)

func testConfig(t *testing.T, dir string) Config {
	t.Helper()
	sealer, err := keycustody.NewAESGCMSealer("test", bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return Config{
		StateDir: dir, Sealer: sealer,
		Subject:              pkix.Name{Organization: []string{"MMT Studio"}, CommonName: "frmcs-test-ca"},
		CAValidity:           5 * 365 * 24 * time.Hour,
		CRLDistributionPoint: "http://pki.frmcs.example.com/crl.der",
		OCSPResponder:        "http://pki.frmcs.example.com/ocsp",
		MaxLeafValidity:      30 * 24 * time.Hour,
		CRLValidity:          24 * time.Hour,
		Policy:               PolicyFunc(CNMustEqualRequester),
		Now:                  func() time.Time { return testNow },
	}
}

func csrFor(t *testing.T, cn string, dns []string, key crypto.Signer) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: cn, Organization: []string{"Railway"}}, DNSNames: dns,
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func p256(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// TestCA_CreateReopenAndProfiles — a CA persists across Open, its root
// matches TS 33.310 §6.1.4a, and an issued client certificate matches
// §6.1.3a and chains to the root.
func TestCA_CreateReopenAndProfiles(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	if _, err := Open(ctx, testConfig(t, dir), false); err == nil {
		t.Fatal("opening an empty directory without create must fail")
	}
	ca, err := Open(ctx, testConfig(t, dir), true)
	if err != nil {
		t.Fatal(err)
	}
	root := ca.Certificate()
	if !root.IsCA || !root.BasicConstraintsValid || root.MaxPathLen != 0 || !root.MaxPathLenZero {
		t.Fatal("CA basicConstraints must be CA=true pathLen 0 (TS 33.310 §6.1.4a)")
	}
	if root.KeyUsage&x509.KeyUsageCertSign == 0 || root.KeyUsage&x509.KeyUsageCRLSign == 0 {
		t.Fatal("CA keyUsage must assert keyCertSign and cRLSign (§6.1.4a)")
	}
	if root.SignatureAlgorithm != x509.ECDSAWithSHA256 || len(root.SubjectKeyId) != 20 {
		t.Fatalf("root sig %v / SKI %d", root.SignatureAlgorithm, len(root.SubjectKeyId))
	}

	key := p256(t)
	leaf, err := ca.Enroll(ctx, "cab-radio-0042.frmcs.example.com", csrFor(t, "cab-radio-0042.frmcs.example.com", nil, key), ProfileClient, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if leaf.KeyUsage != x509.KeyUsageDigitalSignature || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Fatal("client leaf must carry critical digitalSignature and id-kp-clientAuth (§6.1.3a)")
	}
	if len(leaf.CRLDistributionPoints) != 1 || leaf.CRLDistributionPoints[0] != "http://pki.frmcs.example.com/crl.der" {
		t.Fatal("leaf must carry the CRL distribution point (§6.1.3a)")
	}
	if len(leaf.OCSPServer) != 1 || !bytes.Equal(leaf.AuthorityKeyId, root.SubjectKeyId) || len(leaf.SubjectKeyId) != 20 {
		t.Fatal("leaf must carry AIA OCSP, AKI = root SKI, SKI method (1)")
	}
	if !leaf.NotAfter.Equal(testNow.Add(7 * 24 * time.Hour)) {
		t.Fatalf("leaf notAfter = %v", leaf.NotAfter)
	}
	pool := x509.NewCertPool()
	pool.AddCert(root)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: testNow.Add(time.Hour), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatalf("leaf does not chain to the root: %v", err)
	}

	// Reopen: same root, serial continues, record intact.
	ca2, err := Open(ctx, testConfig(t, dir), false)
	if err != nil {
		t.Fatal(err)
	}
	if !ca2.Certificate().Equal(root) || len(ca2.Issued()) != 1 || ca2.Issued()[0].Serial != leaf.SerialNumber.String() {
		t.Fatal("reopened CA lost its root or issuance record")
	}
	leaf2, err := ca2.Enroll(ctx, "srv.frmcs.example.com", csrFor(t, "srv.frmcs.example.com", []string{"srv.frmcs.example.com"}, p256(t)), ProfileServer, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if leaf2.SerialNumber.Cmp(leaf.SerialNumber) <= 0 {
		t.Fatal("serials must keep increasing across reopen")
	}
}

// TestCA_EnrollRejections — every refusal is explicit; nothing is
// clamped or substituted.
func TestCA_EnrollRejections(t *testing.T) {
	ctx := context.Background()
	ca, err := Open(ctx, testConfig(t, t.TempDir()), true)
	if err != nil {
		t.Fatal(err)
	}
	good := p256(t)
	goodCSR := csrFor(t, "dev.frmcs.example.com", nil, good)
	weakRSA, _ := rsa.GenerateKey(rand.Reader, 1024)
	p224, _ := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	tampered := append([]byte(nil), goodCSR...)
	tampered[len(tampered)-1] ^= 1

	cases := []struct {
		name      string
		requester string
		csr       []byte
		profile   Profile
		validity  time.Duration
		want      string
	}{
		{"no requester", "", goodCSR, ProfileClient, time.Hour, "authenticated requester"},
		{"tampered CSR (PoP)", "dev.frmcs.example.com", tampered, ProfileClient, time.Hour, "possession"},
		{"RSA 1024", "dev.frmcs.example.com", csrFor(t, "dev.frmcs.example.com", nil, weakRSA), ProfileClient, time.Hour, "2048"},
		{"P-224", "dev.frmcs.example.com", csrFor(t, "dev.frmcs.example.com", nil, p224), ProfileClient, time.Hour, "secp256r1"},
		{"empty CN", "dev.frmcs.example.com", csrFor(t, "", nil, good), ProfileClient, time.Hour, "no CN"},
		{"bad profile", "dev.frmcs.example.com", goodCSR, Profile("mail"), time.Hour, "profile"},
		{"server without DNS-ID", "dev.frmcs.example.com", goodCSR, ProfileServer, time.Hour, "DNS-ID"},
		{"validity too long", "dev.frmcs.example.com", goodCSR, ProfileClient, 31 * 24 * time.Hour, "outside"},
		{"zero validity", "dev.frmcs.example.com", goodCSR, ProfileClient, 0, "outside"},
		{"policy: other identity", "someone-else", goodCSR, ProfileClient, time.Hour, "refused"},
	}
	for _, c := range cases {
		if _, err := ca.Enroll(ctx, c.requester, c.csr, c.profile, c.validity); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}
	if len(ca.Issued()) != 0 {
		t.Fatal("refused enrolments must not be recorded as issued")
	}
}

// TestCA_RevocationCRLAndOCSP — revocation is durable, appears in the
// signed v2 CRL with its reason, and the OCSP responder reports
// good/revoked/unknown correctly.
func TestCA_RevocationCRLAndOCSP(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	ca, err := Open(ctx, testConfig(t, dir), true)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := ca.Enroll(ctx, "a.frmcs.example.com", csrFor(t, "a.frmcs.example.com", nil, p256(t)), ProfileClient, time.Hour)
	b, _ := ca.Enroll(ctx, "b.frmcs.example.com", csrFor(t, "b.frmcs.example.com", nil, p256(t)), ProfileClient, time.Hour)

	crl0, err := x509.ParseRevocationList(ca.CRL())
	if err != nil || len(crl0.RevokedCertificateEntries) != 0 {
		t.Fatalf("initial CRL: %v (%d entries)", err, len(crl0.RevokedCertificateEntries))
	}
	if err := ca.Revoke(ctx, "operator", a.SerialNumber, 1); err != nil { // keyCompromise
		t.Fatal(err)
	}
	if err := ca.Revoke(ctx, "operator", a.SerialNumber, 1); err == nil {
		t.Fatal("double revocation must be refused")
	}
	if err := ca.Revoke(ctx, "operator", ca.Certificate().SerialNumber, 1); err == nil {
		t.Fatal("a serial this CA did not issue must be refused")
	}
	crl, err := x509.ParseRevocationList(ca.CRL())
	if err != nil {
		t.Fatal(err)
	}
	if err := crl.CheckSignatureFrom(ca.Certificate()); err != nil {
		t.Fatalf("CRL signature: %v", err)
	}
	if crl.Number.Cmp(crl0.Number) <= 0 || len(crl.RevokedCertificateEntries) != 1 ||
		crl.RevokedCertificateEntries[0].SerialNumber.Cmp(a.SerialNumber) != 0 || crl.RevokedCertificateEntries[0].ReasonCode != 1 {
		t.Fatalf("CRL content: number %v entries %+v", crl.Number, crl.RevokedCertificateEntries)
	}
	if !crl.NextUpdate.Equal(testNow.Add(24 * time.Hour)) {
		t.Fatalf("CRL nextUpdate = %v", crl.NextUpdate)
	}

	// OCSP (RFC 6960): revoked, good, unknown.
	check := func(cert *x509.Certificate, want int) {
		t.Helper()
		req, err := ocsp.CreateRequest(cert, ca.Certificate(), &ocsp.RequestOptions{Hash: crypto.SHA256})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := ca.OCSPResponse(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := ocsp.ParseResponseForCert(raw, cert, ca.Certificate())
		if err != nil {
			t.Fatalf("OCSP response: %v", err)
		}
		if resp.Status != want {
			t.Fatalf("OCSP status for %s = %d, want %d", cert.Subject.CommonName, resp.Status, want)
		}
		if want == ocsp.Revoked && (resp.RevocationReason != 1 || !resp.RevokedAt.Equal(testNow)) {
			t.Fatalf("OCSP revoked details: reason %d at %v", resp.RevocationReason, resp.RevokedAt)
		}
	}
	check(a, ocsp.Revoked)
	check(b, ocsp.Good)
	foreign := *b
	foreign.SerialNumber = big.NewInt(424242)
	req, _ := ocsp.CreateRequest(&foreign, ca.Certificate(), &ocsp.RequestOptions{Hash: crypto.SHA256})
	raw, err := ca.OCSPResponse(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := ocsp.ParseResponse(raw, ca.Certificate()); err != nil || resp.Status != ocsp.Unknown {
		t.Fatalf("unknown serial: %v / %v", err, resp)
	}

	// Revocation survives reopen.
	ca2, err := Open(ctx, testConfig(t, dir), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ca2.IsRevoked(a.SerialNumber); !ok {
		t.Fatal("revocation record lost on reopen")
	}
}

// TestHandler — the HTTP surface authenticates enrolment and revocation,
// returns the certificate chain, and offers no private-key export.
func TestHandler(t *testing.T) {
	ctx := context.Background()
	ca, err := Open(ctx, testConfig(t, t.TempDir()), true)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ca.Handler(BearerSecrets{"cab-radio-1.frmcs.example.com": "s3cret"}, BearerSecrets{"ops": "admin"}))
	defer srv.Close()

	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrFor(t, "cab-radio-1.frmcs.example.com", nil, p256(t))})
	post := func(auth string, q string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/enroll"+q, bytes.NewReader(csrPEM))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if resp := post("", "?profile=client&validity=24h"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated enrolment: %d", resp.StatusCode)
	}
	if resp := post("wrong", "?profile=client&validity=24h"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong secret: %d", resp.StatusCode)
	}
	if resp := post("s3cret", "?profile=client"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing validity must be refused, got %d", resp.StatusCode)
	}
	resp := post("s3cret", "?profile=client&validity=24h")
	if resp.StatusCode != http.StatusCreated {
		body, _ := readAll(resp)
		t.Fatalf("enrol: %d %s", resp.StatusCode, body)
	}
	chain, _ := readAll(resp)
	leafBlock, rest := pem.Decode(chain)
	caBlock, _ := pem.Decode(rest)
	if leafBlock == nil || caBlock == nil {
		t.Fatal("response must carry leaf + CA PEM")
	}
	if strings.Contains(string(chain), "PRIVATE KEY") {
		t.Fatal("no private key may ever leave the CA")
	}
	leaf, _ := x509.ParseCertificate(leafBlock.Bytes)

	// CRL and OCSP endpoints.
	r, _ := http.Get(srv.URL + "/crl.der")
	crlDER, _ := readAll(r)
	if r.Header.Get("Content-Type") != "application/pkix-crl" {
		t.Fatal("CRL content type")
	}
	if _, err := x509.ParseRevocationList(crlDER); err != nil {
		t.Fatal(err)
	}
	ocspReq, _ := ocsp.CreateRequest(leaf, ca.Certificate(), &ocsp.RequestOptions{Hash: crypto.SHA256})
	r, _ = http.Post(srv.URL+"/ocsp", "application/ocsp-request", bytes.NewReader(ocspReq))
	ocspRaw, _ := readAll(r)
	if st, err := ocsp.ParseResponseForCert(ocspRaw, leaf, ca.Certificate()); err != nil || st.Status != ocsp.Good {
		t.Fatalf("OCSP over HTTP: %v", err)
	}

	// Revocation requires the admin credential.
	body, _ := json.Marshal(map[string]any{"serial": leaf.SerialNumber.String(), "reason": 4})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/revoke", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer s3cret")
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("enrolment credential must not revoke: %d", r.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/revoke", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer admin")
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != http.StatusNoContent {
		t.Fatalf("admin revoke: %d", r.StatusCode)
	}
	r, _ = http.Post(srv.URL+"/ocsp", "application/ocsp-request", bytes.NewReader(ocspReq))
	ocspRaw, _ = readAll(r)
	if st, _ := ocsp.ParseResponseForCert(ocspRaw, leaf, ca.Certificate()); st == nil || st.Status != ocsp.Revoked {
		t.Fatal("OCSP must report revoked after /revoke")
	}
	for _, path := range []string{"/issue", "/key", "/ca.key"} {
		if r, _ := http.Get(srv.URL + path); r.StatusCode != http.StatusNotFound {
			t.Fatalf("%s must not exist (no key export), got %d", path, r.StatusCode)
		}
	}
}

func readAll(r *http.Response) ([]byte, error) {
	defer r.Body.Close()
	var buf bytes.Buffer
	_, err := buf.ReadFrom(r.Body)
	return buf.Bytes(), err
}
