// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/makemytechnology/mmt-mcx/sakke"
)

func TestLoadSRTPKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "srtp.json")
	valid := []byte(`{"masterKeyHex":"e1f97a0d3e018be0d64fa32c06de4139","masterSaltHex":"0ec675ad498afeebb6960b3aabe6"}`)
	if err := os.WriteFile(path, valid, 0o600); err != nil {
		t.Fatal(err)
	}
	material, err := loadSRTPKeyFile(context.Background(), path)
	if err != nil {
		t.Fatalf("load valid SRTP material: %v", err)
	}
	if material.profile != profileAESCM || !bytes.Equal(material.masterKey, []byte{0xe1, 0xf9, 0x7a, 0x0d, 0x3e, 0x01, 0x8b, 0xe0, 0xd6, 0x4f, 0xa3, 0x2c, 0x06, 0xde, 0x41, 0x39}) || len(material.masterSalt) != 14 {
		t.Fatalf("decoded material has profile=%s key=%x salt=%x", material.profile, material.masterKey, material.masterSalt)
	}

	if err := os.WriteFile(path, []byte(`{"masterKeyHex":"00","masterSaltHex":"00"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSRTPKeyFile(context.Background(), path); err == nil {
		t.Fatal("short SRTP key/salt were accepted")
	}
}

func TestLoadDerivedPrivateSRTPMaterial(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pck.json")
	provisioning := []byte(`{
  "profile":"AEAD_AES_128_GCM",
  "authenticatedProvisioning":true,
  "trafficKeyType":"PCK",
  "trafficKeyHex":"000102030405060708090a0b0c0d0e0f",
  "keyIdHex":"1a2b3c4d",
  "randHex":"00112233445566778899aabbccddeeff",
  "csId":2
}`)
	if err := os.WriteFile(path, provisioning, 0o600); err != nil {
		t.Fatal(err)
	}
	material, err := loadSRTPKeyFile(context.Background(), path)
	if err != nil {
		t.Fatalf("load PCK material: %v", err)
	}
	if material.profile != profileAESGCM || len(material.masterKey) != 16 || len(material.masterSalt) != 12 || !bytes.Equal(material.mki, []byte{0x1a, 0x2b, 0x3c, 0x4d}) {
		t.Fatalf("unexpected derived material: %#v", material)
	}
	protector, err := material.newProtector()
	if err != nil {
		t.Fatal(err)
	}
	sameProtector, err := material.newProtector()
	if err != nil || protector != sameProtector {
		t.Fatalf("SRTP protector must be shared across streams to detect SSRC/nonce reuse")
	}
	rtp := []byte{0x80, 0x61, 0, 1, 0, 0, 0, 1, 1, 2, 3, 4, 0xaa}
	protected, err := protector.Protect(rtp, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(protected) != len(rtp)+16+4 {
		t.Fatalf("protected packet length=%d, want %d", len(protected), len(rtp)+20)
	}
}

func TestLoadSAKKEGroupSRTPMaterial(t *testing.T) {
	secret, err := sakke.GenerateMasterSecret()
	if err != nil {
		t.Fatal(err)
	}
	defer zero(secret)
	p, err := sakke.NewNativeProvider(secret)
	if err != nil {
		t.Fatal(err)
	}
	identity := []byte("camera-01@mcvideo.example;period=1")
	ssv := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	publicKey, err := p.PublicKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rsk, err := p.IssueRSK(context.Background(), identity)
	if err != nil {
		t.Fatal(err)
	}
	defer zero(rsk)
	enc, err := p.Encapsulate(context.Background(), publicKey, identity, ssv)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "gmk-sakke.json")
	provisioning := []byte(`{
  "authenticatedProvisioning":true,
  "trafficKeyType":"GMK",
  "keyIdHex":"01234567",
  "randHex":"00112233445566778899aabbccddeeff",
  "csId":5,
  "senderMCXId":"camera-01@mcvideo.example",
  "sakke":{
    "publicKeyHex":"` + hex.EncodeToString(publicKey) + `",
    "rskHex":"` + hex.EncodeToString(rsk) + `",
    "identityHex":"` + hex.EncodeToString(identity) + `",
    "encapsulatedSSVHex":"` + hex.EncodeToString(enc.EncryptedSSV) + `",
    "authHex":"` + hex.EncodeToString(enc.Auth) + `"
  }
}`)
	if err := os.WriteFile(path, provisioning, 0o600); err != nil {
		t.Fatal(err)
	}
	material, err := loadSRTPKeyFile(context.Background(), path)
	if err != nil {
		t.Fatalf("load native SAKKE GMK material: %v", err)
	}
	if material.profile != profileAESGCM || len(material.mki) != 8 {
		t.Fatalf("unexpected SAKKE-derived material: %#v", material)
	}
	protector, err := material.newProtector()
	if err != nil {
		t.Fatal(err)
	}
	rtp := []byte{0x80, 0x61, 0, 1, 0, 0, 0, 1, 1, 2, 3, 4, 0xaa}
	if _, err := protector.Protect(rtp, 0); err != nil {
		t.Fatalf("protect RTP with SAKKE-derived SRTP material: %v", err)
	}
}

func TestDerivedMaterialRequiresAuthenticatedProvisioning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unauthenticated.json")
	if err := os.WriteFile(path, []byte(`{"trafficKeyType":"PCK"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSRTPKeyFile(context.Background(), path); err == nil {
		t.Fatal("unauthenticated GMK/PCK provisioning was accepted")
	}
}

func TestSRTPProvisioningRejectsUnknownAndMixedFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ambiguous.json")
	unknown := []byte(`{"masterKeyHex":"e1f97a0d3e018be0d64fa32c06de4139","masterSaltHex":"0ec675ad498afeebb6960b3aabe6","typo":true}`)
	if err := os.WriteFile(path, unknown, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSRTPKeyFile(context.Background(), path); err == nil {
		t.Fatal("unknown provisioning field was accepted")
	}
	mixed := []byte(`{"masterKeyHex":"e1f97a0d3e018be0d64fa32c06de4139","masterSaltHex":"0ec675ad498afeebb6960b3aabe6","trafficKeyType":"PCK"}`)
	if err := os.WriteFile(path, mixed, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSRTPKeyFile(context.Background(), path); err == nil {
		t.Fatal("mixed legacy and GMK/PCK provisioning was accepted")
	}
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
