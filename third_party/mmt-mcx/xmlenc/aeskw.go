// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmlenc

import (
	"crypto/aes"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
)

// aesKwIV is the default Initial Value defined by RFC 3394 §2.2.3.1.
// The algorithm URI kw-aes256 corresponds to this profile.
var aesKwIV = [8]byte{0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6}

// WrapKey performs RFC 3394 AES Key Wrap on plaintext using kek.
// plaintext must be a whole number of 8-byte blocks, at least 16
// bytes. kek must be 16, 24, or 32 bytes — 32 bytes matches the
// kw-aes256 algorithm URI used in TS 33.180.
func WrapKey(plaintext, kek []byte) ([]byte, error) {
	if len(plaintext)%8 != 0 {
		return nil, fmt.Errorf("xmlenc: AES-KW plaintext length %d not a multiple of 8", len(plaintext))
	}
	if len(plaintext) < 16 {
		return nil, errors.New("xmlenc: AES-KW plaintext must be at least 16 bytes")
	}
	n := len(plaintext) / 8
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, fmt.Errorf("xmlenc: new AES cipher: %w", err)
	}

	// A starts as the IV; R holds the 8-byte data blocks R[1]..R[n].
	var a [8]byte
	copy(a[:], aesKwIV[:])
	r := make([][]byte, n+1) // 1-indexed
	for i := 1; i <= n; i++ {
		r[i] = make([]byte, 8)
		copy(r[i], plaintext[(i-1)*8:i*8])
	}

	// 6*n iterations: B = AES-ENC(K, A || R[i]); A = MSB(64,B) XOR t;
	// R[i] = LSB(64,B) where t = (n*j)+i.
	var in [16]byte
	var out [16]byte
	for j := 0; j < 6; j++ {
		for i := 1; i <= n; i++ {
			copy(in[0:8], a[:])
			copy(in[8:16], r[i])
			block.Encrypt(out[:], in[:])
			copy(a[:], out[0:8])
			t := uint64(n*j + i)
			var tb [8]byte
			binary.BigEndian.PutUint64(tb[:], t)
			for k := 0; k < 8; k++ {
				a[k] ^= tb[k]
			}
			copy(r[i], out[8:16])
		}
	}

	// Output: A || R[1] || R[2] || ... || R[n].
	result := make([]byte, 8+8*n)
	copy(result[0:8], a[:])
	for i := 1; i <= n; i++ {
		copy(result[i*8:(i+1)*8], r[i])
	}
	return result, nil
}

// UnwrapKey is the inverse of WrapKey. Returns an error if the
// integrity check (decrypted A == aesKwIV) fails.
func UnwrapKey(wrapped, kek []byte) ([]byte, error) {
	if len(wrapped)%8 != 0 {
		return nil, fmt.Errorf("xmlenc: AES-KW wrapped length %d not a multiple of 8", len(wrapped))
	}
	if len(wrapped) < 24 {
		return nil, errors.New("xmlenc: AES-KW wrapped must be at least 24 bytes (1 IV + 2 data)")
	}
	n := len(wrapped)/8 - 1
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, fmt.Errorf("xmlenc: new AES cipher: %w", err)
	}

	var a [8]byte
	copy(a[:], wrapped[0:8])
	r := make([][]byte, n+1)
	for i := 1; i <= n; i++ {
		r[i] = make([]byte, 8)
		copy(r[i], wrapped[i*8:(i+1)*8])
	}

	var in [16]byte
	var out [16]byte
	for j := 5; j >= 0; j-- {
		for i := n; i >= 1; i-- {
			t := uint64(n*j + i)
			var tb [8]byte
			binary.BigEndian.PutUint64(tb[:], t)
			for k := 0; k < 8; k++ {
				a[k] ^= tb[k]
			}
			copy(in[0:8], a[:])
			copy(in[8:16], r[i])
			block.Decrypt(out[:], in[:])
			copy(a[:], out[0:8])
			copy(r[i], out[8:16])
		}
	}

	if subtle.ConstantTimeCompare(a[:], aesKwIV[:]) != 1 {
		return nil, errors.New("xmlenc: AES-KW integrity check failed")
	}

	plaintext := make([]byte, 8*n)
	for i := 1; i <= n; i++ {
		copy(plaintext[(i-1)*8:i*8], r[i])
	}
	return plaintext, nil
}
