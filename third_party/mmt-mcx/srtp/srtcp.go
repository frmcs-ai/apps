// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package srtp

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

// SRTCP session key derivation labels (RFC 3711 §4.3.2). AEAD
// transforms need only the encryption and salting keys (RFC 7714
// §8.3/§9): there is no separate SRTCP authentication key to derive,
// because the AEAD tag itself carries integrity.
const (
	labelSRTCPEncr byte = 0x03
	labelSRTCPSalt byte = 0x05
)

// eBit marks an SRTCP packet's trailing 4-octet index field as
// belonging to an encrypted packet (RFC 3711 §3.4).
const eBit uint32 = 1 << 31

// SRTCPGCM is the AEAD_AES_128_GCM SRTCP transform (RFC 7714 §9) used
// to protect the RTCP channel that shares a crypto session with an
// SRTP media stream — for MCPTT/MCVideo, the TS 24.380/TS 24.581
// floor and transmission control carried as RTCP APP (TS 33.180
// clause 7.6). Its session keys are derived from the SAME master
// key/salt as that media stream (TS 33.180 clause 7.4.1 note: "the
// same SRTP master key and master salt ... are used to derive both
// the SRTP and the SRTCP session keys", RFC 3711 §3.2.3/§4.3.2) and
// its MKI is the same context identifier (PCK-ID, or GMK-ID||GUK-ID
// for a group call) — a caller with no SRTP master material cannot
// construct one, so floor control can never be weaker than the media
// it accompanies.
//
// The SRTCP index (RFC 3711 §3.3.2/§9.1) is maintained per SSRC by
// this type itself: Protect assigns the next index for its packet's
// SSRC and Unprotect enforces that received indexes strictly
// increase, refusing a replay or reordering rather than accepting it
// silently.
type SRTCPGCM struct {
	aead cipher.AEAD
	salt []byte
	mki  []byte

	mu     sync.Mutex
	txNext map[uint32]uint32 // SSRC -> next index to send
	rxLast map[uint32]uint32 // SSRC -> highest index accepted so far
	rxSeen map[uint32]bool   // SSRC -> at least one packet accepted
}

// NewSRTCPGCM derives the SRTCP session keys from masterKey/masterSalt
// — the SAME SRTP master key/salt of the crypto session this SRTCP
// context protects — and mki, that session's MKI. It never derives
// key material of its own.
func NewSRTCPGCM(masterKey, masterSalt, mki []byte) (*SRTCPGCM, error) {
	if len(masterKey) != gcmMasterKeyLen || len(masterSalt) != gcmMasterSaltLen {
		return nil, fmt.Errorf("srtp: AEAD_AES_128_GCM needs %d-byte key + %d-byte salt", gcmMasterKeyLen, gcmMasterSaltLen)
	}
	if len(mki) == 0 {
		return nil, errors.New("srtp: SRTCP context needs the crypto session's MKI")
	}
	encKey := deriveKey(masterKey, masterSalt, labelSRTCPEncr, gcmMasterKeyLen)
	salt := deriveKey(masterKey, masterSalt, labelSRTCPSalt, gcmMasterSaltLen)
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &SRTCPGCM{
		aead: aead, salt: salt, mki: append([]byte(nil), mki...),
		txNext: make(map[uint32]uint32), rxLast: make(map[uint32]uint32), rxSeen: make(map[uint32]bool),
	}, nil
}

// Overhead is the number of octets Protect adds beyond the header and
// plaintext body: the AEAD tag, the 4-octet E-bit/index trailer and
// the MKI.
func (s *SRTCPGCM) Overhead() int { return gcmTagLen + 4 + len(s.mki) }

