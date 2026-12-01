// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package srtp

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"sync"
)

const (
	gcmMasterKeyLen  = 16
	gcmMasterSaltLen = 12
	gcmTagLen        = 16
)

// GCM is the mandatory-to-support 3GPP MCX AEAD_AES_128_GCM SRTP
// transform (TS 33.180 E.2.2/E.3.2 and RFC 7714). MKI is appended as raw
// data after the AEAD tag and is checked before plaintext is released.
type GCM struct {
	aead        cipher.AEAD
	salt        []byte
	mki         []byte
	protectMu   sync.Mutex
	lastIndexes map[uint32]uint64
}

// NewGCM derives the SRTP session encryption key and 12-byte session salt
// with the RFC 3711 AES-CM KDF, as required by RFC 7714 section 11.
func NewGCM(masterKey, masterSalt, mki []byte) (*GCM, error) {
	if len(masterKey) != gcmMasterKeyLen || len(masterSalt) != gcmMasterSaltLen {
		return nil, fmt.Errorf("srtp: AEAD_AES_128_GCM needs %d-byte key + %d-byte salt", gcmMasterKeyLen, gcmMasterSaltLen)
	}
	encKey := deriveKey(masterKey, masterSalt, labelEncr, gcmMasterKeyLen)
	salt := deriveKey(masterKey, masterSalt, labelSalt, gcmMasterSaltLen)
	return newGCMWithSessionKeys(encKey, salt, mki)
}

func newGCMWithSessionKeys(encryptionKey, encryptionSalt, mki []byte) (*GCM, error) {
	if len(encryptionKey) != gcmMasterKeyLen || len(encryptionSalt) != gcmMasterSaltLen {
		return nil, fmt.Errorf("srtp: invalid AEAD_AES_128_GCM session material")
	}
	block, err := aes.NewCipher(encryptionKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &GCM{
		aead: aead, salt: append([]byte(nil), encryptionSalt...),
		mki: append([]byte(nil), mki...), lastIndexes: make(map[uint32]uint64),
	}, nil
}

// Protect authenticates the complete RTP header, encrypts the payload, and
// appends the 16-byte GCM tag followed by the configured MKI.
func (s *GCM) Protect(rtp []byte, roc uint32) ([]byte, error) {
	hdrLen, err := rtpHeaderLength(rtp)
	if err != nil {
		return nil, err
	}
	ssrc := binary.BigEndian.Uint32(rtp[8:12])
	seq := binary.BigEndian.Uint16(rtp[2:4])
	index := uint64(roc)<<16 | uint64(seq)
	s.protectMu.Lock()
	defer s.protectMu.Unlock()
	if last, exists := s.lastIndexes[ssrc]; exists && index <= last {
		return nil, fmt.Errorf("srtp: refusing AEAD nonce reuse or non-increasing packet index for SSRC %08x", ssrc)
	}
	nonce := s.nonce(ssrc, roc, seq)
	out := append([]byte(nil), rtp[:hdrLen]...)
	out = s.aead.Seal(out, nonce, rtp[hdrLen:], rtp[:hdrLen])
	out = append(out, s.mki...)
	s.lastIndexes[ssrc] = index
	return out, nil
}

// Unprotect checks MKI and the AEAD tag before returning any plaintext.
func (s *GCM) Unprotect(packet []byte, roc uint32) ([]byte, error) {
	if len(packet) < rtpHeaderLen+gcmTagLen+len(s.mki) {
		return nil, fmt.Errorf("srtp: AEAD packet too short")
	}
	bodyEnd := len(packet) - len(s.mki)
	if !bytes.Equal(packet[bodyEnd:], s.mki) {
		return nil, fmt.Errorf("srtp: MKI mismatch")
	}
	body := packet[:bodyEnd]
	hdrLen, err := rtpHeaderLength(body)
	if err != nil {
		return nil, err
	}
	if len(body) < hdrLen+gcmTagLen {
		return nil, fmt.Errorf("srtp: AEAD packet has no authentication tag")
	}
	ssrc := binary.BigEndian.Uint32(body[8:12])
	seq := binary.BigEndian.Uint16(body[2:4])
	nonce := s.nonce(ssrc, roc, seq)
	plain, err := s.aead.Open(nil, nonce, body[hdrLen:], body[:hdrLen])
	if err != nil {
		return nil, fmt.Errorf("srtp: AEAD authentication failed")
	}
	out := append([]byte(nil), body[:hdrLen]...)
	out = append(out, plain...)
	return out, nil
}

func (s *GCM) nonce(ssrc, roc uint32, seq uint16) []byte {
	nonce := make([]byte, gcmMasterSaltLen)
	binary.BigEndian.PutUint32(nonce[2:6], ssrc)
	binary.BigEndian.PutUint32(nonce[6:10], roc)
	binary.BigEndian.PutUint16(nonce[10:12], seq)
	for i := range nonce {
		nonce[i] ^= s.salt[i]
	}
	return nonce
}

func rtpHeaderLength(packet []byte) (int, error) {
	if len(packet) < rtpHeaderLen || packet[0]>>6 != 2 {
		return 0, fmt.Errorf("srtp: invalid RTP v2 header")
	}
	hdrLen := rtpHeaderLen + 4*int(packet[0]&0x0f)
	if len(packet) < hdrLen {
		return 0, fmt.Errorf("srtp: truncated RTP CSRC list")
	}
	if packet[0]&0x10 != 0 {
		if len(packet) < hdrLen+4 {
			return 0, fmt.Errorf("srtp: truncated RTP extension header")
		}
		words := int(binary.BigEndian.Uint16(packet[hdrLen+2 : hdrLen+4]))
		hdrLen += 4 + 4*words
		if len(packet) < hdrLen {
			return 0, fmt.Errorf("srtp: truncated RTP extension")
		}
	}
	return hdrLen, nil
}
