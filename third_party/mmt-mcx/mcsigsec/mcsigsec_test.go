// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcsigsec

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/makemytechnology/mmt-mcx/sakke"
)

// testDomain is one KMS with real RFC 6507/6508 key material, enough
// to build and authenticate genuine MIKEY-SAKKE I_MESSAGEs without a
// live KMS server — the same shape mikey's own tests use.
type testDomain struct {
	kms    mikey.KMSParams
	sakke  *sakke.NativeProvider
	eccsi  *eccsi.KMSKey
	now    time.Time
	period uint64
}

type testUser struct {
	uri    string
	signer *eccsi.UserKeyPair
	rsk    []byte
}

func newTestDomain(t *testing.T) *testDomain {
	t.Helper()
	secret, err := sakke.GenerateMasterSecret()
	if err != nil {
		t.Fatal(err)
	}
	sp, err := sakke.NewNativeProvider(secret)
	if err != nil {
		t.Fatal(err)
	}
	z, err := sp.PublicKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ek, err := eccsi.GenerateKMSKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	d := &testDomain{kms: mikey.KMSParams{URI: "kms.example.org", KPAK: ek.KPAK, Z: z, KeyPeriod: 2592000, KeyOffset: 0}, sakke: sp, eccsi: ek, now: now}
	d.period, err = mikey.KeyPeriodNo(d.kms.KeyPeriod, d.kms.KeyOffset, mikey.NTPSeconds(now))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *testDomain) provision(t *testing.T, uri string) testUser {
	t.Helper()
	uid, err := d.kms.UIDAt(uri, mikey.NTPSeconds(d.now))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := eccsi.IssueUserKey(d.eccsi, uid[:], rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsk, err := d.sakke.IssueRSK(context.Background(), uid[:])
	if err != nil {
		t.Fatal(err)
	}
	return testUser{uri: uri, signer: signer, rsk: rsk}
}

func (d *testDomain) sender(u testUser) *mikey.Sender {
	return &mikey.Sender{URI: u.uri, KMS: d.kms, Signer: u.signer, KEM: d.sakke, RNG: rand.Reader, Now: func() time.Time { return d.now }}
}

func (d *testDomain) receiver(t *testing.T, u testUser) *mikey.Receiver {
	t.Helper()
	rc, err := mikey.NewReplayCache(10 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return &mikey.Receiver{
		URI: u.uri, KMS: d.kms, RSK: u.rsk, RSKPeriod: d.period, KEM: d.sakke,
		ResolveKMS: func(uri string) (mikey.KMSParams, error) {
			if uri != d.kms.URI {
				return mikey.KMSParams{}, errUnknownKMS
			}
			return d.kms, nil
		},
		Now: func() time.Time { return d.now }, MaxClockSkew: 10 * time.Minute, Replay: rc,
	}
}

type kmsErr struct{}

func (*kmsErr) Error() string { return "unknown KMS" }

var errUnknownKMS = &kmsErr{}

// TestDistributeCSK_ClientToServer proves the CSK distribution flow
// end to end: a client builds and sends a CSK I_MESSAGE, the server
// authenticates it and installs it as its current CSK for that
// client, and both sides hold the identical key.
func TestDistributeCSK_ClientToServer(t *testing.T) {
	d := newTestDomain(t)
	client := d.provision(t, "sip:client@mc.example.org")
	server := d.provision(t, "sip:server@mc.example.org")

	dist := &Distributor{Sender: d.sender(client), Lifetime: 24 * time.Hour}
	wire, sent, err := dist.DistributeCSK(context.Background(), server.uri, d.kms)
	if err != nil {
		t.Fatal(err)
	}
	if sent.Purpose != mikey.PurposeCSK {
		t.Fatalf("purpose=%s", sent.Purpose)
	}

	store := NewStore()
	got, err := store.Receive(context.Background(), d.receiver(t, server), wire, mikey.PurposeCSK, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != sent.ID || string(got.Value) != string(sent.Value) || got.Peer != client.uri {
		t.Fatalf("received key mismatch: got=%+v sent=%+v", got, sent)
	}
	cur, err := store.Current(mikey.PurposeCSK, client.uri, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if cur.ID != sent.ID {
		t.Fatalf("Current returned a different key")
	}
}

// TestDistributeSPK_ServerToServer mirrors the client/server flow for
// the server-to-server case.
func TestDistributeSPK_ServerToServer(t *testing.T) {
	d := newTestDomain(t)
	serverA := d.provision(t, "sip:vas-a@mc.example.org")
	serverB := d.provision(t, "sip:vas-b@mc.example.org")

	dist := &Distributor{Sender: d.sender(serverA), Lifetime: 7 * 24 * time.Hour}
	wire, sent, err := dist.DistributeSPK(context.Background(), serverB.uri, d.kms)
	if err != nil {
		t.Fatal(err)
	}
	if sent.Purpose != mikey.PurposeSPK {
		t.Fatalf("purpose=%s", sent.Purpose)
	}

	store := NewStore()
	got, err := store.Receive(context.Background(), d.receiver(t, serverB), wire, mikey.PurposeSPK, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != sent.ID {
		t.Fatalf("received key mismatch")
	}
	// A CSK I_MESSAGE must not be accepted as an SPK, and vice versa
	// (mikey.Receiver.Receive checks the purpose tag itself).
	if _, err := store.Receive(context.Background(), d.receiver(t, serverB), wire, mikey.PurposeCSK, time.Hour); err == nil {
		t.Fatal("an SPK I_MESSAGE must not authenticate as a CSK")
	}
}

// TestDistributor_RefusesZeroLifetime and
// TestStore_Receive_RefusesZeroLifetime pin "no silent defaults": a
// key is never issued or installed with no expiry.
func TestDistributor_RefusesZeroLifetime(t *testing.T) {
	d := newTestDomain(t)
	client := d.provision(t, "sip:client@mc.example.org")
	dist := &Distributor{Sender: d.sender(client)}
	if _, _, err := dist.DistributeCSK(context.Background(), "sip:server@mc.example.org", d.kms); err == nil {
		t.Fatal("a Distributor with no Lifetime must refuse to issue a key")
	}
}

func TestStore_Receive_RefusesZeroLifetime(t *testing.T) {
	d := newTestDomain(t)
	client := d.provision(t, "sip:client@mc.example.org")
	server := d.provision(t, "sip:server@mc.example.org")
	dist := &Distributor{Sender: d.sender(client), Lifetime: time.Hour}
	wire, _, err := dist.DistributeCSK(context.Background(), server.uri, d.kms)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore()
	if _, err := store.Receive(context.Background(), d.receiver(t, server), wire, mikey.PurposeCSK, 0); err == nil {
		t.Fatal("Store.Receive must refuse to install a key with no lifetime")
	}
}

// TestStore_Receive_RefusesUnverifiablePeer is "the refusal when a
// peer offers a key you cannot verify": a forged (unsigned) I_MESSAGE
// authenticates to nobody, and Store.Receive must not install
// anything from it.
func TestStore_Receive_RefusesUnverifiablePeer(t *testing.T) {
	d := newTestDomain(t)
	attacker := newTestDomain(t) // a different KMS domain entirely
	forger := attacker.provision(t, "sip:client@mc.example.org")
	server := d.provision(t, "sip:server@mc.example.org")

	// The forger signs with ITS OWN (attacker) KMS's KPAK while
	// claiming to be a client of the victim's KMS in receiverKMS —
	// the server only trusts d.kms, so this must not authenticate.
	dist := &Distributor{Sender: attacker.sender(forger), Lifetime: time.Hour}
	wire, _, err := dist.DistributeCSK(context.Background(), server.uri, d.kms)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore()
	if _, err := store.Receive(context.Background(), d.receiver(t, server), wire, mikey.PurposeCSK, time.Hour); err == nil {
		t.Fatal("a key from an unverifiable peer must be refused, not installed")
	}
	if _, err := store.Current(mikey.PurposeCSK, forger.uri, d.now); err == nil {
		t.Fatal("no key should have been installed for the forger")
	}
}

// TestKeyIDRanges_Enforced proves the CSK/SPK identifier ranges the
// mikey codec already validates are exercised, and that this
// package's own document-side check (parseKeyName) refuses a KeyName
// naming a key of the wrong family (e.g. a GMK).
func TestKeyIDRanges_Enforced(t *testing.T) {
	if err := validPurpose(mikey.PurposeGMK); err == nil {
		t.Fatal("GMK must not be accepted as a signalling-key purpose")
	}
	if err := validPurpose(mikey.PurposePCK); err == nil {
		t.Fatal("PCK must not be accepted as a signalling-key purpose")
	}
	if err := validPurpose(mikey.PurposeCSK); err != nil {
		t.Fatalf("CSK must be accepted: %v", err)
	}
	if err := validPurpose(mikey.PurposeSPK); err != nil {
		t.Fatalf("SPK must be accepted: %v", err)
	}
	gmkID, err := mikey.NewKeyID(mikey.PurposeGMK, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseKeyName(keyName(gmkID)); err == nil {
		t.Fatal("a GMK-purposed KeyName must be refused by a document key lookup")
	}
	cskID, err := mikey.NewKeyID(mikey.PurposeCSK, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseKeyName(keyName(cskID)); err != nil {
		t.Fatalf("a CSK-purposed KeyName must be accepted: %v", err)
	}
}

// ── document protection ──────────────────────────────────────────────

func testKey(t *testing.T, now time.Time, lifetime time.Duration) (Key, *Store) {
	t.Helper()
	id, err := mikey.NewKeyID(mikey.PurposeCSK, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	value := make([]byte, mikey.MCKeySize)
	if _, err := rand.Read(value); err != nil {
		t.Fatal(err)
	}
	k := Key{Purpose: mikey.PurposeCSK, ID: id, Value: value, Peer: "sip:client@mc.example.org", CreatedAt: now, ExpiresAt: now.Add(lifetime)}
	store := NewStore()
	store.install(k)
	return k, store
}

// TestProtect_UnreadableWithoutKey proves the protected document's
// wire representation does not contain the plaintext, and that
// decryption with the wrong key fails.
func TestProtect_UnreadableWithoutKey(t *testing.T) {
	now := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)
	key, store := testKey(t, now, time.Hour)
	secret := "<LocationInfo><lat>51.5</lat><lon>-0.12</lon><callsign>UNIT-99</callsign></LocationInfo>"
	pd, err := Protect([]byte(secret), key, DocumentLocation, now)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pd.Data.CipherData.CipherValue, "UNIT-99") {
		t.Fatal("ciphertext must not contain the plaintext")
	}
	// Decrypting with a different key must fail.
	wrong := key
	wrong.Value = make([]byte, mikey.MCKeySize)
	if _, err := pd.Data.DecryptContent(wrong.Value); err == nil {
		t.Fatal("decryption with the wrong key must fail")
	}
	// The legitimate round trip works.
	got, err := Unprotect(pd, store, now)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != secret {
		t.Fatalf("got %q, want %q", got, secret)
	}
}

// TestUnprotect_RejectsTampered proves a modified ciphertext or a
// modified signature is rejected, not silently accepted or decrypted
// into garbage.
func TestUnprotect_RejectsTampered(t *testing.T) {
	now := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)
	key, store := testKey(t, now, time.Hour)
	pd, err := Protect([]byte("<Alert>evacuate</Alert>"), key, DocumentAlert, now)
	if err != nil {
		t.Fatal(err)
	}
	tampered := *pd
	tampered.Data.CipherData.CipherValue = tampered.Data.CipherData.CipherValue[:len(tampered.Data.CipherData.CipherValue)-4] + "AAAA"
	if _, err := Unprotect(&tampered, store, now); err == nil {
		t.Fatal("a tampered ciphertext must be rejected")
	}

	tamperedSig := *pd
	tamperedSig.Signature.SignatureValue = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="
	if _, err := Unprotect(&tamperedSig, store, now); err == nil {
		t.Fatal("a tampered signature must be rejected")
	}
}

// TestUnprotect_RejectsExpiredOrUnknownKey proves both refusal paths
// name their problem clearly.
func TestUnprotect_RejectsExpiredOrUnknownKey(t *testing.T) {
	now := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)
	key, store := testKey(t, now, time.Minute)
	pd, err := Protect([]byte("<AccessToken>abc</AccessToken>"), key, DocumentAccessToken, now)
	if err != nil {
		t.Fatal(err)
	}
	later := now.Add(2 * time.Minute)
	if _, err := Unprotect(pd, store, later); err == nil {
		t.Fatal("an expired key must be refused")
	} else if !strings.Contains(err.Error(), "expired") {
		t.Fatalf("error does not name expiry: %v", err)
	}

	emptyStore := NewStore()
	if _, err := Unprotect(pd, emptyStore, now); err == nil {
		t.Fatal("an unknown key must be refused")
	} else if !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("error does not name the key as unknown: %v", err)
	}
}

// TestUnprotect_RejectsRevokedKey.
func TestUnprotect_RejectsRevokedKey(t *testing.T) {
	now := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)
	key, store := testKey(t, now, time.Hour)
	pd, err := Protect([]byte("<GroupDocument/>"), key, DocumentGroup, now)
	if err != nil {
		t.Fatal(err)
	}
	store.Revoke(key.ID)
	if _, err := Unprotect(pd, store, now); err == nil {
		t.Fatal("a revoked key must be refused")
	}
}

// TestProtect_RefusesExpiredKey pins the send-side symmetric refusal.
func TestProtect_RefusesExpiredKey(t *testing.T) {
	now := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)
	key, _ := testKey(t, now, -time.Minute) // already expired
	if _, err := Protect([]byte("<x/>"), key, DocumentAlert, now); err == nil {
		t.Fatal("Protect must refuse an already-expired key")
	}
}

// TestUnprotect_RejectsMismatchedKeyNames proves the EncryptedData and
// Signature KeyName fields are cross-checked, not trusted
// independently.
func TestUnprotect_RejectsMismatchedKeyNames(t *testing.T) {
	now := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)
	key1, store := testKey(t, now, time.Hour)
	id2, err := mikey.NewKeyID(mikey.PurposeCSK, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pd, err := Protect([]byte("<x/>"), key1, DocumentAlert, now)
	if err != nil {
		t.Fatal(err)
	}
	pd.Signature.KeyInfo.KeyName = keyName(id2)
	if _, err := Unprotect(pd, store, now); err == nil {
		t.Fatal("mismatched EncryptedData/Signature KeyNames must be refused")
	}
}

// TestKey_Replacement proves a new CSK from the same peer supersedes
// the old one for Current, while the old key remains available via
// ByID to verify/decrypt a document already in flight.
func TestKey_Replacement(t *testing.T) {
	d := newTestDomain(t)
	client := d.provision(t, "sip:client@mc.example.org")
	server := d.provision(t, "sip:server@mc.example.org")
	store := NewStore()

	dist := &Distributor{Sender: d.sender(client), Lifetime: time.Hour}
	wire1, sent1, err := dist.DistributeCSK(context.Background(), server.uri, d.kms)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Receive(context.Background(), d.receiver(t, server), wire1, mikey.PurposeCSK, time.Hour); err != nil {
		t.Fatal(err)
	}
	protectedUnderFirst, err := Protect([]byte("<x/>"), sent1, DocumentAlert, d.now)
	if err != nil {
		t.Fatal(err)
	}

	wire2, sent2, err := dist.DistributeCSK(context.Background(), server.uri, d.kms)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Receive(context.Background(), d.receiver(t, server), wire2, mikey.PurposeCSK, time.Hour); err != nil {
		t.Fatal(err)
	}

	cur, err := store.Current(mikey.PurposeCSK, client.uri, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if cur.ID != sent2.ID {
		t.Fatal("Current must return the newest key after replacement")
	}
	// The document protected under the superseded key must still
	// verify and decrypt.
	if _, err := Unprotect(protectedUnderFirst, store, d.now); err != nil {
		t.Fatalf("a document under the superseded key must still be verifiable: %v", err)
	}
}