// Protect authenticates packet[:headerLen] (and the trailing E-bit
// and index field, per RFC 7714 §9) as associated data, encrypts
// packet[headerLen:], and appends the AEAD tag, the E-bit/index field
// (E=1, RFC 3711 §3.4) and the MKI. packet[4:8] must be the SSRC, as
// in the fixed 8-octet RTCP common header. The caller supplies
// headerLen so the demultiplexing portion of a specific RTCP APP
// profile (e.g. TS 24.380's four-octet name field) can be kept in the
// clear alongside the RTCP header itself.
func (s *SRTCPGCM) Protect(packet []byte, headerLen int) ([]byte, error) {
	if headerLen < 8 || headerLen > len(packet) {
		return nil, fmt.Errorf("srtp: SRTCP header length %d invalid for a %d-octet packet", headerLen, len(packet))
	}
	ssrc := binary.BigEndian.Uint32(packet[4:8])
	s.mu.Lock()
	index := s.txNext[ssrc]
	if index&eBit != 0 {
		s.mu.Unlock()
		return nil, fmt.Errorf("srtp: SRTCP index for SSRC %08x is exhausted (31 bits, RFC 3711 §3.3.2)", ssrc)
	}
	s.txNext[ssrc] = index + 1
	s.mu.Unlock()

	trailer := make([]byte, 4)
	binary.BigEndian.PutUint32(trailer, index|eBit)
	nonce := s.nonce(ssrc, index)
	aad := make([]byte, 0, headerLen+4)
	aad = append(aad, packet[:headerLen]...)
	aad = append(aad, trailer...)
	out := append([]byte(nil), packet[:headerLen]...)
	out = s.aead.Seal(out, nonce, packet[headerLen:], aad)
	out = append(out, trailer...)
	out = append(out, s.mki...)
	return out, nil
}

// Unprotect verifies the MKI, checks the E-bit and the SRTCP index
// trailer for replay, then authenticates and decrypts an SRTCP packet
// built by Protect. It returns the reconstructed packet
// (header || plaintext) only when every check passes.
func (s *SRTCPGCM) Unprotect(packet []byte, headerLen int) ([]byte, error) {
	trailerAndMKI := 4 + len(s.mki)
	if headerLen < 8 || len(packet) < headerLen+gcmTagLen+trailerAndMKI {
		return nil, errors.New("srtp: SRTCP packet too short for its header, AEAD tag, index and MKI")
	}
	mkiStart := len(packet) - len(s.mki)
	if !bytes.Equal(packet[mkiStart:], s.mki) {
		return nil, errors.New("srtp: SRTCP MKI mismatch")
	}
	trailer := packet[mkiStart-4 : mkiStart]
	raw := binary.BigEndian.Uint32(trailer)
	if raw&eBit == 0 {
		return nil, errors.New("srtp: SRTCP packet's E-bit is clear on a channel that requires protection")
	}
	index := raw &^ eBit
	ssrc := binary.BigEndian.Uint32(packet[4:8])

	s.mu.Lock()
	if last, seen := s.rxLast[ssrc]; seen && index <= last {
		s.mu.Unlock()
		return nil, fmt.Errorf("srtp: SRTCP index %d for SSRC %08x replays or precedes the last accepted %d", index, ssrc, last)
	}
	s.mu.Unlock()

	nonce := s.nonce(ssrc, index)
	aad := make([]byte, 0, headerLen+4)
	aad = append(aad, packet[:headerLen]...)
	aad = append(aad, trailer...)
	ciphertext := packet[headerLen : mkiStart-4]
	plain, err := s.aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, errors.New("srtp: SRTCP AEAD authentication failed")
	}
	s.mu.Lock()
	s.rxLast[ssrc] = index
	s.rxSeen[ssrc] = true
	s.mu.Unlock()

	out := append([]byte(nil), packet[:headerLen]...)
	return append(out, plain...), nil
}

// nonce forms the 12-octet AEAD IV (RFC 7714 §9.1): two zero octets,
// the 4-octet SSRC, two more zero octets, then the 4-octet SRTCP
// index with the E-bit forced to zero (it is not part of the nonce),
// all XORed with the session salt.
func (s *SRTCPGCM) nonce(ssrc, index uint32) []byte {
	nonce := make([]byte, gcmMasterSaltLen)
	binary.BigEndian.PutUint32(nonce[2:6], ssrc)
	binary.BigEndian.PutUint32(nonce[8:12], index&^eBit)
	for i := range nonce {
		nonce[i] ^= s.salt[i]
	}
	return nonce
}
