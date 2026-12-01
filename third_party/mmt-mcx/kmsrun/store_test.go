// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsrun

import (
	"bytes"
	"context"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/sakke"
)

type testSAKKEProvider struct{}

func (testSAKKEProvider) Health(context.Context) (sakke.Health, error) {
	return sakke.Health{Implementation: "provider-test-double", Version: "test", ParameterSet: 1, RFC6508AppendixA: true}, nil
}
func (testSAKKEProvider) PublicKey(context.Context) ([]byte, error) {
	return testSAKKEPoint(0x11), nil
}
func (testSAKKEProvider) IssueRSK(context.Context, []byte) ([]byte, error) {
	return testSAKKEPoint(0x22), nil
}
func testSAKKEPoint(marker byte) []byte {
	p := append([]byte{0x04}, make([]byte, sakke.RawPointSize-1)...)
	p[1] = marker
	return p
}

func TestStore_ProvisionUser_WithTrK(t *testing.T) {
	trk := make([]byte, 32)
	for i := range trk {
		trk[i] = byte(i)
	}
	st, err := newStore(context.Background(), "kms.test", trk, "tk.test", testSAKKEProvider{})
	if err != nil {
		t.Fatal(err)
	}

	// Root cert must carry the real ECCSI KPAK, not "00".
	if st.rootCert.PubAuthKey == "00" {
		t.Fatal("PubAuthKey should be the KPAK hex, not placeholder")
	}
	if st.rootCert.PubEncKey == "" || st.rootCert.PubEncKey == "00" {
		t.Fatal("PubEncKey should be the provider's Parameter Set 1 Z_T")
	}
	kpakDER, err := hex.DecodeString(st.rootCert.PubAuthKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eccsi.ParsePoint(kpakDER); err != nil {
		t.Fatalf("KPAK is not a valid P-256 point: %v", err)
	}

	// Provision a user — all three key slots populated + wrapped.
	user := "sip:driver@mcptt.test"
	set, err := st.provisionUser(user)
	if err != nil {
		t.Fatal(err)
	}
	if set.UserSigningKeySSK == nil || set.UserSigningKeySSK.EncryptedKey == nil {
		t.Fatal("UserSigningKeySSK missing")
	}
	if set.UserPubTokenPVT == nil || set.UserPubTokenPVT.EncryptedKey == nil {
		t.Fatal("UserPubTokenPVT missing")
	}
	if set.UserDecryptKey == nil || set.UserDecryptKey.EncryptedKey == nil {
		t.Fatal("UserDecryptKey missing")
	}
	rskPlain, err := set.UserDecryptKey.EncryptedKey.Unwrap(trk)
	if err != nil {
		t.Fatalf("unwrap RSK: %v", err)
	}
	if len(rskPlain) != 264 {
		t.Fatalf("wrapped RSK plaintext length = %d, want 264", len(rskPlain))
	}
	if err := sakke.ValidateRawPoint("RSK", rskPlain[:sakke.RawPointSize]); err != nil || rskPlain[1] != 0x22 {
		t.Fatalf("provider RSK invalid: %v", err)
	}

	// Unwrap SSK and verify it's a valid scalar < n.
	sskPlain, err := set.UserSigningKeySSK.EncryptedKey.Unwrap(trk)
	if err != nil {
		t.Fatalf("unwrap SSK: %v", err)
	}
	if len(sskPlain) != 32 {
		t.Fatalf("SSK length: %d", len(sskPlain))
	}
	ssk := new(big.Int).SetBytes(sskPlain)
	n := elliptic.P256().Params().N
	if ssk.Sign() == 0 || ssk.Cmp(n) >= 0 {
		t.Fatal("SSK must be in [1, n-1]")
	}

	// Unwrap PVT (first 65 bytes = SEC1 uncompressed P-256 point).
	pvtPlain, err := set.UserPubTokenPVT.EncryptedKey.Unwrap(trk)
	if err != nil {
		t.Fatalf("unwrap PVT: %v", err)
	}
	pvt, err := eccsi.ParsePoint(pvtPlain[:65])
	if err != nil {
		t.Fatalf("PVT parse: %v", err)
	}

	// End-to-end ECCSI: sign a message with (SSK, PVT, identifier)
	// against KPAK; verify must succeed.
	// The KMS binds the keys to the F.2.1.1 UID it reports in UserID
	// (base64); a client signs and is keyed as that identity.
	uid, err := base64.StdEncoding.DecodeString(set.UserID)
	if err != nil || len(uid) != 32 {
		t.Fatalf("UserID is not a base64 256-bit UID: %v", err)
	}
	userKey := &eccsi.UserKeyPair{
		Identifier: uid,
		SSK:        ssk,
		PVT:        pvt,
	}
	kpak, _ := eccsi.ParsePoint(kpakDER)
	sig, err := eccsi.Sign(userKey, kpak, []byte("sign me"), nil)
	if err != nil {
		t.Fatalf("ECCSI sign: %v", err)
	}
	if err := eccsi.Verify(userKey.Identifier, kpak, []byte("sign me"), sig); err != nil {
		t.Fatalf("ECCSI verify: %v", err)
	}
}

func TestStore_ProvisionUser_NoTrK(t *testing.T) {
	st, err := newStore(context.Background(), "kms.test", nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	set, err := st.provisionUser("user@test")
	if err != nil {
		t.Fatal(err)
	}
	// Without TrK the key slots stay nil (by design — no wrapping
	// possible, and emitting unwrapped keys would be a spec violation).
	if set.UserSigningKeySSK != nil || set.UserPubTokenPVT != nil || set.UserDecryptKey != nil {
		t.Fatal("no-TrK store must not emit key material")
	}
	if st.rootCert.PubEncKey != "" {
		t.Fatal("KMS without a SAKKE provider must not publish a placeholder Z_T")
	}
}

func toDecString(n int) string {
	return (&big.Int{}).SetInt64(int64(n)).String()
}

func TestStoreNativeSAKKEInteroperability(t *testing.T) {
	secret, err := sakke.GenerateMasterSecret()
	if err != nil {
		t.Fatal(err)
	}
	defer clearBytes(secret)
	provider, err := sakke.NewNativeProvider(secret)
	if err != nil {
		t.Fatal(err)
	}
	trk := make([]byte, 32)
	for i := range trk {
		trk[i] = byte(i)
	}
	st, err := newStore(context.Background(), "kms.native.test", trk, "tk.native", provider)
	if err != nil {
		t.Fatal(err)
	}
	user := "sip:native-driver@mcptt.test"
	set, err := st.provisionUser(user)
	if err != nil {
		t.Fatal(err)
	}
	if set.UserDecryptKey == nil || set.UserDecryptKey.EncryptedKey == nil {
		t.Fatal("native SAKKE RSK was not provisioned")
	}
	rskPadded, err := set.UserDecryptKey.EncryptedKey.Unwrap(trk)
	if err != nil {
		t.Fatal(err)
	}
	defer clearBytes(rskPadded)
	publicKey, err := hex.DecodeString(st.rootCert.PubEncKey)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := base64.StdEncoding.DecodeString(set.UserID)
	if err != nil || len(identity) != 32 {
		t.Fatalf("UserID is not a base64 256-bit UID: %v", err)
	}
	ssv := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	enc, err := provider.Encapsulate(context.Background(), publicKey, identity, ssv)
	if err != nil {
		t.Fatal(err)
	}
	got, err := provider.Derive(context.Background(), publicKey, rskPadded[:sakke.RawPointSize], identity, enc.EncryptedSSV, enc.Auth)
	if err != nil {
		t.Fatal(err)
	}
	defer clearBytes(got)
	if !bytes.Equal(got, ssv) {
		t.Fatalf("native KMS RSK derived %x, want %x", got, ssv)
	}
}

func TestStoreCustodyFailsClosedWithoutProvisionedTrK(t *testing.T) {
	trk := make([]byte, 32)
	st, err := newStore(context.Background(), "kms.custody.test", trk, "trk-initial", nil)
	if err != nil {
		t.Fatal(err)
	}
	st.custody = "aws-kms:test"
	st.disableTransportKey()
	if _, err := st.provisionUser("sip:user@mcptt.test"); err == nil {
		t.Fatal("custody store issued credentials without a provisioned TrK")
	}
	if snapshot := st.snapshot(); snapshot["transportKeyReady"] != false {
		t.Fatalf("transport key readiness = %#v", snapshot["transportKeyReady"])
	}
}

func clearBytes(value []byte) {
	for i := range value {
		value[i] = 0
	}
}
