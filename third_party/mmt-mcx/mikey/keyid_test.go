// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"bytes"
	"testing"
)

func TestKeyID_PurposeTagAndRandom(t *testing.T) {
	for _, p := range []Purpose{PurposeGMK, PurposePCK, PurposeCSK, PurposeSPK, PurposeMKFC, PurposeMSCCK, PurposeMuSiK} {
		k, err := NewKeyID(p, bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff}))
		if err != nil {
			t.Fatal(err)
		}
		if k.Purpose() != p {
			t.Fatalf("purpose = %s, want %s", k.Purpose(), p)
		}
		if k.Random() != 0x0fffffff {
			t.Fatalf("random part = %#x, want the 28 low bits", k.Random())
		}
		back, err := KeyIDFromBytes(k.Bytes())
		if err != nil || back != k {
			t.Fatalf("round trip %v %v", back, err)
		}
	}
	if _, err := NewKeyID(Purpose(7), nil); err == nil {
		t.Fatal("purpose 7 is undefined in Table G-1 and must be rejected")
	}
	if _, err := KeyIDFromBytes([]byte{1, 2, 3}); err == nil {
		t.Fatal("3-octet key id must be rejected")
	}
}
