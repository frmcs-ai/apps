// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestPrivateMediaKDF(t *testing.T) {
	pck := sequence(0, 16)
	pckID := mustHex("1a2b3c4d")
	rand := sequence(16, 16)
	got, err := DerivePrivate(pck, pckID, rand, 2)
	if err != nil {
		t.Fatal(err)
	}
	assertBytes(t, "master key", got.MasterKey, mustHex("d7c22a3ddfe8b53ea38516dda86428b0"))
	assertBytes(t, "master salt", got.MasterSalt, mustHex("1b4274e8098ff15d5342756e"))
	assertBytes(t, "MKI", got.MKI, pckID)
}

func TestGroupMediaKDFAndGUKID(t *testing.T) {
	gmk := sequence(0, 16)
	gmkID := mustHex("01234567")
	rand := sequence(16, 16)
	guk, err := GUKID(gmk, gmkID, "sip:driver@example.org")
	if err != nil {
		t.Fatal(err)
	}
	assertBytes(t, "GUK-ID", guk, mustHex("000b057a"))
	got, err := DeriveGroup(gmk, gmkID, rand, 5, "sip:driver@example.org")
	if err != nil {
		t.Fatal(err)
	}
	assertBytes(t, "master key", got.MasterKey, mustHex("4f19c381d7490c49c364609557a51e96"))
	assertBytes(t, "master salt", got.MasterSalt, mustHex("5811de8518ba6cb86b5d7c1e"))
	assertBytes(t, "MKI", got.MKI, mustHex("01234567000b057a"))
}

func TestMediaKDFRejectsWrongPurposeAndCSID(t *testing.T) {
	key, rand := make([]byte, 16), make([]byte, 16)
	if _, err := DerivePrivate(key, mustHex("01234567"), rand, 0); err == nil {
		t.Fatal("GMK purpose tag accepted as PCK")
	}
	if _, err := DeriveGroup(key, mustHex("01234567"), rand, 3, "id"); err == nil {
		t.Fatal("private CS-ID accepted for a group")
	}
}

func sequence(start, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(start + i)
	}
	return b
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func assertBytes(t *testing.T, label string, got, want []byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Fatalf("%s = %x, want %x", label, got, want)
	}
}
