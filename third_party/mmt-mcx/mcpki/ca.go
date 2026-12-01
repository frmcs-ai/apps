// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcpki is the certification authority of an MC application
// plane: it issues the TLS client and server certificates the
// application reference points require (UIC FRMCS FFFIS §6.3.2 and
// §6.6.1: mutual authentication with client and server certificates
// over TLS 1.3; TS 33.180 §6.1.1 certificate-based HTTP-1
// authentication), against the certificate profiles of 3GPP TS 33.310
// (§6.1.1 common rules, §6.1.3a TLS entity, §6.1.4a TLS CA, §6.1a CRL,
// §6.1b OCSP) and the X.509 profile of IETF RFC 5280.
//
// The authority never sees a subject's private key: enrolment is a
// PKCS#10 certification request (IETF RFC 2986) whose signature proves
// possession of the key, made by a requester the caller has
// authenticated and that the policy authorises for that identity. The
// CA key lives sealed under a custody boundary, issuance and
// revocation are durable and audited, and revocation is published as a
// v2 CRL and an OCSP responder.
package mcpki

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/keycustody"
)

// Profile selects the extended key usage of an issued certificate
// (TS 33.310 §6.1.3a: id-kp-clientAuth for TLS clients, id-kp-serverAuth
// for TLS servers; an entity that is both carries both).
type Profile string

const (
	ProfileClient       Profile = "client"
	ProfileServer       Profile = "server"
	ProfileClientServer Profile = "client+server"
)

func (p Profile) extKeyUsage() ([]x509.ExtKeyUsage, error) {
	switch p {
	case ProfileClient:
		return []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, nil
	case ProfileServer:
		return []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, nil
	case ProfileClientServer:
		return []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}, nil
	}
	return nil, fmt.Errorf("mcpki: profile %q is not client, server or client+server", string(p))
}

// Spec limits.
const (
	// maxEntityValidity is the "3 years or less" of the TS 33.310
	// §6.1.3c.3 end-entity profile table, applied here as the ceiling
	// any configured leaf validity must respect.
	maxEntityValidity = 3 * 365 * 24 * time.Hour
	// serialOctets bounds the serial number: "not longer than 20
	// octets" (TS 33.310 §6.1.3c.3; RFC 5280 §4.1.2.2).
	serialOctets = 20
	// minRSABits and minRSAExponent are TS 33.310 §6.1.1.
	minRSABits     = 2048
	minRSAExponent = 65537
)

// Policy authorises enrolments: whether requester (the authenticated
// caller) may obtain a certificate for the identity the CSR names, in
// the given profile.
type Policy interface {
	Authorize(requester string, csr *x509.CertificateRequest, profile Profile) error
}

// PolicyFunc adapts a function to Policy.
type PolicyFunc func(requester string, csr *x509.CertificateRequest, profile Profile) error

// Authorize implements Policy.
func (f PolicyFunc) Authorize(r string, c *x509.CertificateRequest, p Profile) error {
	return f(r, c, p)
}

// Config configures a CA. Every field except OCSPResponder and Now is
// required; nothing is defaulted.
type Config struct {
	// StateDir holds the sealed CA key, the CA certificate, the serial
	// and CRL-number counters and the append-only issuance and
	// revocation records.
	StateDir string
	// Sealer protects the CA private key at rest.
	Sealer keycustody.Sealer
	// Subject is the CA's name: O and CN are required (TS 33.310
	// §6.1.1 name format), C is optional.
	Subject pkix.Name
	// CAValidity is the root certificate's lifetime when created.
	CAValidity time.Duration
	// CRLDistributionPoint is the HTTP URI issued certificates carry
	// (TS 33.310 §6.1.3a: mandatory non-critical CRL distribution point).
	CRLDistributionPoint string
	// OCSPResponder, when set, is published as id-ad-ocsp in the
	// authorityInfoAccess extension (TS 33.310 §6.1.3c.3, §6.1b).
	OCSPResponder string
	// MaxLeafValidity bounds the validity an enrolment may request; it
	// must not exceed maxEntityValidity.
	MaxLeafValidity time.Duration
	// CRLValidity is the CRL's nextUpdate − thisUpdate (RFC 5280 §5.1.2.5).
	CRLValidity time.Duration
	Policy      Policy
	Now         func() time.Time
}

