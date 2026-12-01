// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpki

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
	"path/filepath"
	"time"

	"golang.org/x/crypto/ocsp"
)

// Revoke records the revocation of an issued certificate with an
// RFC 5280 §5.3.1 CRLReason and republishes the CRL. Only serials this
// CA issued can be revoked; revoking twice is an error.
func (ca *CA) Revoke(ctx context.Context, requester string, serial *big.Int, reason int) error {
	if requester == "" {
		return errors.New("mcpki: revocation requires an authenticated requester")
	}
	if reason < 0 || reason > 10 || reason == 7 {
		return fmt.Errorf("mcpki: %d is not an RFC 5280 §5.3.1 CRLReason", reason)
	}
	ca.mu.Lock()
	defer ca.mu.Unlock()
	key := serial.String()
	if !ca.issuedSerialLocked(key) {
		return fmt.Errorf("mcpki: serial %s was not issued by this CA", key)
	}
	if _, dup := ca.revoked[key]; dup {
		return fmt.Errorf("mcpki: serial %s is already revoked", key)
	}
	rec := RevokedRecord{Serial: key, Reason: reason, RevokedAt: ca.cfg.Now().UTC().Truncate(time.Second), Requester: requester}
	if err := appendJSONL(filepath.Join(ca.cfg.StateDir, fileRevoked), rec); err != nil {
		return err
	}
	ca.revoked[key] = rec
	return ca.rebuildCRLLocked()
}

func (ca *CA) issuedSerialLocked(serial string) bool {
	for _, r := range ca.issued {
		if r.Serial == serial {
			return true
		}
	}
	return false
}

// CRL returns the current DER-encoded v2 CRL (TS 33.310 §6.1a:
// RFC 5280 version 2, SHA-256, ECDSA on secp256r1).
func (ca *CA) CRL() []byte {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	return append([]byte(nil), ca.crlDER...)
}

func (ca *CA) rebuildCRL() error {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	return ca.rebuildCRLLocked()
}

// rebuildCRLLocked signs a fresh CRL with an incremented CRL number
// (RFC 5280 §5.2.3), thisUpdate = now, nextUpdate = now + CRLValidity.
func (ca *CA) rebuildCRLLocked() error {
	now := ca.cfg.Now().UTC().Truncate(time.Second)
	num := new(big.Int).Add(ca.crlNum, big.NewInt(1))
	var entries []x509.RevocationListEntry
	for _, r := range ca.revoked {
		s, ok := new(big.Int).SetString(r.Serial, 10)
		if !ok {
			return fmt.Errorf("mcpki: revoked serial %q is not a number", r.Serial)
		}
		entries = append(entries, x509.RevocationListEntry{SerialNumber: s, RevocationTime: r.RevokedAt, ReasonCode: r.Reason})
	}
	tmpl := &x509.RevocationList{
		Number:                    num,
		ThisUpdate:                now,
		NextUpdate:                now.Add(ca.cfg.CRLValidity),
		RevokedCertificateEntries: entries,
		SignatureAlgorithm:        x509.ECDSAWithSHA256,
	}
	der, err := x509.CreateRevocationList(rand.Reader, tmpl, ca.cert, ca.key)
	if err != nil {
		return fmt.Errorf("mcpki: sign CRL: %w", err)
	}
	if err := writeCounter(filepath.Join(ca.cfg.StateDir, fileCRLNum), num); err != nil {
		return err
	}
	ca.crlNum = num
	ca.crlDER = der
	return nil
}

// IsRevoked reports the revocation record of a serial, if any.
func (ca *CA) IsRevoked(serial *big.Int) (RevokedRecord, bool) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	r, ok := ca.revoked[serial.String()]
	return r, ok
}

// OCSPResponse answers an OCSP request (RFC 6960, TS 33.310 §6.1b:
// version 1, SHA-256 signature, ECDSA). The request must name this CA
// as issuer; a serial this CA never issued is answered "unknown", a
// revoked one "revoked" with its time and reason, otherwise "good".
// The response is signed by the CA itself (RFC 6960 §2.6 case 1).
func (ca *CA) OCSPResponse(ctx context.Context, requestDER []byte) ([]byte, error) {
	req, err := ocsp.ParseRequest(requestDER)
	if err != nil {
		return nil, fmt.Errorf("mcpki: OCSP request: %w", err)
	}
	if !req.HashAlgorithm.Available() {
		return nil, errors.New("mcpki: OCSP request uses an unsupported hash algorithm")
	}
	issuerHash, keyHash, err := ca.issuerHashes(req.HashAlgorithm)
	if err != nil {
		return nil, err
	}
	if string(req.IssuerNameHash) != string(issuerHash) || string(req.IssuerKeyHash) != string(keyHash) {
		return nil, errors.New("mcpki: OCSP request is not for a certificate issued by this CA")
	}
	now := ca.cfg.Now().UTC().Truncate(time.Second)
	tmpl := ocsp.Response{
		SerialNumber: req.SerialNumber,
		ThisUpdate:   now,
		NextUpdate:   now.Add(ca.cfg.CRLValidity),
		IssuerHash:   req.HashAlgorithm,
	}
	ca.mu.Lock()
	key := req.SerialNumber.String()
	switch {
	case !ca.issuedSerialLocked(key):
		tmpl.Status = ocsp.Unknown
	default:
		if r, ok := ca.revoked[key]; ok {
			tmpl.Status = ocsp.Revoked
			tmpl.RevokedAt = r.RevokedAt
			tmpl.RevocationReason = r.Reason
		} else {
			tmpl.Status = ocsp.Good
		}
	}
	ca.mu.Unlock()
	resp, err := ocsp.CreateResponse(ca.cert, ca.cert, tmpl, ca.signer())
	if err != nil {
		return nil, fmt.Errorf("mcpki: sign OCSP response: %w", err)
	}
	return resp, nil
}

// issuerHashes computes the issuerNameHash and issuerKeyHash of
// RFC 6960 §4.1.1 for this CA under h.
func (ca *CA) issuerHashes(h crypto.Hash) ([]byte, []byte, error) {
	nameHash := h.New()
	nameHash.Write(ca.cert.RawSubject)
	keyHash := h.New()
	pk, err := publicKeyBits(ca.cert.RawSubjectPublicKeyInfo)
	if err != nil {
		return nil, nil, err
	}
	keyHash.Write(pk)
	return nameHash.Sum(nil), keyHash.Sum(nil), nil
}
