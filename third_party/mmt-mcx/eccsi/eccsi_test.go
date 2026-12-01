// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package eccsi

import (
	"bytes"
	"crypto/rand"
	"testing"
)

func TestECCSI_Roundtrip(t *testing.T) {
	kms, err := GenerateKMSKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	user, err := IssueUserKey(kms, []byte("sip:driver@mcptt.example.org;period=1514"), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	msg := []byte("SIP INVITE sip:dispatch@mcptt.example.org SIP/2.0")
	sig, err := Sign(user, kms.KPAK, msg, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(user.Identifier, kms.KPAK, msg, sig); err != nil {
		t.Fatalf("verify: %v", err)
	}
}

func TestECCSI_TamperMessage(t *testing.T) {
	kms, _ := GenerateKMSKey(rand.Reader)
	user, _ := IssueUserKey(kms, []byte("id"), rand.Reader)
	sig, _ := Sign(user, kms.KPAK, []byte("ok"), rand.Reader)
	if err := Verify(user.Identifier, kms.KPAK, []byte("not ok"), sig); err == nil {
		t.Fatal("expected verification to fail on tampered message")
	}
}

func TestECCSI_TamperIdentifier(t *testing.T) {
	kms, _ := GenerateKMSKey(rand.Reader)
	user, _ := IssueUserKey(kms, []byte("id1"), rand.Reader)
	sig, _ := Sign(user, kms.KPAK, []byte("m"), rand.Reader)
	if err := Verify([]byte("id2"), kms.KPAK, []byte("m"), sig); err == nil {
		t.Fatal("expected verification to fail on swapped identifier")
	}
}

func TestECCSI_WrongKPAK(t *testing.T) {
	kms1, _ := GenerateKMSKey(rand.Reader)
	kms2, _ := GenerateKMSKey(rand.Reader)
	user, _ := IssueUserKey(kms1, []byte("id"), rand.Reader)
	sig, _ := Sign(user, kms1.KPAK, []byte("m"), rand.Reader)
	if err := Verify(user.Identifier, kms2.KPAK, []byte("m"), sig); err == nil {
		t.Fatal("expected verification to fail with wrong KPAK")
	}
}

func TestPoint_Roundtrip(t *testing.T) {
	kms, _ := GenerateKMSKey(rand.Reader)
	enc := kms.KPAK.Bytes()
	back, err := ParsePoint(enc)
	if err != nil {
		t.Fatal(err)
	}
	if back.X.Cmp(kms.KPAK.X) != 0 || back.Y.Cmp(kms.KPAK.Y) != 0 {
		t.Fatal("point roundtrip mismatch")
	}
}

func TestPersistentKMSKeyRoundTrip(t *testing.T) {
	kms, err := GenerateKMSKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := kms.SecretBytes()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := NewKMSKeyFromSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	if restored.KSAK.Cmp(kms.KSAK) != 0 || !bytes.Equal(restored.KPAK.Bytes(), kms.KPAK.Bytes()) {
		t.Fatal("persistent ECCSI root changed")
	}
	secret[0] ^= 0xff
	if restored.KSAK.Cmp(kms.KSAK) != 0 {
		t.Fatal("restored root aliases serialized bytes")
	}
}
