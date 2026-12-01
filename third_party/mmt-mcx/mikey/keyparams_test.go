// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

// TestKeyParameters_Codec — Table E.6.1-1 encoding round-trips, the
// group IDs IE is conditional on the key type (E.6.3), and the Status
// bit field follows Table E.6.9-1.
func TestKeyParameters_Codec(t *testing.T) {
	act := time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)
	p := &KeyParameters{KeyType: KeyTypeGMK, ActivationTime: act, Text: "REC north", GroupIDs: []string{"sip:rec-north@frmcs.example.com", "sip:cctv@frmcs.example.com"}}
	b, err := p.encode()
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != 0 || binary.BigEndian.Uint32(b[1:5]) != statusNotRevoked {
		t.Fatalf("key type / status octets %x", b[:5])
	}
	if got := decodeTime5(b[5:10]); !got.Equal(act) {
		t.Fatalf("activation time %s", got)
	}
	if !bytes.Equal(b[10:15], make([]byte, 5)) {
		t.Fatal("expiry time must be 0 = never (E.6.10)")
	}
	got, err := decodeKeyParameters(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.KeyType != KeyTypeGMK || got.Revoked || got.Text != p.Text || len(got.GroupIDs) != 2 || got.GroupIDs[1] != p.GroupIDs[1] || !got.ActivationTime.Equal(act) || !got.ExpiryTime.IsZero() {
		t.Fatalf("decoded %+v", got)
	}
	// PCK parameters carry no group IDs IE at all.
	pck := &KeyParameters{KeyType: KeyTypePCK, Text: ""}
	pb, err := pck.encode()
	if err != nil {
		t.Fatal(err)
	}
	if len(pb) != 1+4+5+5+2 {
		t.Fatalf("PCK parameters are %d octets, want 17", len(pb))
	}
	if _, err := (&KeyParameters{KeyType: KeyTypePCK, GroupIDs: []string{"sip:g@x"}}).encode(); err == nil {
		t.Fatal("group IDs with a PCK must be refused (E.6.3)")
	}
	// Revoked + security gateway bits.
	rb, _ := (&KeyParameters{KeyType: KeyTypeGMK, Revoked: true, SecurityGateway: true}).encode()
	if binary.BigEndian.Uint32(rb[1:5]) != statusSecurityGateway {
		t.Fatalf("status %x, want revoked (bit0 = 0) + gateway (bit1 = 1)", rb[1:5])
	}
	rp, _ := decodeKeyParameters(rb)
	if !rp.Revoked || !rp.SecurityGateway || len(rp.GroupIDs) != 0 {
		t.Fatalf("revoked decode %+v", rp)
	}
	// A GMK payload without the group IDs IE is malformed.
	if _, err := decodeKeyParameters(pb[:17]); err == nil || !strings.Contains(err.Error(), "MC group IDs") {
		// pb is a PCK payload; retag as GMK to exercise the rule
		gb := append([]byte(nil), pb...)
		gb[0] = 0
		if _, err := decodeKeyParameters(gb); err == nil {
			t.Fatal("GMK without MC group IDs IE must be refused (E.6.3)")
		}
	}
}

// TestKeyParameters_ProtectedPayload — the 8.5.4.1 wrapper: the header
// fields are the AEAD associated data, the DPPK-ID must equal the
// CSB-ID, and any bit flip is a rejection.
func TestKeyParameters_ProtectedPayload(t *testing.T) {
	key := sequence(1, MCKeySize)
	now := time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)
	p := &KeyParameters{KeyType: KeyTypeGMK, ActivationTime: now, GroupIDs: []string{"sip:g@x"}}
	wire, err := protectKeyParameters(p, key, 0x0abcdef1, now, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if wire[0] != 0x40 || wire[11] != ppAlgorithmAES128GCM || binary.BigEndian.Uint32(wire[28:32]) != 0x0abcdef1 {
		t.Fatalf("protected payload header %x", wire[:ppHeaderLen])
	}
	got, created, err := unprotectKeyParameters(wire, key, 0x0abcdef1)
	if err != nil {
		t.Fatal(err)
	}
	if got.KeyType != KeyTypeGMK || got.GroupIDs[0] != "sip:g@x" || !created.Equal(now) {
		t.Fatalf("unprotected %+v at %s", got, created)
	}
	if _, _, err := unprotectKeyParameters(wire, key, 0x0abcdef2); err == nil {
		t.Fatal("DPPK-ID must match the CSB-ID (E.6.1)")
	}
	other := sequence(2, MCKeySize)
	if _, _, err := unprotectKeyParameters(wire, other, 0x0abcdef1); err == nil {
		t.Fatal("parameters under a different key must not decrypt")
	}
	flipped := append([]byte(nil), wire...)
	flipped[1] ^= 1 // Date and Time is associated data
	if _, _, err := unprotectKeyParameters(flipped, key, 0x0abcdef1); err == nil {
		t.Fatal("associated data change must fail authentication (8.5.4.2)")
	}
	// F.1.5 KDF: FC 0x53 || P0 = DPPK-ID || L0 = 0x0004, 128 LSBs.
	ck, _ := dpck(key, []byte{0x0a, 0xbc, 0xde, 0xf1})
	if len(ck) != MCKeySize {
		t.Fatalf("DPCK is %d octets", len(ck))
	}
}

