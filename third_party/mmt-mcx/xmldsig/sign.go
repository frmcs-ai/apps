// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmldsig

import (
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
)

// ReferenceDefault is the conventional URI fragment used for KMS
// request/response self-references per TS 33.180 Annex D.3.4.1 /
// D.4.3 examples ("#xmldoc").
const ReferenceDefault = "#xmldoc"

// SignHMAC builds a <ds:Signature> over payload using HMAC-SHA256.
// The payload should be a canonicalised element that the signature
// will sit alongside (e.g. the <KmsRequest> serialised via
// CanonicalElement). referenceURI identifies the signed element —
// use ReferenceDefault for the TS 33.180 convention.
//
// keyName is carried in <ds:KeyInfo><ds:KeyName>; it identifies the
// shared InK (or TrK) the verifier must use per D.2.2.
func SignHMAC(payload []byte, referenceURI, keyName string, key []byte) (Signature, error) {
	if len(key) == 0 {
		return Signature{}, errors.New("xmldsig: HMAC key is empty")
	}
	digest := sha256B64(payload)
	si := SignedInfo{
		CanonicalizationMethod: CanonicalizationMethod{Algorithm: AlgCanonicalXML10},
		SignatureMethod:        SignatureMethod{Algorithm: AlgHMACSHA256, HMACOutputLength: 256},
		Reference: Reference{
			URI:          referenceURI,
			DigestMethod: DigestMethod{Algorithm: AlgSHA256},
			DigestValue:  digest,
		},
	}
	siBytes, err := CanonicalElement(si)
	if err != nil {
		return Signature{}, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(siBytes)
	return Signature{
		SignedInfo:     si,
		SignatureValue: base64.StdEncoding.EncodeToString(mac.Sum(nil)),
		KeyInfo:        &KeyInfo{KeyName: keyName},
	}, nil
}

// VerifyHMAC checks that sig is a valid HMAC-SHA256 signature over
// payload with the supplied key.
func VerifyHMAC(sig Signature, payload, key []byte) error {
	if sig.SignedInfo.SignatureMethod.Algorithm != AlgHMACSHA256 {
		return fmt.Errorf("xmldsig: unexpected signature algorithm %q", sig.SignedInfo.SignatureMethod.Algorithm)
	}
	if sig.SignedInfo.Reference.DigestMethod.Algorithm != AlgSHA256 {
		return fmt.Errorf("xmldsig: unexpected digest algorithm %q", sig.SignedInfo.Reference.DigestMethod.Algorithm)
	}
	if sig.SignedInfo.Reference.DigestValue != sha256B64(payload) {
		return errors.New("xmldsig: reference digest mismatch")
	}
	siBytes, err := CanonicalElement(sig.SignedInfo)
	if err != nil {
		return err
	}
	wantMAC, err := base64.StdEncoding.DecodeString(sig.SignatureValue)
	if err != nil {
		return fmt.Errorf("xmldsig: decode signature value: %w", err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(siBytes)
	if !hmac.Equal(wantMAC, mac.Sum(nil)) {
		return errors.New("xmldsig: HMAC verification failed")
	}
	return nil
}

// SignECDSA builds a <ds:Signature> over payload using ECDSA with
// SHA-256 and the supplied private key. cert is carried in
// <ds:KeyInfo><X509Data> so the verifier can authenticate the
// signer — per TS 33.180 D.4.2 this is an X.509 certificate.
//
// The signature value is the R||S concatenation required by W3C
// xmldsig-more §2.3.5 for the ECDSA alg URIs.
func SignECDSA(payload []byte, referenceURI string, priv *ecdsa.PrivateKey, cert *x509.Certificate) (Signature, error) {
	if priv == nil {
		return Signature{}, errors.New("xmldsig: ECDSA private key is nil")
	}
	digest := sha256B64(payload)
	si := SignedInfo{
		CanonicalizationMethod: CanonicalizationMethod{Algorithm: AlgCanonicalXML10},
		SignatureMethod:        SignatureMethod{Algorithm: AlgECDSASHA256},
		Reference: Reference{
			URI:          referenceURI,
			DigestMethod: DigestMethod{Algorithm: AlgSHA256},
			DigestValue:  digest,
		},
	}
	siBytes, err := CanonicalElement(si)
	if err != nil {
		return Signature{}, err
	}
	h := sha256.Sum256(siBytes)
	r, s, err := ecdsa.Sign(rand.Reader, priv, h[:])
	if err != nil {
		return Signature{}, fmt.Errorf("xmldsig: ECDSA sign: %w", err)
	}
	sig := Signature{
		SignedInfo:     si,
		SignatureValue: base64.StdEncoding.EncodeToString(encodeRS(r, s, priv.Curve.Params().BitSize)),
	}
	if cert != nil {
		sig.KeyInfo = &KeyInfo{
			X509Data: &X509Data{X509Certificate: base64.StdEncoding.EncodeToString(cert.Raw)},
		}
	}
	return sig, nil
}

// VerifyECDSA checks an ECDSA-SHA256 signature against payload using
// the public key extracted from the signature's X509Data. If cert is
// non-nil it is preferred over the embedded certificate.
func VerifyECDSA(sig Signature, payload []byte, cert *x509.Certificate) error {
	if sig.SignedInfo.SignatureMethod.Algorithm != AlgECDSASHA256 {
		return fmt.Errorf("xmldsig: unexpected signature algorithm %q", sig.SignedInfo.SignatureMethod.Algorithm)
	}
	if sig.SignedInfo.Reference.DigestMethod.Algorithm != AlgSHA256 {
		return fmt.Errorf("xmldsig: unexpected digest algorithm %q", sig.SignedInfo.Reference.DigestMethod.Algorithm)
	}
	if sig.SignedInfo.Reference.DigestValue != sha256B64(payload) {
		return errors.New("xmldsig: reference digest mismatch")
	}
	if cert == nil {
		if sig.KeyInfo == nil || sig.KeyInfo.X509Data == nil {
			return errors.New("xmldsig: no X509Data in signature and no cert supplied")
		}
		der, err := base64.StdEncoding.DecodeString(sig.KeyInfo.X509Data.X509Certificate)
		if err != nil {
			return fmt.Errorf("xmldsig: decode X509Certificate: %w", err)
		}
		parsed, err := x509.ParseCertificate(der)
		if err != nil {
			return fmt.Errorf("xmldsig: parse certificate: %w", err)
		}
		cert = parsed
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return errors.New("xmldsig: certificate public key is not ECDSA")
	}
	siBytes, err := CanonicalElement(sig.SignedInfo)
	if err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(sig.SignatureValue)
	if err != nil {
		return fmt.Errorf("xmldsig: decode signature value: %w", err)
	}
	r, s, err := decodeRS(raw, pub.Curve.Params().BitSize)
	if err != nil {
		return err
	}
	h := sha256.Sum256(siBytes)
	if !ecdsa.Verify(pub, h[:], r, s) {
		return errors.New("xmldsig: ECDSA verification failed")
	}
	return nil
}

// sha256B64 returns the base64-std-encoded SHA-256 of data.
func sha256B64(data []byte) string {
	h := sha256.Sum256(data)
	return base64.StdEncoding.EncodeToString(h[:])
}

// encodeRS packs an ECDSA (r, s) pair as the left-zero-padded R||S
// concatenation required by W3C xmldsig-more §2.3.5. bitSize is the
// curve's bit size (e.g. 256 for P-256).
func encodeRS(r, s *big.Int, bitSize int) []byte {
	byteLen := (bitSize + 7) / 8
	out := make([]byte, 2*byteLen)
	r.FillBytes(out[:byteLen])
	s.FillBytes(out[byteLen:])
	return out
}

func decodeRS(raw []byte, bitSize int) (*big.Int, *big.Int, error) {
	byteLen := (bitSize + 7) / 8
	if len(raw) != 2*byteLen {
		return nil, nil, fmt.Errorf("xmldsig: signature value length %d, want %d", len(raw), 2*byteLen)
	}
	r := new(big.Int).SetBytes(raw[:byteLen])
	s := new(big.Int).SetBytes(raw[byteLen:])
	return r, s, nil
}