func (c *Config) validate() error {
	if c.StateDir == "" {
		return errors.New("mcpki: state directory is required")
	}
	if c.Sealer == nil {
		return errors.New("mcpki: a key custody sealer is required")
	}
	if c.Subject.CommonName == "" || len(c.Subject.Organization) == 0 {
		return errors.New("mcpki: CA subject needs O and CN (TS 33.310 §6.1.1)")
	}
	if c.CAValidity <= 0 {
		return errors.New("mcpki: CA validity must be positive")
	}
	if !strings.HasPrefix(c.CRLDistributionPoint, "http://") && !strings.HasPrefix(c.CRLDistributionPoint, "https://") {
		return errors.New("mcpki: CRL distribution point must be an HTTP URI (TS 33.310 §6.1.3a, §6.1a)")
	}
	if c.OCSPResponder != "" && !strings.HasPrefix(c.OCSPResponder, "http://") && !strings.HasPrefix(c.OCSPResponder, "https://") {
		return errors.New("mcpki: OCSP responder must be an HTTP URI (TS 33.310 §6.1b)")
	}
	if c.MaxLeafValidity <= 0 || c.MaxLeafValidity > maxEntityValidity {
		return fmt.Errorf("mcpki: maximum leaf validity must be within (0, %s] (TS 33.310 §6.1.3c.3)", maxEntityValidity)
	}
	if c.CRLValidity <= 0 {
		return errors.New("mcpki: CRL validity must be positive")
	}
	if c.Policy == nil {
		return errors.New("mcpki: an enrolment policy is required")
	}
	if c.Now == nil {
		return errors.New("mcpki: a clock is required")
	}
	return nil
}

