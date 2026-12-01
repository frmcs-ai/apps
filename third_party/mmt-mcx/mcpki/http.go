// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpki

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"
)

// Authenticator establishes who is making an HTTP request. Enrolment
// is authenticated with one of the TS 33.180 §6.1.1 mechanisms — a
// client certificate on the TLS connection, or a pre-shared secret —
// before the CSR is looked at.
type Authenticator interface {
	Authenticate(r *http.Request) (requester string, err error)
}

// BearerSecrets authenticates "Authorization: Bearer <secret>" against
// a table of enrolment secrets keyed by the identity they belong to
// (TS 33.180 §6.1.1 "mutual authentication based on pre-shared key",
// applied at the HTTP layer). Secrets are compared in constant time.
type BearerSecrets map[string]string // identity → secret

// Authenticate implements Authenticator.
func (b BearerSecrets) Authenticate(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(h, prefix) {
		return "", errors.New("no bearer credential")
	}
	presented := strings.TrimSpace(h[len(prefix):])
	for identity, secret := range b {
		if len(secret) == len(presented) && constantTimeEqual(secret, presented) {
			return identity, nil
		}
	}
	return "", errors.New("credential not recognised")
}

func constantTimeEqual(a, b string) bool {
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// TLSClientCert authenticates a request by the verified client
// certificate of its TLS connection (FFFIS §6.3.2/§6.6.1 style mutual
// authentication); the requester is the certificate's CN. The server
// must have been configured to require and verify client certificates.
type TLSClientCert struct{}

// Authenticate implements Authenticator.
func (TLSClientCert) Authenticate(r *http.Request) (string, error) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		return "", errors.New("no verified client certificate on the connection")
	}
	cn := r.TLS.VerifiedChains[0][0].Subject.CommonName
	if cn == "" {
		return "", errors.New("client certificate has no CN")
	}
	return cn, nil
}

// Handler exposes the CA over HTTP:
//
//	GET  /ca.pem              the CA certificate
//	POST /enroll              PKCS#10 (application/pkcs10 DER or PEM) → issued certificate PEM;
//	                          ?profile=client|server|client+server, ?validity=<Go duration>;
//	                          authenticated by enrol
//	GET  /crl.der | /crl.pem  the current CRL (TS 33.310 §6.1a)
//	POST /ocsp, GET /ocsp/<b64> OCSP over HTTP (RFC 6960 Appendix A)
//	POST /revoke              {"serial": "<decimal>", "reason": <CRLReason>}; authenticated by admin
//	GET  /issued              the issuance record; authenticated by admin
//
// There is no endpoint that returns a private key.
func (ca *CA) Handler(enrol, admin Authenticator) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ca.pem", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		_, _ = w.Write(ca.CertPEM())
	})
	mux.HandleFunc("/enroll", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		requester, err := enrol.Authenticate(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="mcpki"`)
			http.Error(w, "enrolment not authenticated: "+err.Error(), http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		der := body
		if block, _ := pem.Decode(body); block != nil {
			if block.Type != "CERTIFICATE REQUEST" && block.Type != "NEW CERTIFICATE REQUEST" {
				http.Error(w, "PEM block is not a CERTIFICATE REQUEST", http.StatusBadRequest)
				return
			}
			der = block.Bytes
		}
		profile := Profile(r.URL.Query().Get("profile"))
		if profile == "" {
			http.Error(w, "profile query parameter is required (client|server|client+server)", http.StatusBadRequest)
			return
		}
		validity, err := time.ParseDuration(r.URL.Query().Get("validity"))
		if err != nil {
			http.Error(w, "validity query parameter is required (Go duration)", http.StatusBadRequest)
			return
		}
		cert, err := ca.Enroll(r.Context(), requester, der, profile, validity)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "refused") {
				status = http.StatusForbidden
			}
			http.Error(w, err.Error(), status)
			return
		}
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))
		_, _ = w.Write(ca.CertPEM())
	})
	mux.HandleFunc("/crl.der", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pkix-crl")
		_, _ = w.Write(ca.CRL())
	})
	mux.HandleFunc("/crl.pem", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-pem-file")
		_, _ = w.Write(pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: ca.CRL()}))
	})
	mux.HandleFunc("/ocsp", func(w http.ResponseWriter, r *http.Request) {
		var req []byte
		switch r.Method {
		case http.MethodPost:
			b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			req = b
		default:
			http.Error(w, "POST an application/ocsp-request or GET /ocsp/<base64> (RFC 6960 A.1)", http.StatusMethodNotAllowed)
			return
		}
		ca.serveOCSP(w, r, req)
	})
	mux.HandleFunc("/ocsp/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.URL.Path, "/ocsp/"))
		if err != nil {
			http.Error(w, "path is not base64 (RFC 6960 A.1)", http.StatusBadRequest)
			return
		}
		ca.serveOCSP(w, r, b)
	})
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		requester, err := admin.Authenticate(r)
		if err != nil {
			http.Error(w, "revocation not authenticated: "+err.Error(), http.StatusUnauthorized)
			return
		}
		var body struct {
			Serial string `json:"serial"`
			Reason int    `json:"reason"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		serial, ok := new(big.Int).SetString(body.Serial, 10)
		if !ok {
			http.Error(w, "serial must be a decimal integer", http.StatusBadRequest)
			return
		}
		if err := ca.Revoke(r.Context(), requester, serial, body.Reason); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/issued", func(w http.ResponseWriter, r *http.Request) {
		if _, err := admin.Authenticate(r); err != nil {
			http.Error(w, "not authenticated: "+err.Error(), http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ca.Issued())
	})
	return mux
}

func (ca *CA) serveOCSP(w http.ResponseWriter, r *http.Request, req []byte) {
	resp, err := ca.OCSPResponse(r.Context(), req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/ocsp-response")
	_, _ = w.Write(resp)
}

// publicKeyBits extracts the subjectPublicKey BIT STRING contents from
// a DER SubjectPublicKeyInfo (RFC 6960 §4.1.1 issuerKeyHash input).
func publicKeyBits(spkiDER []byte) ([]byte, error) {
	var info struct {
		Algorithm pkix.AlgorithmIdentifier
		PublicKey asn1.BitString
	}
	if _, err := asn1.Unmarshal(spkiDER, &info); err != nil {
		return nil, fmt.Errorf("mcpki: SubjectPublicKeyInfo: %w", err)
	}
	return info.PublicKey.Bytes, nil
}

// CNMustEqualRequester is the simplest sound policy: the authenticated
// requester may enrol only the identity it authenticated as, and a
// server profile only when every DNS-ID equals that identity.
func CNMustEqualRequester(requester string, csr *x509.CertificateRequest, profile Profile) error {
	if csr.Subject.CommonName != requester {
		return fmt.Errorf("requester %q may not enrol CN %q", requester, csr.Subject.CommonName)
	}
	if profile == ProfileServer || profile == ProfileClientServer {
		for _, d := range csr.DNSNames {
			if d != requester {
				return fmt.Errorf("requester %q may not claim DNS-ID %q", requester, d)
			}
		}
	}
	return nil
}