// TestIMessage_GroupKeyTransport — TS 24.481 7.4.2 / TS 33.180 E.2:
// one GMK + RAND to two members with the Key Parameters extension;
// each recovers the GMK-ID, the parameters and derives the other's
// media keys from the MKI alone; a revoked redistribution yields no key.
func TestIMessage_GroupKeyTransport(t *testing.T) {
	d := newTestDomain(t)
	gms := d.provision(t, "http://xcap.example.org/org.openmobilealliance.groups/")
	bob := d.provision(t, "sip:bob@mcptt.example.org")
	carol := d.provision(t, "sip:carol@mcptt.example.org")

	gmk := make([]byte, MCKeySize)
	rnd := make([]byte, RANDMinSize)
	rand.Read(gmk)
	rand.Read(rnd)
	gmkID, _ := NewKeyID(PurposeGMK, rand.Reader)
	params := &KeyParameters{KeyType: KeyTypeGMK, ActivationTime: d.now, Text: "REC north", GroupIDs: []string{"sip:rec-north@mcptt.example.org"}}

	sender := d.sender(gms)
	wireB, msgB, kmB, err := sender.BuildGroup(context.Background(), bob.uri, d.kms, gmk, gmkID, rnd, params, false)
	if err != nil {
		t.Fatal(err)
	}
	wireC, _, kmC, err := sender.BuildGroup(context.Background(), carol.uri, d.kms, gmk, gmkID, rnd, params, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kmB.Key, gmk) || kmB.KeyID != gmkID || !bytes.Equal(kmB.RAND, rnd) || kmB.CSBID == kmC.CSBID {
		t.Fatal("same GMK/RAND to both members, distinct GUK-IDs (E.2.1, 5.2.3)")
	}
	if len(msgB.Extensions) != 1 || msgB.Extensions[0].Type != genExtKeyParameters {
		t.Fatalf("extensions %+v, want one '3GPP key parameters' (type 7)", msgB.Extensions)
	}
	gotB, err := d.receiver(t, bob).Receive(context.Background(), wireB, PurposeGMK)
	if err != nil {
		t.Fatal(err)
	}
	gotC, err := d.receiver(t, carol).Receive(context.Background(), wireC, PurposeGMK)
	if err != nil {
		t.Fatal(err)
	}
	if gotB.KeyID != gmkID || gotC.KeyID != gmkID || !bytes.Equal(gotB.Key, gmk) || !bytes.Equal(gotC.Key, gmk) {
		t.Fatal("both members recover the GMK and GMK-ID")
	}
	if gotB.Params == nil || gotB.Params.GroupIDs[0] != params.GroupIDs[0] || gotB.Params.Text != "REC north" || gotB.Params.Revoked || !gotB.ParamsCreated.Equal(d.now) {
		t.Fatalf("bob's parameters %+v", gotB.Params)
	}
	// Bob transmits (CS-ID 4, his own GUK-ID); Carol keys reception from
	// the MKI on the wire (7.4.2) without knowing Bob's identity.
	tx, err := DeriveGroup(gotB.Key, gotB.KeyID.Bytes(), gotB.RAND, 4, bob.uri)
	if err != nil {
		t.Fatal(err)
	}
	if len(tx.MKI) != GroupMKILen || binary.BigEndian.Uint32(tx.MKI[4:]) != kmB.CSBID {
		t.Fatalf("MKI %x must be GMK-ID || bob's GUK-ID", tx.MKI)
	}
	rx, err := DeriveGroupReceiver(gotC.Key, gotC.RAND, 4, tx.MKI)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(tx.MasterKey, rx.MasterKey) || !bytes.Equal(tx.MasterSalt, rx.MasterSalt) {
		t.Fatal("receiver derivation from the MKI must match the transmitter's")
	}
	if _, err := DeriveGroupReceiver(gotC.Key, gotC.RAND, 5, tx.MKI); err != nil {
		t.Fatal("CS-ID 5 (MCVideo) is valid")
	}
	if _, err := DeriveGroupReceiver(gotC.Key, gotC.RAND, 0, tx.MKI); err == nil {
		t.Fatal("private-call CS-IDs are not group CS-IDs")
	}

	// Revocation (5.7.2): the GMS repeats the distribution with the
	// Status field revoked; the member gets the GMK-ID but no key.
	revoked := *params
	revoked.Revoked = true
	wireR, _, _, err := sender.BuildGroup(context.Background(), bob.uri, d.kms, gmk, gmkID, rnd, &revoked, false)
	if err != nil {
		t.Fatal(err)
	}
	gotR, err := d.receiver(t, bob).Receive(context.Background(), wireR, PurposeGMK)
	if err != nil {
		t.Fatal(err)
	}
	if gotR.Key != nil || gotR.KeyID != gmkID || gotR.Params == nil || !gotR.Params.Revoked {
		t.Fatalf("revoked receipt %+v", gotR)
	}

	// A message whose parameters were tampered with is refused as a
	// whole (5.2.4) — here via the signature, which covers the extension.
	bad := append([]byte(nil), wireB...)
	bad[len(bad)-eccsiSignatureSize-20] ^= 0x01
	if _, err := d.receiver(t, bob).Receive(context.Background(), bad, PurposeGMK); err == nil {
		t.Fatal("tampered extension must not verify")
	}
	// BuildGroup refuses a non-GMK key ID and missing parameters.
	pckID, _ := NewKeyID(PurposePCK, rand.Reader)
	if _, _, _, err := sender.BuildGroup(context.Background(), bob.uri, d.kms, gmk, pckID, rnd, params, false); err == nil {
		t.Fatal("PCK-ID is not a GMK-ID")
	}
	if _, _, _, err := sender.BuildGroup(context.Background(), bob.uri, d.kms, gmk, gmkID, rnd, nil, false); err == nil {
		t.Fatal("group key transport needs the key parameters (TS 24.481 7.4.2 m)")
	}
}
