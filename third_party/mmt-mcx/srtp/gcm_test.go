// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package srtp

import (
	"bytes"
	"testing"
)

func TestGCMRFC7714Vector(t *testing.T) {
	// RFC 7714 section 16.1.1 supplies session material directly.
	key := mustHex("000102030405060708090a0b0c0d0e0f")
	salt := mustHex("517569642070726f2071756f")
	plain := mustHex("8040f17b8041f8d35501a0b247616c6c696120657374206f6d6e69732064697669736120696e207061727465732074726573")
	want := mustHex("8040f17b8041f8d35501a0b2f24de3a3fb34de6cacba861c9d7e4bcabe633bd50d294e6f42a5f47a51c7d19b36de3adf8833899d7f27beb16a9152cf765ee4390cce")
	s, err := newGCMWithSessionKeys(key, salt, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Protect(plain, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("RFC 7714 protected packet = %x, want %x", got, want)
	}
	recovered, err := s.Unprotect(want, 0)
	if err != nil || !bytes.Equal(recovered, plain) {
		t.Fatalf("RFC 7714 unprotect = %x, %v", recovered, err)
	}
}

func TestGCMRoundTripMKIAndTamper(t *testing.T) {
	s, err := NewGCM(sequenceBytes(0, 16), sequenceBytes(16, 12), mustHex("01234567000b057a"))
	if err != nil {
		t.Fatal(err)
	}
	plain := rtpPacket(7, 0x01020304, []byte("protected MCVideo payload"))
	protected, err := s.Protect(plain, 1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Unprotect(protected, 1)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("round trip = %x, %v", got, err)
	}
	if _, err := s.Protect(plain, 1); err == nil {
		t.Fatal("duplicate SSRC/ROC/SEQ nonce was accepted")
	}
	otherSSRC := rtpPacket(7, 0x01020305, []byte("independent sender"))
	if _, err := s.Protect(otherSSRC, 1); err != nil {
		t.Fatalf("independent SSRC was rejected: %v", err)
	}
	bad := append([]byte(nil), protected...)
	bad[rtpHeaderLen] ^= 1
	if _, err := s.Unprotect(bad, 1); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	bad = append([]byte(nil), protected...)
	bad[len(bad)-1] ^= 1
	if _, err := s.Unprotect(bad, 1); err == nil {
		t.Fatal("wrong MKI accepted")
	}
	if _, err := s.Unprotect(protected, 0); err == nil {
		t.Fatal("wrong ROC accepted")
	}
}

func sequenceBytes(start, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(start + i)
	}
	return b
}