// IssuedRecord is one line of the append-only issuance record.
type IssuedRecord struct {
	Serial    string    `json:"serial"`
	Subject   string    `json:"subject"`
	DNSNames  []string  `json:"dnsNames,omitempty"`
	URIs      []string  `json:"uris,omitempty"`
	Profile   Profile   `json:"profile"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	Requester string    `json:"requester"`
	CSRSHA256 string    `json:"csrSha256"`
	IssuedAt  time.Time `json:"issuedAt"`
}

// RevokedRecord is one line of the append-only revocation record.
type RevokedRecord struct {
	Serial    string    `json:"serial"`
	Reason    int       `json:"reason"` // RFC 5280 §5.3.1 CRLReason
	RevokedAt time.Time `json:"revokedAt"`
	Requester string    `json:"requester"`
}

// CA is an open certification authority.
type CA struct {
	cfg  Config
	cert *x509.Certificate
	key  *ecdsa.PrivateKey

	mu      sync.Mutex
	serial  *big.Int
	crlNum  *big.Int
	issued  []IssuedRecord
	revoked map[string]RevokedRecord // serial (decimal) → record
	crlDER  []byte
}

const (
	fileKey     = "ca.key.sealed"
	fileCert    = "ca.pem"
	fileSerial  = "serial"
	fileCRLNum  = "crlnumber"
	fileIssued  = "issued.jsonl"
	fileRevoked = "revoked.jsonl"
	sealContext = "mcpki-ca-key/v1"
)

// Open loads the CA from cfg.StateDir, creating a new root when the
// directory holds none (create = true). Opening an empty directory
// with create = false is an error, so a production instance cannot
// silently mint a fresh root.
func Open(ctx context.Context, cfg Config, create bool) (*CA, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("mcpki: state directory: %w", err)
	}
	ca := &CA{cfg: cfg, revoked: map[string]RevokedRecord{}}
	keyPath := filepath.Join(cfg.StateDir, fileKey)
	if _, err := os.Stat(keyPath); errors.Is(err, os.ErrNotExist) {
		if !create {
			return nil, fmt.Errorf("mcpki: %s holds no CA and creation was not requested", cfg.StateDir)
		}
		if err := ca.createRoot(ctx); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if err := ca.loadRoot(ctx); err != nil {
		return nil, err
	}
	if err := ca.loadCounters(); err != nil {
		return nil, err
	}
	if err := ca.loadRecords(); err != nil {
		return nil, err
	}
	if err := ca.rebuildCRL(); err != nil {
		return nil, err
	}
	return ca, nil
}

// createRoot mints the self-signed TLS CA certificate of TS 33.310
// §6.1.4a: ECDSA P-256 (§6.1.1 "ECDSA is recommended"; secp256r1
// shall be supported), SHA-256, critical keyUsage keyCertSign +
// cRLSign, critical basicConstraints CA=true pathLen 0, SKI by
// RFC 5280 §4.2.1.2 method (1).
func (ca *CA) createRoot(ctx context.Context) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("mcpki: generate CA key: %w", err)
	}
	now := ca.cfg.Now().UTC().Truncate(time.Second)
	serial, err := randomSerial()
	if err != nil {
		return err
	}
	ski, err := subjectKeyID(&key.PublicKey)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               ca.cfg.Subject,
		NotBefore:             now,
		NotAfter:              now.Add(ca.cfg.CAValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		SubjectKeyId:          ski,
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return fmt.Errorf("mcpki: create CA certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	sealed, err := ca.cfg.Sealer.Seal(ctx, sealContext, pkcs8)
	for i := range pkcs8 {
		pkcs8[i] = 0
	}
	if err != nil {
		return fmt.Errorf("mcpki: seal CA key: %w", err)
	}
	if err := writePrivate(filepath.Join(ca.cfg.StateDir, fileKey), sealed); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(ca.cfg.StateDir, fileCert), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	ca.cert, ca.key = cert, key
	return nil
}

func (ca *CA) loadRoot(ctx context.Context) error {
	sealed, err := os.ReadFile(filepath.Join(ca.cfg.StateDir, fileKey))
	if err != nil {
		return err
	}
	pkcs8, err := ca.cfg.Sealer.Open(ctx, sealContext, sealed)
	if err != nil {
		return fmt.Errorf("mcpki: open sealed CA key: %w", err)
	}
	defer func() {
		for i := range pkcs8 {
			pkcs8[i] = 0
		}
	}()
	k, err := x509.ParsePKCS8PrivateKey(pkcs8)
	if err != nil {
		return fmt.Errorf("mcpki: CA key: %w", err)
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return errors.New("mcpki: CA key is not ECDSA")
	}
	certPEM, err := os.ReadFile(filepath.Join(ca.cfg.StateDir, fileCert))
	if err != nil {
		return err
	}
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return errors.New("mcpki: ca.pem holds no certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	if !key.PublicKey.Equal(cert.PublicKey) {
		return errors.New("mcpki: CA certificate does not match the sealed key")
	}
	ca.cert, ca.key = cert, key
	return nil
}

func (ca *CA) loadCounters() error {
	var err error
	if ca.serial, err = readCounter(filepath.Join(ca.cfg.StateDir, fileSerial)); err != nil {
		return err
	}
	if ca.crlNum, err = readCounter(filepath.Join(ca.cfg.StateDir, fileCRLNum)); err != nil {
		return err
	}
	return nil
}

func (ca *CA) loadRecords() error {
	if err := readJSONL(filepath.Join(ca.cfg.StateDir, fileIssued), func(line []byte) error {
		var r IssuedRecord
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		ca.issued = append(ca.issued, r)
		return nil
	}); err != nil {
		return fmt.Errorf("mcpki: issuance record: %w", err)
	}
	if err := readJSONL(filepath.Join(ca.cfg.StateDir, fileRevoked), func(line []byte) error {
		var r RevokedRecord
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		ca.revoked[r.Serial] = r
		return nil
	}); err != nil {
		return fmt.Errorf("mcpki: revocation record: %w", err)
	}
	return nil
}

// Certificate returns the CA certificate.
func (ca *CA) Certificate() *x509.Certificate { return ca.cert }

// CertPEM returns the CA certificate as PEM.
func (ca *CA) CertPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.cert.Raw})
}

// Signer exposes the CA key for OCSP response signing.
func (ca *CA) signer() crypto.Signer { return ca.key }

// Enroll issues a certificate for a PKCS#10 request (RFC 2986) made by
// requester, an identity the caller has already authenticated. The
// request's signature must verify with the key it carries (proof of
// possession, RFC 2986 §4.2); the key must satisfy TS 33.310 §6.1.1;
// the subject must carry a CN; a server certificate must name at
// least one DNS-ID (TS 33.310 §6.1.3c.3); validity must be within the
// configured maximum and the CA's own lifetime — it is never clamped;
// and the policy must authorise requester for that subject. The issued
// certificate follows TS 33.310 §6.1.3a. The private key is never seen.
func (ca *CA) Enroll(ctx context.Context, requester string, csrDER []byte, profile Profile, validity time.Duration) (*x509.Certificate, error) {
	if requester == "" {
		return nil, errors.New("mcpki: enrolment requires an authenticated requester")
	}
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil {
		return nil, fmt.Errorf("mcpki: certification request: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("mcpki: certification request signature does not prove possession of the key (RFC 2986 §4.2): %w", err)
	}
	if err := checkSubjectKey(csr.PublicKey); err != nil {
		return nil, err
	}
	if csr.Subject.CommonName == "" {
		return nil, errors.New("mcpki: subject has no CN (TS 33.310 §6.1.1)")
	}
	eku, err := profile.extKeyUsage()
	if err != nil {
		return nil, err
	}
	if (profile == ProfileServer || profile == ProfileClientServer) && len(csr.DNSNames) == 0 {
		return nil, errors.New("mcpki: a TLS server certificate must carry a DNS-ID in subjectAltName (TS 33.310 §6.1.3c.3)")
	}
	if validity <= 0 || validity > ca.cfg.MaxLeafValidity {
		return nil, fmt.Errorf("mcpki: requested validity %s is outside (0, %s]", validity, ca.cfg.MaxLeafValidity)
	}
	if err := ca.cfg.Policy.Authorize(requester, csr, profile); err != nil {
		return nil, fmt.Errorf("mcpki: enrolment of %q by %q refused: %w", csr.Subject.CommonName, requester, err)
	}
	now := ca.cfg.Now().UTC().Truncate(time.Second)
	notAfter := now.Add(validity)
	if notAfter.After(ca.cert.NotAfter) {
		return nil, fmt.Errorf("mcpki: requested validity ends %s, after the CA certificate's %s", notAfter.Format(time.RFC3339), ca.cert.NotAfter.Format(time.RFC3339))
	}
	ski, err := subjectKeyID(csr.PublicKey)
	if err != nil {
		return nil, err
	}

	ca.mu.Lock()
	defer ca.mu.Unlock()
	serial := new(big.Int).Add(ca.serial, big.NewInt(1))
	if len(serial.Bytes()) > serialOctets {
		return nil, errors.New("mcpki: serial number space exhausted")
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               csr.Subject,
		NotBefore:             now,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           eku,
		BasicConstraintsValid: true,
		IsCA:                  false,
		SubjectKeyId:          ski,
		DNSNames:              csr.DNSNames,
		EmailAddresses:        csr.EmailAddresses,
		IPAddresses:           csr.IPAddresses,
		URIs:                  csr.URIs,
		CRLDistributionPoints: []string{ca.cfg.CRLDistributionPoint},
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
	}
	if ca.cfg.OCSPResponder != "" {
		tmpl.OCSPServer = []string{ca.cfg.OCSPResponder}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, csr.PublicKey, ca.key)
	if err != nil {
		return nil, fmt.Errorf("mcpki: sign certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	// Durable state first, then the certificate leaves the CA.
	if err := writeCounter(filepath.Join(ca.cfg.StateDir, fileSerial), serial); err != nil {
		return nil, err
	}
	rec := IssuedRecord{
		Serial: serial.String(), Subject: csr.Subject.String(), DNSNames: csr.DNSNames, Profile: profile,
		NotBefore: now, NotAfter: notAfter, Requester: requester, CSRSHA256: sha256Hex(csrDER), IssuedAt: now,
	}
	for _, u := range csr.URIs {
		rec.URIs = append(rec.URIs, u.String())
	}
	if err := appendJSONL(filepath.Join(ca.cfg.StateDir, fileIssued), rec); err != nil {
		return nil, err
	}
	ca.serial = serial
	ca.issued = append(ca.issued, rec)
	return cert, nil
}

// checkSubjectKey enforces the TS 33.310 §6.1.1 public key rules:
// id-ecPublicKey on secp256r1 or secp384r1, or rsaEncryption with at
// least 2048 bits and a public exponent of at least 65537.
func checkSubjectKey(pub any) error {
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() {
			return fmt.Errorf("mcpki: EC curve %s is not secp256r1 or secp384r1 (TS 33.310 §6.1.1)", k.Curve.Params().Name)
		}
		return nil
	case *rsa.PublicKey:
		if k.N.BitLen() < minRSABits {
			return fmt.Errorf("mcpki: RSA key of %d bits is below the %d-bit minimum (TS 33.310 §6.1.1)", k.N.BitLen(), minRSABits)
		}
		if k.E < minRSAExponent {
			return fmt.Errorf("mcpki: RSA public exponent %d is below %d (TS 33.310 §6.1.1)", k.E, minRSAExponent)
		}
		return nil
	}
	return fmt.Errorf("mcpki: public key type %T is neither id-ecPublicKey nor rsaEncryption (TS 33.310 §6.1.1)", pub)
}

// subjectKeyID is RFC 5280 §4.2.1.2 method (1): the 160-bit SHA-1 hash
// of the subjectPublicKey BIT STRING (excluding tag, length and unused
// bits) — the method TS 33.310 §6.1.3c.3 mandates for SKI/AKI.
func subjectKeyID(pub any) ([]byte, error) {
	spki, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	var info struct {
		Algorithm pkix.AlgorithmIdentifier
		PublicKey asn1.BitString
	}
	if _, err := asn1.Unmarshal(spki, &info); err != nil {
		return nil, err
	}
	sum := sha1.Sum(info.PublicKey.Bytes)
	return sum[:], nil
}

// Issued returns the issuance record.
func (ca *CA) Issued() []IssuedRecord {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	return append([]IssuedRecord(nil), ca.issued...)
}

// Snapshot is a status view without key material.
func (ca *CA) Snapshot() map[string]any {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	return map[string]any{
		"subject":       ca.cert.Subject.String(),
		"serial":        ca.cert.SerialNumber.String(),
		"not_before":    ca.cert.NotBefore.Format(time.RFC3339),
		"not_after":     ca.cert.NotAfter.Format(time.RFC3339),
		"key":           "ECDSA P-256 (TS 33.310 §6.1.1)",
		"issued_total":  len(ca.issued),
		"revoked_total": len(ca.revoked),
		"crl_number":    ca.crlNum.String(),
		"crl_dp":        ca.cfg.CRLDistributionPoint,
		"ocsp":          ca.cfg.OCSPResponder,
		"custody":       ca.cfg.Sealer.ID(),
	}
}

// ── persistence helpers ──────────────────────────────────────────────────

func randomSerial() (*big.Int, error) {
	b := make([]byte, serialOctets)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	b[0] &= 0x7f // positive, ≤ 20 octets (RFC 5280 §4.1.2.2)
	s := new(big.Int).SetBytes(b)
	if s.Sign() == 0 {
		s.SetInt64(1)
	}
	return s, nil
}

func readCounter(path string) (*big.Int, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return big.NewInt(0), nil
	}
	if err != nil {
		return nil, err
	}
	n, ok := new(big.Int).SetString(strings.TrimSpace(string(b)), 10)
	if !ok || n.Sign() < 0 {
		return nil, fmt.Errorf("mcpki: %s holds no counter", path)
	}
	return n, nil
}

func writeCounter(path string, n *big.Int) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(n.String()+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func appendJSONL(path string, v any) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func readJSONL(path string, each func([]byte) error) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if err := each([]byte(line)); err != nil {
			return err
		}
	}
	return nil
}

func writePrivate(path string, b []byte) error {
	return os.WriteFile(path, b, 0o600)
}

func sha256Hex(b []byte) string {
	h := crypto.SHA256.New()
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}
