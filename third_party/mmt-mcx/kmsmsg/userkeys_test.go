// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/xmlenc"
)

func wrap(t *testing.T, plain, trk []byte, name string) *EncKeyContent {
	t.Helper()
	ek, err := xmlenc.WrapEncryptedKey(plain, trk, "tk.test", name)
	if err != nil {
		t.Fatal(err)
	}
	return &EncKeyContent{XsiType: "EncKeyContentType", EncryptedKey: &ek}
}

func testKeySet(t *testing.T, trk []byte) (KmsKeySet, *eccsi.UserKeyPair, []byte) {
	t.Helper()
	kms, err := eccsi.GenerateKMSKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	uid := bytes.Repeat([]byte{0xab}, 32)
	user, err := eccsi.IssueUserKey(kms, uid, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ssk := make([]byte, 32)
	user.SSK.FillBytes(ssk)
	pvt := make([]byte, 72)
	copy(pvt, user.PVT.Bytes())
	rsk := make([]byte, 264)
	rsk[0] = 0x04
	rand.Read(rsk[1:257])
	set := KmsKeySet{
		Version: VersionKmsKeySet, KmsUri: "kms.example.org", UserUri: "sip:alice@example.org",
		UserID: base64.StdEncoding.EncodeToString(uid), KeyPeriodNo: 1388,
		UserSigningKeySSK: wrap(t, ssk, trk, "uk.signing"),
		UserPubTokenPVT:   wrap(t, pvt, trk, "uk.pvt"),
		UserDecryptKey:    wrap(t, rsk, trk, "uk.decrypt"),
	}
	return set, user, rsk[:257]
}

func TestUnwrapKeySet_RoundTrip(t *testing.T) {
	trk := bytes.Repeat([]byte{0x11}, 32)
	set, user, rsk := testKeySet(t, trk)
	got, err := UnwrapKeySet(set, trk)
	if err != nil {
		t.Fatal(err)
	}
	if got.SSK.Cmp(user.SSK) != 0 || !bytes.Equal(got.PVT.Bytes(), user.PVT.Bytes()) || !bytes.Equal(got.RSK, rsk) {
		t.Fatal("unwrapped keys differ from the issued ones")
	}
	if got.KeyPeriodNo != 1388 || !bytes.Equal(got.UID[:], user.Identifier) {
		t.Fatalf("metadata: period %d uid %x", got.KeyPeriodNo, got.UID)
	}
	if !bytes.Equal(got.Signer().Identifier, user.Identifier) {
		t.Fatal("signer identifier must be the UID")
	}
}

func TestUnwrapKeySet_Rejections(t *testing.T) {
	trk := bytes.Repeat([]byte{0x11}, 32)
	cases := []struct {
		name string
		mut  func(s *KmsKeySet)
		trk  []byte
		want string
	}{
		{"wrong TrK", func(*KmsKeySet) {}, bytes.Repeat([]byte{0x22}, 32), "UserSigningKeySSK"},
		{"revoked", func(s *KmsKeySet) { s.Revoked = BoolPtr(true) }, trk, "revoked"},
		{"missing RSK", func(s *KmsKeySet) { s.UserDecryptKey = nil }, trk, "must carry"},
		{"bad UID", func(s *KmsKeySet) { s.UserID = "AQID" }, trk, "UserID"},
		{"negative period", func(s *KmsKeySet) { s.KeyPeriodNo = -1 }, trk, "negative"},
	}
	for _, c := range cases {
		set, _, _ := testKeySet(t, trk)
		c.mut(&set)
		if _, err := UnwrapKeySet(set, c.trk); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}
}
