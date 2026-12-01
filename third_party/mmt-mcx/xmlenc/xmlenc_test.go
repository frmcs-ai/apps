// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xmlenc

import (
	"bytes"
	"encoding/hex"
	"encoding/xml"
	"strings"
	"testing"
)

// TestAESKW_RFC3394_Vector validates the Wrap / Unwrap implementation
// against the canonical RFC 3394 §4.3 test vector (256-bit KEK
// wrapping 128-bit key, and wrapping 192-bit key; we test the 128
// bit one).
func TestAESKW_RFC3394_Vector(t *testing.T) {
	kek, _ := hex.DecodeString("000102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F")
	plaintext, _ := hex.DecodeString("00112233445566778899AABBCCDDEEFF")
	want, _ := hex.DecodeString("64E8C3F9CE0F5BA263E9777905818A2A93C8191E7D6E8AE7")

	got, err := WrapKey(plaintext, kek)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("wrap mismatch\n got  %x\n want %x", got, want)
	}

	recovered, err := UnwrapKey(got, kek)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recovered, plaintext) {
		t.Fatalf("unwrap mismatch\n got  %x\n want %x", recovered, plaintext)
	}
}

func TestAESKW_RFC3394_192bitKey_256bitKEK(t *testing.T) {
	// §4.3 — 192-bit key with 256-bit KEK.
	kek, _ := hex.DecodeString("000102030405060708090A0B0C0D0E0F101112131415161718191A1B1C1D1E1F")
	plaintext, _ := hex.DecodeString("00112233445566778899AABBCCDDEEFF0001020304050607")
	want, _ := hex.DecodeString("A8F9BC1612C68B3FF6E6F4FBE30E71E4769C8B80A32CB8958CD5D17D6B254DA1")

	got, err := WrapKey(plaintext, kek)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("wrap mismatch\n got  %x\n want %x", got, want)
	}
}

func TestAESKW_Tamper(t *testing.T) {
	kek := make([]byte, 32)
	plaintext := []byte("sixteen-byte-key")
	wrapped, err := WrapKey(plaintext, kek)
	if err != nil {
		t.Fatal(err)
	}
	wrapped[5] ^= 0x01
	if _, err := UnwrapKey(wrapped, kek); err == nil {
		t.Fatal("expected integrity error on tampered ciphertext")
	}
}

func TestEncryptedKey_Roundtrip(t *testing.T) {
	kek := make([]byte, 32)
	for i := range kek {
		kek[i] = byte(i)
	}
	plaintext := []byte("0123456789abcdef") // 16 bytes

	ek, err := WrapEncryptedKey(plaintext, kek, "tk.12.user@example.org", "tk.13.user@example.org")
	if err != nil {
		t.Fatal(err)
	}
	b, err := xml.Marshal(ek)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `Algorithm="http://www.w3.org/2001/04/xmlenc#kw-aes256"`) {
		t.Fatalf("missing algorithm: %s", b)
	}
	if !strings.Contains(string(b), `<CarriedKeyName>tk.13.user@example.org</CarriedKeyName>`) {
		t.Fatalf("missing CarriedKeyName: %s", b)
	}

	var back EncryptedKey
	if err := xml.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	recovered, err := back.Unwrap(kek)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recovered, plaintext) {
		t.Fatalf("unwrap roundtrip mismatch")
	}
}

func TestEncryptedKey_WrongKEK(t *testing.T) {
	kek := make([]byte, 32)
	plaintext := make([]byte, 16)
	ek, err := WrapEncryptedKey(plaintext, kek, "k1", "k2")
	if err != nil {
		t.Fatal(err)
	}
	wrongKEK := make([]byte, 32)
	wrongKEK[0] = 0xff
	if _, err := ek.Unwrap(wrongKEK); err == nil {
		t.Fatal("expected unwrap failure with wrong KEK")
	}
}

func TestAES128GCM_Roundtrip(t *testing.T) {
	key := []byte("sixteen-byte-key")
	plaintext := []byte("<KmsMessage><KmsInit Version='1.0.0'/></KmsMessage>")

	ed, err := EncryptContent(plaintext, key, "content-key-1")
	if err != nil {
		t.Fatal(err)
	}
	if ed.EncryptionMethod.Algorithm != AlgAES128GCM {
		t.Fatalf("algorithm: %q", ed.EncryptionMethod.Algorithm)
	}
	recovered, err := ed.DecryptContent(key)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recovered, plaintext) {
		t.Fatalf("roundtrip mismatch")
	}
}

func TestAES128GCM_WrongKey(t *testing.T) {
	key1 := []byte("sixteen-byte-key")
	key2 := []byte("another-16-byte!")
	ed, err := EncryptContent([]byte("x"), key1, "k")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ed.DecryptContent(key2); err == nil {
		t.Fatal("expected decrypt failure with wrong key")
	}
}
