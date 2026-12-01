// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"

	"github.com/makemytechnology/mmt-mcx/eccsi"
)

// Wire sizes of the wrapped user keys. The KMS pads the SEC1 point
// encodings to the AES Key Wrap 8-octet alignment (RFC 3394 §2.2.1);
// the receiver consumes the canonical leading bytes.
const (
	sskSize          = 32        // P-256 scalar (RFC 6507 §4.2)
	pvtSize          = 65        // uncompressed P-256 point (RFC 6507 §3.3)
	rskSize          = 2*128 + 1 // RFC 6508 Parameter Set 1 point
	pvtWrappedSize   = 72        // pvtSize padded to a multiple of 8
	rskWrappedSize   = 264       // rskSize padded to a multiple of 8
	userIDSize       = 32        // TS 33.180 F.2.1.1 UID
	userIDBase64Size = 44        // base64 of 32 octets
	_                = userIDBase64Size
)

// UserKeys are the plaintext user keys of a KmsKeySet (TS 33.180
// Table D.3.3.2-1): the ECCSI SSK and PVT, the SAKKE RSK, and the UID
// they were issued for.
type UserKeys struct {
	UserURI string
	KMSURI  string
	// UID is the decoded UserID: the MIKEY-SAKKE UID of F.2.1.1 the
	// keys are bound to.
	UID [userIDSize]byte
	// KeyPeriodNo is P5 of F.2.1.1 for that UID.
	KeyPeriodNo uint64
	SSK         *big.Int
	PVT         eccsi.Point
	RSK         []byte
}

// Signer returns the ECCSI key pair for signing as this user.
func (u *UserKeys) Signer() *eccsi.UserKeyPair {
	return &eccsi.UserKeyPair{Identifier: u.UID[:], SSK: u.SSK, PVT: u.PVT}
}

// UnwrapKeySet recovers the user keys from a KmsKeySet using the
// shared Transport Key TrK (TS 33.180 D.3.3, D.3.4.1): each key field
// is an <xenc:EncryptedKey> wrapped with AES-256 Key Wrap. A key set
// that is revoked, lacks any of the three keys, or whose UserID is
// not a 256-bit UID is refused.
func UnwrapKeySet(set KmsKeySet, trk []byte) (*UserKeys, error) {
	if set.Revoked != nil && *set.Revoked {
		return nil, errors.New("kmsmsg: key set is revoked (TS 33.180 D.3.3.2)")
	}
	if set.UserSigningKeySSK == nil || set.UserPubTokenPVT == nil || set.UserDecryptKey == nil {
		return nil, errors.New("kmsmsg: key set must carry UserSigningKeySSK, UserPubTokenPVT and UserDecryptKey (TS 33.180 D.3.3.2)")
	}
	if set.KeyPeriodNo < 0 {
		return nil, fmt.Errorf("kmsmsg: key set KeyPeriodNo %d is negative", set.KeyPeriodNo)
	}
	uidRaw, err := base64.StdEncoding.DecodeString(set.UserID)
	if err != nil || len(uidRaw) != userIDSize {
		return nil, errors.New("kmsmsg: key set UserID is not a base64 256-bit UID (TS 33.180 F.2.1.1)")
	}
	out := &UserKeys{UserURI: set.UserUri, KMSURI: set.KmsUri, KeyPeriodNo: uint64(set.KeyPeriodNo)}
	copy(out.UID[:], uidRaw)

	ssk, err := unwrapField("UserSigningKeySSK", set.UserSigningKeySSK, trk, sskSize)
	if err != nil {
		return nil, err
	}
	out.SSK = new(big.Int).SetBytes(ssk)
	if out.SSK.Sign() == 0 {
		return nil, errors.New("kmsmsg: SSK is zero")
	}
	pvtPadded, err := unwrapField("UserPubTokenPVT", set.UserPubTokenPVT, trk, pvtWrappedSize)
	if err != nil {
		return nil, err
	}
	if !allZero(pvtPadded[pvtSize:]) {
		return nil, errors.New("kmsmsg: UserPubTokenPVT padding is not zero")
	}
	pvt, err := eccsi.ParsePoint(pvtPadded[:pvtSize])
	if err != nil {
		return nil, fmt.Errorf("kmsmsg: UserPubTokenPVT: %w", err)
	}
	out.PVT = pvt
	rskPadded, err := unwrapField("UserDecryptKey", set.UserDecryptKey, trk, rskWrappedSize)
	if err != nil {
		return nil, err
	}
	if !allZero(rskPadded[rskSize:]) {
		return nil, errors.New("kmsmsg: UserDecryptKey padding is not zero")
	}
	out.RSK = append([]byte(nil), rskPadded[:rskSize]...)
	return out, nil
}

func unwrapField(name string, ek *EncKeyContent, trk []byte, want int) ([]byte, error) {
	if ek.EncryptedKey == nil {
		return nil, fmt.Errorf("kmsmsg: %s carries no EncryptedKey", name)
	}
	plain, err := ek.EncryptedKey.Unwrap(trk)
	if err != nil {
		return nil, fmt.Errorf("kmsmsg: %s: %w", name, err)
	}
	if len(plain) != want {
		return nil, fmt.Errorf("kmsmsg: %s unwrapped to %d octets, want %d", name, len(plain), want)
	}
	return plain, nil
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}
