// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package srtp

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// TestKeyDerivationRFC3711 verifies the AES-CM key derivation against
// the known-answer test vectors in RFC 3711 Appendix B.3 (master key
// E1F9…4139, master salt 0EC6…E6): the session encryption key, salt,
// and auth key. Matching these fixes the KDF exactly.
func TestKeyDerivationRFC3711(t *testing.T) {
	mk := mustHex("e1f97a0d3e018be0d64fa32c06de4139")
	ms := mustHex("0ec675ad498afeebb6960b3aabe6")

	if got, want := deriveKey(mk, ms, labelEncr, 16), mustHex("c61e7a93744f39ee10734afe3ff7a087"); !bytes.Equal(got, want) {
		t.Fatalf("session enc key = %x, want %x", got, want)
	}
	if got, want := deriveKey(mk, ms, labelSalt, 14), mustHex("30cbbc08863d8c85d49db34a9ae1"); !bytes.Equal(got, want) {
		t.Fatalf("session salt = %x, want %x", got, want)
	}
	if got, want := deriveKey(mk, ms, labelAuth, 20), mustHex("cebe321f6ff7716b6fd4ab49af256a156d38baa4"); !bytes.Equal(got, want) {
		t.Fatalf("session auth key = %x, want %x", got, want)
	}
}

// rtpPacket builds a minimal 12-byte-header RTP packet.
func rtpPacket(seq uint16, ssrc uint32, payload []byte) []byte {
	p := make([]byte, rtpHeaderLen+len(payload))
	p[0] = 0x80 // version 2
	p[1] = 96   // dynamic PT
	binary.BigEndian.PutUint16(p[2:], seq)
	binary.BigEndian.PutUint32(p[4:], 0x11223344) // timestamp
	binary.BigEndian.PutUint32(p[8:], ssrc)
	copy(p[rtpHeaderLen:], payload)
	return p
}

// TestProtectUnprotectRoundTrip — protect then unprotect recovers the
// plaintext; the SRTP packet is longer (auth tag) and the payload is
// actually encrypted (differs from plaintext); a tampered packet or
// wrong ROC fails closed.
func TestProtectUnprotectRoundTrip(t *testing.T) {
	s, err := NewSession(mustHex("e1f97a0d3e018be0d64fa32c06de4139"), mustHex("0ec675ad498afeebb6960b3aabe6"))
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	plain := rtpPacket(1234, 0xcafebabe, []byte("mission-critical audio frame"))

	prot, err := s.Protect(plain, 0)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}
	if len(prot) != len(plain)+authTagLen {
		t.Fatalf("protected len = %d, want %d", len(prot), len(plain)+authTagLen)
	}
	if bytes.Equal(prot[rtpHeaderLen:len(plain)], plain[rtpHeaderLen:]) {
		t.Fatalf("payload not encrypted")
	}
	if !bytes.Equal(prot[:rtpHeaderLen], plain[:rtpHeaderLen]) {
		t.Fatalf("header must stay in the clear (authenticated, not encrypted)")
	}

	got, err := s.Unprotect(prot, 0)
	if err != nil {
		t.Fatalf("Unprotect: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip = %x, want %x", got, plain)
	}

	// Tampered payload → auth failure.
	bad := append([]byte(nil), prot...)
	bad[rtpHeaderLen] ^= 0xFF
	if _, err := s.Unprotect(bad, 0); err == nil {
		t.Fatalf("tampered packet must fail authentication")
	}
	// Wrong ROC → auth failure (index mismatch).
	if _, err := s.Unprotect(prot, 1); err == nil {
		t.Fatalf("wrong ROC must fail authentication")
	}
}

// TestRolloverCounter — the same sequence number under different ROCs
// produces different ciphertext (the 48-bit index prevents keystream
// reuse across a SEQ wrap, RFC 3711 §3.3.1).
func TestRolloverCounter(t *testing.T) {
	s, _ := NewSession(make([]byte, 16), make([]byte, 14))
	pkt := rtpPacket(7, 0x01020304, []byte("frame-0123456789"))
	a, _ := s.Protect(pkt, 0)
	b, _ := s.Protect(pkt, 1)
	if bytes.Equal(a[rtpHeaderLen:], b[rtpHeaderLen:]) {
		t.Fatalf("same SEQ under different ROC must not reuse keystream")
	}
}
