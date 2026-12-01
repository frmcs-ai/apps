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

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/sakke"
)

// testDomain is one KMS with two provisioned users, built with the
// real RFC 6507 (ECCSI) and RFC 6508 (SAKKE Parameter Set 1) code.
type testDomain struct {
	kms    KMSParams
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
	now := time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)
	d := &testDomain{
		kms:   KMSParams{URI: "kms.example.org", KPAK: ek.KPAK, Z: z, KeyPeriod: 2592000, KeyOffset: 0},
		sakke: sp, eccsi: ek, now: now,
	}
	d.period, err = KeyPeriodNo(d.kms.KeyPeriod, d.kms.KeyOffset, NTPSeconds(now))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// provision issues the user's SSK/PVT and RSK for the UID of the
// current key period, as the KMS does (TS 33.180 D.3.3, F.2.1.1).
func (d *testDomain) provision(t *testing.T, uri string) testUser {
	t.Helper()
	uid, err := d.kms.UIDAt(uri, NTPSeconds(d.now))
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

func (d *testDomain) sender(u testUser) *Sender {
	return &Sender{URI: u.uri, KMS: d.kms, Signer: u.signer, KEM: d.sakke, RNG: rand.Reader, Now: func() time.Time { return d.now }}
}

func (d *testDomain) receiver(t *testing.T, u testUser) *Receiver {
	t.Helper()
	rc, err := NewReplayCache(10 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return &Receiver{
		URI: u.uri, KMS: d.kms, RSK: u.rsk, RSKPeriod: d.period, KEM: d.sakke,
		ResolveKMS: func(uri string) (KMSParams, error) {
			if uri != d.kms.URI {
				return KMSParams{}, errUnknownKMS
			}
			return d.kms, nil
		},
		Now: func() time.Time { return d.now }, MaxClockSkew: 10 * time.Minute, Replay: rc,
	}
}

var errUnknownKMS = &kmsErr{}

type kmsErr struct{}

func (*kmsErr) Error() string { return "unknown KMS" }

// TestIMessage_PCK_RoundTrip — the private-call flow of TS 33.180
// clause 7.2.2: the initiator builds an I_MESSAGE carrying a PCK, the
// terminating entity authenticates it, decapsulates the same PCK and
// K-ID, and both derive identical SRTP contexts (clause 7.4.1).
func TestIMessage_PCK_RoundTrip(t *testing.T) {
	d := newTestDomain(t)
	alice := d.provision(t, "sip:alice@mcptt.example.org")
	bob := d.provision(t, "sip:bob@mcptt.example.org")

	wire, msg, km, err := d.sender(alice).Build(context.Background(), bob.uri, d.kms, PurposePCK, true)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if km.KeyID.Purpose() != PurposePCK || msg.CSBID != uint32(km.KeyID) {
		t.Fatalf("PCK: CSB ID must be the PCK-ID (E.3.1): %x vs %x", msg.CSBID, uint32(km.KeyID))
	}
	if msg.SAKKEToSelf == nil {
		t.Fatal("SAKKE-to-self requested but absent")
	}

	// Wire structure pins (RFC 3830 §6.1, RFC 6509 §4.1, TS 33.180 E.1.2).
	if wire[0] != 1 || wire[1] != 26 || wire[2] != npT || wire[3] != 1 {
		t.Fatalf("HDR = % x, want version 1, data type 26, next T, V=0/PRF=1", wire[:4])
	}
	if binary.BigEndian.Uint32(wire[4:8]) != msg.CSBID || wire[8] != 0 || wire[9] != csIDMapEmpty {
		t.Fatalf("HDR CSB/CS# = % x", wire[4:10])
	}
	if wire[10] != npRAND || wire[11] != tsTypeNTPUTC {
		t.Fatalf("T payload header = % x", wire[10:12])
	}

	got, err := d.receiver(t, bob).Receive(context.Background(), wire, PurposePCK)
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if !bytes.Equal(got.Key, km.Key) || got.KeyID != km.KeyID || !bytes.Equal(got.RAND, km.RAND) {
		t.Fatal("receiver recovered different key material")
	}
	if got.Initiator != alice.uri {
		t.Fatalf("initiator = %q", got.Initiator)
	}

	// Both sides derive the same SRTP master material (7.4.1).
	for cs := byte(0); cs <= 1; cs++ {
		a, err := DerivePrivate(km.Key, km.KeyID.Bytes(), km.RAND, cs)
		if err != nil {
			t.Fatal(err)
		}
		b, err := DerivePrivate(got.Key, got.KeyID.Bytes(), got.RAND, cs)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a.MasterKey, b.MasterKey) || !bytes.Equal(a.MasterSalt, b.MasterSalt) || !bytes.Equal(a.MKI, km.KeyID.Bytes()) {
			t.Fatalf("CS-ID %d: SRTP contexts differ or MKI is not the PCK-ID", cs)
		}
	}

	// The initiator can recover its own key from SAKKE-to-self (E.5).
	self := d.receiver(t, alice)
	enc, err := splitEncapsulatedData(msg.SAKKEToSelf.Data)
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := d.kms.UIDAt(alice.uri, NTPSeconds(d.now))
	k, err := d.sakke.Derive(context.Background(), d.kms.Z, self.RSK, uid[:], enc.EncryptedSSV, enc.Auth)
	if err != nil || !bytes.Equal(k, km.Key) {
		t.Fatalf("SAKKE-to-self decapsulation: %v", err)
	}
}

// TestIMessage_GMK_RoundTrip — group keying (TS 33.180 E.2.1): the
// CSB ID on the wire is the receiver's GUK-ID and the receiver
// recovers the GMK-ID by removing its User Salt (5.2.3, F.1.3).
func TestIMessage_GMK_RoundTrip(t *testing.T) {
	d := newTestDomain(t)
	gms := d.provision(t, "sip:gms@mcptt.example.org")
	bob := d.provision(t, "sip:bob@mcptt.example.org")

	wire, msg, km, err := d.sender(gms).Build(context.Background(), bob.uri, d.kms, PurposeGMK, false)
	if err != nil {
		t.Fatal(err)
	}
	guk, _ := GUKID(km.Key, km.KeyID.Bytes(), bob.uri)
	if msg.CSBID != binary.BigEndian.Uint32(guk) || msg.CSBID == uint32(km.KeyID) {
		t.Fatal("GMK: CSB ID must be the receiver's GUK-ID (E.2.1)")
	}
	got, err := d.receiver(t, bob).Receive(context.Background(), wire, PurposeGMK)
	if err != nil {
		t.Fatal(err)
	}
	if got.KeyID != km.KeyID || !bytes.Equal(got.Key, km.Key) {
		t.Fatalf("GMK-ID recovered %x, want %x", got.KeyID, km.KeyID)
	}
	// Group media derivation (7.4.2) agrees on both sides.
	a, _ := DeriveGroup(km.Key, km.KeyID.Bytes(), km.RAND, 4, bob.uri)
	b, _ := DeriveGroup(got.Key, got.KeyID.Bytes(), got.RAND, 4, bob.uri)
	if !bytes.Equal(a.MasterKey, b.MasterKey) {
		t.Fatal("group SRTP master keys differ")
	}
}

// TestIMessage_Rejections — every check the receiver performs is
// observable as a distinct refusal; none degrades to acceptance.
func TestIMessage_Rejections(t *testing.T) {
	d := newTestDomain(t)
	alice := d.provision(t, "sip:alice@mcptt.example.org")
	bob := d.provision(t, "sip:bob@mcptt.example.org")
	carol := d.provision(t, "sip:carol@mcptt.example.org")
	ctx := context.Background()

	fresh := func() []byte {
		wire, _, _, err := d.sender(alice).Build(ctx, bob.uri, d.kms, PurposePCK, false)
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}

	cases := []struct {
		name   string
		wire   func() []byte
		recv   func() *Receiver
		expect Purpose
		want   string
	}{
		{"tampered payload", func() []byte { w := fresh(); w[25] ^= 0x01; return w }, func() *Receiver { return d.receiver(t, bob) }, PurposePCK, "authentication failed"},
		{"tampered signature r", func() []byte { w := fresh(); w[len(w)-eccsiSignatureSize] ^= 0x01; return w }, func() *Receiver { return d.receiver(t, bob) }, PurposePCK, "authentication failed"},
		{"tampered signature PVT", func() []byte { w := fresh(); w[len(w)-1] ^= 0x01; return w }, func() *Receiver { return d.receiver(t, bob) }, PurposePCK, "PVT"},
		{"truncated", func() []byte { w := fresh(); return w[:len(w)-3] }, func() *Receiver { return d.receiver(t, bob) }, PurposePCK, "signature"},
		{"wrong recipient", fresh, func() *Receiver { return d.receiver(t, carol) }, PurposePCK, "does not name this entity"},
		{"wrong purpose", fresh, func() *Receiver { return d.receiver(t, bob) }, PurposeGMK, "purpose tag"},
		{"clock skew", fresh, func() *Receiver {
			r := d.receiver(t, bob)
			r.Now = func() time.Time { return d.now.Add(time.Hour) }
			return r
		}, PurposePCK, "clock skew"},
		{"unknown initiator KMS", fresh, func() *Receiver {
			r := d.receiver(t, bob)
			r.ResolveKMS = func(string) (KMSParams, error) { return KMSParams{}, errUnknownKMS }
			return r
		}, PurposePCK, "unknown KMS"},
		{"RSK from another period", fresh, func() *Receiver {
			r := d.receiver(t, bob)
			r.RSKPeriod = d.period - 1
			return r
		}, PurposePCK, "key period"},
		{"wrong KPAK", fresh, func() *Receiver {
			r := d.receiver(t, bob)
			other, _ := eccsi.GenerateKMSKey(rand.Reader)
			k := d.kms
			k.KPAK = other.KPAK
			r.ResolveKMS = func(string) (KMSParams, error) { return k, nil }
			return r
		}, PurposePCK, "authentication failed"},
	}
	for _, c := range cases {
		_, err := c.recv().Receive(ctx, c.wire(), c.expect)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}

	// Replay: the same authenticated message is refused the second
	// time by the same receiver (RFC 3830 §5.4).
	r := d.receiver(t, bob)
	w := fresh()
	if _, err := r.Receive(ctx, w, PurposePCK); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Receive(ctx, w, PurposePCK); err == nil || !strings.Contains(err.Error(), "replayed") {
		t.Fatalf("replay must be refused, got %v", err)
	}

	// A signer whose key pair is for another UID is refused at Build.
	s := d.sender(alice)
	s.Signer = carol.signer
	if _, _, _, err := s.Build(ctx, bob.uri, d.kms, PurposePCK, false); err == nil || !strings.Contains(err.Error(), "not issued for the initiator's UID") {
		t.Fatalf("mismatched signer must be refused, got %v", err)
	}
}

// TestIMessage_ProfileValidation — SP payloads and GENERIC-ID sessions
// are accepted only when they restate the Annex E mandatory profile
// with the CS-IDs of Table E.1.3-1.
func TestIMessage_ProfileValidation(t *testing.T) {
	ok := &Message{
		Policies: []SecurityPolicy{{PolicyNo: 1, ProtType: protTypeSRTP, Params: []PolicyParam{
			{spEncAlg, []byte{spValueAESGCM}}, {spEncKeyLen, []byte{16}}, {spSaltLen, []byte{12}},
			{spPRF, []byte{0}}, {spKeyDerivRate, []byte{0}}, {spAEADAuthTag, []byte{16}},
		}}},
		CryptoSessions: []CryptoSession{{CSID: 0, ProtType: protTypeSRTP, PolicyNos: []uint8{1}}, {CSID: 1, ProtType: protTypeSRTP, PolicyNos: []uint8{1}}},
	}
	if err := ok.ValidatePolicies(PurposePCK); err != nil {
		t.Fatalf("mandatory PCK profile must validate: %v", err)
	}
	bad := []struct {
		name string
		mut  func(m *Message)
		want string
	}{
		{"AES-CM instead of GCM", func(m *Message) { m.Policies[0].Params[0].Value = []byte{1} }, "mandatory profile"},
		{"unknown parameter", func(m *Message) { m.Policies[0].Params = append(m.Policies[0].Params, PolicyParam{7, []byte{1}}) }, "outside the supported"},
		{"group CS-ID on a PCK", func(m *Message) { m.CryptoSessions[0].CSID = 4 }, "Table E.1.3-1"},
		{"two policies per session", func(m *Message) { m.CryptoSessions[0].PolicyNos = []uint8{1, 1} }, "#P = 1"},
		{"dangling policy reference", func(m *Message) { m.CryptoSessions[0].PolicyNos = []uint8{9} }, "not present"},
		{"non-SRTP", func(m *Message) { m.Policies[0].ProtType = 1 }, "SRTP"},
	}
	for _, c := range bad {
		m := *ok
		m.Policies = []SecurityPolicy{{PolicyNo: 1, ProtType: protTypeSRTP, Params: append([]PolicyParam(nil), ok.Policies[0].Params...)}}
		m.CryptoSessions = append([]CryptoSession(nil), ok.CryptoSessions...)
		for i := range m.CryptoSessions {
			m.CryptoSessions[i].PolicyNos = append([]uint8(nil), ok.CryptoSessions[i].PolicyNos...)
		}
		c.mut(&m)
		if err := m.ValidatePolicies(PurposePCK); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}
}

// TestIMessage_EncodeParse_WithSessions — a message carrying SP and
// GENERIC-ID payloads survives an encode/parse round trip byte for
// byte, including the RFC 6043 §6.1.1 session data and SPI.
func TestIMessage_EncodeParse_WithSessions(t *testing.T) {
	d := newTestDomain(t)
	alice := d.provision(t, "sip:alice@mcptt.example.org")
	bob := d.provision(t, "sip:bob@mcptt.example.org")
	ctx := context.Background()
	uidB, _ := d.kms.UIDAt(bob.uri, NTPSeconds(d.now))
	key := bytes.Repeat([]byte{0x42}, MCKeySize)
	enc, err := d.sakke.Encapsulate(ctx, d.kms.Z, uidB[:], key)
	if err != nil {
		t.Fatal(err)
	}
	keyID, _ := NewKeyID(PurposePCK, rand.Reader)
	m := &Message{
		CSBID: uint32(keyID), Timestamp: NTPTimestamp(d.now), RAND: bytes.Repeat([]byte{7}, 16),
		IDRi: URIIdentity(RoleInitiator, alice.uri), IDRr: URIIdentity(RoleResponder, bob.uri),
		IDRkmsi: URIIdentity(RoleKMSInitiator, d.kms.URI), IDRkmsr: URIIdentity(RoleKMSResponder, d.kms.URI),
		Policies: []SecurityPolicy{{PolicyNo: 3, ProtType: protTypeSRTP, Params: []PolicyParam{{spEncAlg, []byte{spValueAESGCM}}, {spAEADAuthTag, []byte{16}}}}},
		CryptoSessions: []CryptoSession{
			{CSID: 0, ProtType: protTypeSRTP, PolicyNos: []uint8{3}, SFlag: true, SessionData: []byte{1, 2, 3, 4, 0, 0, 0, 0, 0, 1}, SPI: keyID.Bytes()},
			{CSID: 1, ProtType: protTypeSRTP, PolicyNos: []uint8{3}},
		},
		Extensions: []GeneralExtension{{Type: 0, Data: []byte("vendor")}},
		SAKKE:      SAKKEPayload{Params: sakkeParamSet1, IDScheme: idScheme3GPPHashedUID, Data: encapsulatedData(enc)},
	}
	wire, err := m.Sign(alice.signer, d.kms.KPAK, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if wire[8] != 2 || wire[9] != csIDMapGenericID {
		t.Fatalf("CS# / map type = %d/%d, want 2/GENERIC-ID", wire[8], wire[9])
	}
	back, err := Parse(wire)
	if err != nil {
		t.Fatal(err)
	}
	back.Signature = nil
	m.Signature = nil
	re, err := back.encodeForSigning()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(re, signedPortion(wire)) {
		t.Fatal("re-encoded message differs from the original wire")
	}
	if len(back.CryptoSessions) != 2 || !back.CryptoSessions[0].SFlag || !bytes.Equal(back.CryptoSessions[0].SPI, keyID.Bytes()) {
		t.Fatalf("GENERIC-ID sessions did not round-trip: %+v", back.CryptoSessions)
	}
	if len(back.Extensions) != 1 || string(back.Extensions[0].Data) != "vendor" {
		t.Fatalf("general extension did not round-trip: %+v", back.Extensions)
	}
	got, err := d.receiver(t, bob).Receive(ctx, wire, PurposePCK)
	if err != nil {
		t.Fatalf("Receive with sessions: %v", err)
	}
	if !bytes.Equal(got.Key, key) {
		t.Fatal("key mismatch")
	}
}

// TestParse_StructuralRejections — malformed headers and profile
// violations are refused at parse time with the clause named.
func TestParse_StructuralRejections(t *testing.T) {
	d := newTestDomain(t)
	alice := d.provision(t, "sip:alice@mcptt.example.org")
	bob := d.provision(t, "sip:bob@mcptt.example.org")
	wire, _, _, err := d.sender(alice).Build(context.Background(), bob.uri, d.kms, PurposePCK, false)
	if err != nil {
		t.Fatal(err)
	}
	mut := func(f func(w []byte)) []byte { w := append([]byte(nil), wire...); f(w); return w }
	cases := []struct {
		name string
		wire []byte
		want string
	}{
		{"version", mut(func(w []byte) { w[0] = 2 }), "version"},
		{"data type", mut(func(w []byte) { w[1] = 2 }), "data type"},
		{"PRF MIKEY-1", mut(func(w []byte) { w[3] = 0 }), "PRF"},
		{"CS# without map", mut(func(w []byte) { w[8] = 1 }), "CS#"},
		{"TS type NTP", mut(func(w []byte) { w[11] = 1 }), "TS type"},
		{"trailing octets", append(append([]byte(nil), wire...), 0), "trailing"},
		{"empty", nil, "truncated"},
	}
	for _, c := range cases {
		if _, err := Parse(c.wire); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}
}

func TestReplayCache_WindowAndRejections(t *testing.T) {
	if _, err := NewReplayCache(0); err == nil {
		t.Fatal("zero window must be rejected")
	}
	c, _ := NewReplayCache(time.Minute)
	t0 := time.Unix(1000, 0)
	if !c.remember([]byte("a"), t0) || c.remember([]byte("a"), t0.Add(30*time.Second)) {
		t.Fatal("first sighting accepted, second within the window refused")
	}
	if !c.remember([]byte("a"), t0.Add(2*time.Minute)) {
		t.Fatal("after the window the entry has expired and the message is new again")
	}
}
