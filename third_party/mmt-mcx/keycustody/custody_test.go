// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package keycustody

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func testSealer(t *testing.T) *AESGCMSealer {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	sealer, err := NewAESGCMSealer("test", key)
	if err != nil {
		t.Fatal(err)
	}
	return sealer
}

func TestAESGCMSealerBindsContext(t *testing.T) {
	sealer := testSealer(t)
	sealed, err := sealer.Seal(context.Background(), "root", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := sealer.Open(context.Background(), "root", sealed)
	if err != nil || !bytes.Equal(got, []byte("secret")) {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := sealer.Open(context.Background(), "other", sealed); err == nil {
		t.Fatal("wrong context opened")
	}
}

func TestPersistentRootsAndAtomicRotation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "private", "kms-custody.json")
	store, first, err := OpenOrCreate(ctx, path, testSealer(t), true, now, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	firstECCSI := append([]byte(nil), first.ECCSIKSAK...)
	firstSAKKE := append([]byte(nil), first.SAKKEMaster...)
	firstTrK, err := first.ActiveTransportKey(now)
	if err != nil {
		t.Fatal(err)
	}
	wipeMaterial(first)

	_, loaded, err := OpenOrCreate(ctx, path, testSealer(t), false, now.Add(time.Hour), 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(firstECCSI, loaded.ECCSIKSAK) || !bytes.Equal(firstSAKKE, loaded.SAKKEMaster) {
		t.Fatal("root keys changed across restart")
	}
	wipeMaterial(loaded)

	rotateAt := now.Add(24 * time.Hour)
	next, material, err := store.RotateTransportKey(ctx, rotateAt, 30*24*time.Hour, 48*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if next.Name == firstTrK.Name || bytes.Equal(next.Key, firstTrK.Key) {
		t.Fatal("rotation reused TrK")
	}
	active, err := material.ActiveTransportKey(rotateAt)
	if err != nil || active.Name != next.Name {
		t.Fatalf("active=%s err=%v", active.Name, err)
	}
	if len(material.TransportKeys) != 2 || !material.TransportKeys[0].RetainUntil.Equal(rotateAt.Add(48*time.Hour)) {
		t.Fatalf("rotation history=%#v", material.TransportKeys)
	}
	wipeMaterial(material)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// POSIX only: Windows reports 0666 for every file, so asserting the mode
	// there would fail on a correct implementation.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("custody mode=%o", info.Mode().Perm())
	}
}

func TestRecipientSealedProvisioningContainsNoPlainKey(t *testing.T) {
	now := time.Now().UTC()
	key, err := generateTransportKey(now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	env, err := SealTransportKey(context.Background(), key, testSealer(t), now)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains([]byte(env.Ciphertext), key.Key) {
		t.Fatal("provisioning envelope contains clear TrK")
	}
	opened, err := OpenTransportKey(context.Background(), env, testSealer(t))
	if err != nil || opened.Name != key.Name || !bytes.Equal(opened.Key, key.Key) {
		t.Fatalf("opened=%#v err=%v", opened, err)
	}
	path := filepath.Join(t.TempDir(), "private", "trk.json")
	if err := WriteProvisioningEnvelope(path, env); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, key.Key) {
		t.Fatal("provisioning file contains clear TrK")
	}
	fromDisk, err := ReadProvisioningEnvelope(path)
	if err != nil {
		t.Fatal(err)
	}
	openedFromDisk, err := OpenTransportKey(context.Background(), fromDisk, testSealer(t))
	if err != nil || !bytes.Equal(openedFromDisk.Key, key.Key) {
		t.Fatalf("opened disk envelope=%#v err=%v", openedFromDisk, err)
	}
	if err := WriteProvisioningEnvelope(path, env); err == nil {
		t.Fatal("provisioning file overwrite was allowed")
	}
}
