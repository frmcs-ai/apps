// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha512"
)

// rsaVerify wraps the crypto.Hash machinery so jwks.go can keep its
// verification logic in terms of the local cryptoHash enum and not
// import crypto directly at package level.
func init() {
	// Adopt stdlib crypto.Hash identities into our local constants
	// — these values must stay in sync at init time.
	_ = crypto.SHA256
	_ = crypto.SHA384
	_ = crypto.SHA512
}

// sha384Sum returns the SHA-384 digest of input.
func sha384Sum(input []byte) []byte {
	h := sha512.New384()
	h.Write(input)
	return h.Sum(nil)
}

// sha512Sum returns the SHA-512 digest of input.
func sha512Sum(input []byte) []byte {
	h := sha512.New()
	h.Write(input)
	return h.Sum(nil)
}

// rsaVerifyPKCS1v15 is the real rsa.VerifyPKCS1v15 lifted behind a
// thin wrapper that maps cryptoHash → crypto.Hash. jwks.go calls
// this via the verifyRSA path.
func rsaVerifyPKCS1v15(pub *rsa.PublicKey, h cryptoHash, hashed, sig []byte) error {
	var ch crypto.Hash
	switch h {
	case cryptoSHA256:
		ch = crypto.SHA256
	case cryptoSHA384:
		ch = crypto.SHA384
	case cryptoSHA512:
		ch = crypto.SHA512
	}
	return rsa.VerifyPKCS1v15(pub, ch, hashed, sig)
}
