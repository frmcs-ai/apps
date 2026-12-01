// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package srtp encrypts and authenticates FRMCS MCPTT/MCVideo RTP media.
// Session implements the legacy RFC 3711 AES-CM/HMAC-SHA1-80 profile. GCM
// implements the mandatory current RFC 7714 AEAD_AES_128_GCM profile with MKI.
// The sibling mikey package derives their master material from a GMK/PCK
// recovered through the in-repository RFC 6508 Parameter Set 1 runtime.
package srtp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
)

// AES-128 SRTP profile sizes (RFC 3711 §5).
const (
	masterKeyLen  = 16
	masterSaltLen = 14
	sessKeyLen    = 16
	sessSaltLen   = 14
	authKeyLen    = 20 // HMAC-SHA1
	authTagLen    = 10 // 80-bit tag (default)
	rtpHeaderLen  = 12 // fixed RTP header (no CSRC/extension)
)

// Key-derivation labels (RFC 3711 §4.3.1).
const (
	labelEncr byte = 0x00
	labelAuth byte = 0x01
	labelSalt byte = 0x02
)

// Session holds the derived per-SSRC session keys. Not safe for
// concurrent Protect/Unprotect on the same SSRC (RTP is per-stream
// sequential).
type Session struct {
	encKey  []byte
	authKey []byte
	salt    []byte
}

// NewSession derives the session keys from a 16-byte master key and
// 14-byte master salt (RFC 3711 §4.3.1).
func NewSession(masterKey, masterSalt []byte) (*Session, error) {
	if len(masterKey) != masterKeyLen || len(masterSalt) != masterSaltLen {
		return nil, fmt.Errorf("srtp: need %d-byte key + %d-byte salt", masterKeyLen, masterSaltLen)
	}
	return &Session{
		encKey:  deriveKey(masterKey, masterSalt, labelEncr, sessKeyLen),
		authKey: deriveKey(masterKey, masterSalt, labelAuth, authKeyLen),
		salt:    deriveKey(masterKey, masterSalt, labelSalt, sessSaltLen),
	}, nil
}

// deriveKey runs the AES-CM PRF key derivation (RFC 3711 §4.3.1) with
// key-derivation rate 0: the PRF input is master_salt with the label
// XORed into octet 7, a 16-bit block counter in the low two octets,
// AES-ECB-encrypted under the master key.
func deriveKey(masterKey, masterSalt []byte, label byte, n int) []byte {
	block, _ := aes.NewCipher(masterKey)
	iv := make([]byte, 16)
	copy(iv, masterSalt) // octets 0..13; 14,15 = 0
	iv[7] ^= label
	out := make([]byte, 0, n+aes.BlockSize)
	buf := make([]byte, aes.BlockSize)
	for ctr := uint16(0); len(out) < n; ctr++ {
		binary.BigEndian.PutUint16(iv[14:], ctr)
		block.Encrypt(buf, iv)
		out = append(out, buf...)
	}
	return out[:n]
}

// keystreamIV builds the AES-CM counter block for a packet (RFC 3711
// §4.1.1): (salt << 16) XOR (SSRC << 64) XOR (index << 16).
func (s *Session) keystreamIV(ssrc uint32, index uint64) []byte {
	iv := make([]byte, 16)
	copy(iv, s.salt) // octets 0..13
	// SSRC into octets 4..7.
	binary.BigEndian.PutUint32(iv[4:], binary.BigEndian.Uint32(iv[4:])^ssrc)
	// 48-bit packet index into octets 8..13.
	var idx [8]byte
	binary.BigEndian.PutUint64(idx[:], index)
	for i := 0; i < 6; i++ {
		iv[8+i] ^= idx[2+i]
	}
	return iv
}

// packetIndex is the 48-bit SRTP index: 2^16 * ROC + SEQ.
func packetIndex(roc uint32, seq uint16) uint64 {
	return uint64(roc)<<16 | uint64(seq)
}

// authTag computes the HMAC-SHA1-80 tag over the protected portion
// (RTP header + encrypted payload) with the ROC appended (RFC 3711
// §4.2).
func (s *Session) authTag(protected []byte, roc uint32) []byte {
	m := hmac.New(sha1.New, s.authKey)
	m.Write(protected)
	var rocb [4]byte
	binary.BigEndian.PutUint32(rocb[:], roc)
	m.Write(rocb[:])
	return m.Sum(nil)[:authTagLen]
}

// Protect encrypts and authenticates an RTP packet (12-byte header +
// payload) at the given rollover counter, returning the SRTP packet:
// header || encrypted-payload || 10-byte auth tag.
func (s *Session) Protect(rtp []byte, roc uint32) ([]byte, error) {
	if len(rtp) < rtpHeaderLen {
		return nil, fmt.Errorf("srtp: RTP packet shorter than header")
	}
	ssrc := binary.BigEndian.Uint32(rtp[8:])
	seq := binary.BigEndian.Uint16(rtp[2:])

	out := make([]byte, len(rtp))
	copy(out[:rtpHeaderLen], rtp[:rtpHeaderLen]) // header in the clear
	s.cipher(ssrc, packetIndex(roc, seq), out[rtpHeaderLen:], rtp[rtpHeaderLen:])
	return append(out, s.authTag(out, roc)...), nil
}

// Unprotect verifies and decrypts an SRTP packet, returning the
// recovered RTP packet (header + plaintext payload). It fails closed
// on a bad auth tag (RFC 3711 §3.1 — the receiver MUST discard).
func (s *Session) Unprotect(srtp []byte, roc uint32) ([]byte, error) {
	if len(srtp) < rtpHeaderLen+authTagLen {
		return nil, fmt.Errorf("srtp: packet too short")
	}
	split := len(srtp) - authTagLen
	body, tag := srtp[:split], srtp[split:]
	if !hmac.Equal(tag, s.authTag(body, roc)) {
		return nil, fmt.Errorf("srtp: authentication failed")
	}
	ssrc := binary.BigEndian.Uint32(body[8:])
	seq := binary.BigEndian.Uint16(body[2:])

	out := make([]byte, len(body))
	copy(out[:rtpHeaderLen], body[:rtpHeaderLen])
	s.cipher(ssrc, packetIndex(roc, seq), out[rtpHeaderLen:], body[rtpHeaderLen:])
	return out, nil
}

// cipher applies the AES-CM keystream to src → dst (encrypt and
// decrypt are the same XOR operation).
func (s *Session) cipher(ssrc uint32, index uint64, dst, src []byte) {
	block, _ := aes.NewCipher(s.encKey)
	cipher.NewCTR(block, s.keystreamIV(ssrc, index)).XORKeyStream(dst, src)
}
