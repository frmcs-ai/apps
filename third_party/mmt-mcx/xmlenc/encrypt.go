// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmlenc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// WrapEncryptedKey wraps plaintext (a symmetric key) with kek using
// AES-KW (256-bit KEK) and returns an EncryptedKey element ready to
// marshal. kekName identifies the wrapping key for the receiver
// (e.g. "tk.12.user@example.org" per TS 33.180 D.3.4.1). carriedName
// identifies the wrapped key (e.g. "tk.13.user@example.org" for a
// new TrK).
func WrapEncryptedKey(plaintext, kek []byte, kekName, carriedName string) (EncryptedKey, error) {
	wrapped, err := WrapKey(plaintext, kek)
	if err != nil {
		return EncryptedKey{}, err
	}
	return EncryptedKey{
		Type:             TypeEncryptedKey,
		EncryptionMethod: EncryptionMethod{Algorithm: AlgAES256KW},
		KeyInfo:          &KeyInfo{KeyName: kekName},
		CipherData:       CipherData{CipherValue: base64.StdEncoding.EncodeToString(wrapped)},
		CarriedKeyName:   carriedName,
	}, nil
}

// Unwrap recovers the plaintext symmetric key from ek using kek.
// The EncryptionMethod must be kw-aes256.
func (ek EncryptedKey) Unwrap(kek []byte) ([]byte, error) {
	if ek.EncryptionMethod.Algorithm != AlgAES256KW {
		return nil, fmt.Errorf("xmlenc: unexpected EncryptedKey algorithm %q (want %q)", ek.EncryptionMethod.Algorithm, AlgAES256KW)
	}
	wrapped, err := base64.StdEncoding.DecodeString(ek.CipherData.CipherValue)
	if err != nil {
		return nil, fmt.Errorf("xmlenc: decode CipherValue: %w", err)
	}
	return UnwrapKey(wrapped, kek)
}

// EncryptContent seals plaintext with AES-128-GCM using key and
// returns an EncryptedData element. A fresh 12-byte nonce is
// generated; the nonce is prepended to the ciphertext (the standard
// XML-enc GCM serialisation: nonce||ciphertext||tag, base64).
// keyName identifies the content-encryption key to the receiver.
//
// key MUST be 16 bytes (AES-128).
func EncryptContent(plaintext, key []byte, keyName string) (EncryptedData, error) {
	if len(key) != 16 {
		return EncryptedData{}, errors.New("xmlenc: AES-128-GCM requires a 16-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return EncryptedData{}, fmt.Errorf("xmlenc: new AES cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return EncryptedData{}, fmt.Errorf("xmlenc: new GCM: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return EncryptedData{}, fmt.Errorf("xmlenc: nonce: %w", err)
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, nil)

	// Wire format: IV(12) || Ciphertext || Tag(16).
	payload := append(nonce, ciphertext...)
	return EncryptedData{
		Type:             TypeContent,
		EncryptionMethod: EncryptionMethod{Algorithm: AlgAES128GCM},
		KeyInfo:          &KeyInfo{KeyName: keyName},
		CipherData:       CipherData{CipherValue: base64.StdEncoding.EncodeToString(payload)},
	}, nil
}

// DecryptContent is the inverse of EncryptContent.
func (ed EncryptedData) DecryptContent(key []byte) ([]byte, error) {
	if ed.EncryptionMethod.Algorithm != AlgAES128GCM {
		return nil, fmt.Errorf("xmlenc: unexpected EncryptedData algorithm %q (want %q)", ed.EncryptionMethod.Algorithm, AlgAES128GCM)
	}
	if len(key) != 16 {
		return nil, errors.New("xmlenc: AES-128-GCM requires a 16-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("xmlenc: new AES cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("xmlenc: new GCM: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(ed.CipherData.CipherValue)
	if err != nil {
		return nil, fmt.Errorf("xmlenc: decode CipherValue: %w", err)
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("xmlenc: ciphertext shorter than nonce")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ct, nil)
}
