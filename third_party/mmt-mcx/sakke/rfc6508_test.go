// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sakke

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNativeAppendixAKnownAnswer(t *testing.T) {
	p := NewNativeKEM()
	h, err := p.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.Implementation != "MMT pure-Go RFC 6508" || h.ParameterSet != ParameterSet1 || !h.RFC6508AppendixA {
		t.Fatalf("unexpected health: %+v", h)
	}
	enc, err := p.Encapsulate(context.Background(), rfcPublicKey, rfcIdentity, rfcSSV)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(enc.EncryptedSSV, rfcEncryptedSSV) || !bytes.Equal(enc.Auth, rfcAuth) {
		t.Fatal("RFC 6508 Appendix A encapsulation mismatch")
	}
	ssv, err := p.Derive(context.Background(), rfcPublicKey, rfcRSK, rfcIdentity, rfcEncryptedSSV, rfcAuth)
	if err != nil {
		t.Fatal(err)
	}
	defer wipeBytes(ssv)
	if !bytes.Equal(ssv, rfcSSV) {
		t.Fatalf("derived SSV %x, want %x", ssv, rfcSSV)
	}
}

func TestNativeKMSAppendixAKeyMaterial(t *testing.T) {
	z := fixedBytes(hexInteger("AFF429D35F84B110D094803B3595A6E2998BC99F"), masterSecretSize)
	p, err := NewNativeProvider(z)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := p.PublicKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pub, rfcPublicKey) {
		t.Fatal("RFC 6508 Appendix A public key mismatch")
	}
	rsk, err := p.IssueRSK(context.Background(), rfcIdentity)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rsk, rfcRSK) {
		t.Fatal("RFC 6508 Appendix A RSK mismatch")
	}
}

func TestNativeGeneratedKeyRoundTripAndTamper(t *testing.T) {
	secret, err := GenerateMasterSecret()
	if err != nil {
		t.Fatal(err)
	}
	defer wipeBytes(secret)
	p, err := NewNativeProvider(secret)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := p.PublicKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rsk, err := p.IssueRSK(context.Background(), rfcIdentity)
	if err != nil {
		t.Fatal(err)
	}
	ssv := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	enc, err := p.Encapsulate(context.Background(), pub, rfcIdentity, ssv)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Derive(context.Background(), pub, rsk, rfcIdentity, enc.EncryptedSSV, enc.Auth)
	if err != nil || !bytes.Equal(got, ssv) {
		t.Fatalf("round trip: %x, %v", got, err)
	}
	wipeBytes(got)
	tampered := append([]byte(nil), enc.EncryptedSSV...)
	tampered[0] ^= 0x80
	if _, err := p.Derive(context.Background(), pub, rsk, rfcIdentity, tampered, enc.Auth); err == nil {
		t.Fatal("tampered encapsulated SSV was accepted")
	}
}

func TestNativeKeyFileLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kms-sakke.key")
	if err := WriteNewMasterSecret(path); err != nil {
		t.Fatal(err)
	}
	if err := WriteNewMasterSecret(path); err == nil {
		t.Fatal("key generator overwrote an existing master secret")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != masterSecretSize {
		t.Fatalf("unexpected key file size: %d", info.Size())
	}
	if runtime.GOOS == "windows" {
		if _, err := LoadNativeProvider(path); err == nil {
			t.Fatal("Windows key file without an explicitly verified restrictive DACL was accepted")
		}
		return
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("unexpected key file mode: %04o", info.Mode().Perm())
	}
	if _, err := LoadNativeProvider(path); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "kms-sakke-link.key")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadNativeProvider(link); err == nil {
		t.Fatal("symbolic link was accepted as a master key file")
	}
}

func FuzzParsePoint(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x04})
	f.Add(append([]byte(nil), rfcPublicKey...))
	f.Add(append([]byte(nil), rfcRSK...))
	f.Fuzz(func(t *testing.T, encoded []byte) {
		p, err := parsePoint("fuzz point", encoded)
		if err != nil {
			return
		}
		if !bytes.Equal(encodePoint(p), encoded) {
			t.Fatal("accepted point did not round-trip canonically")
		}
	})
}
