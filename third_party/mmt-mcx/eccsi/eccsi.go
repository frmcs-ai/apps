// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package eccsi

import (
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/big"
)

// Curve is the NIST P-256 curve — RFC 6507 permits any curve that
// fits the generic algorithm; P-256 is the profile mandated by
// 3GPP TS 33.180 F.2 UserIdFormat "2".
var Curve = elliptic.P256()

// Point represents an elliptic-curve point on Curve.
type Point struct {
	X, Y *big.Int
}

// Bytes returns the uncompressed SEC1 encoding of p (0x04 || X || Y,
// left-padded to the curve byte size).
func (p Point) Bytes() []byte {
	byteLen := (Curve.Params().BitSize + 7) / 8
	out := make([]byte, 1+2*byteLen)
	out[0] = 0x04
	p.X.FillBytes(out[1 : 1+byteLen])
	p.Y.FillBytes(out[1+byteLen:])
	return out
}

// ParsePoint decodes an uncompressed SEC1 point.
func ParsePoint(buf []byte) (Point, error) {
	byteLen := (Curve.Params().BitSize + 7) / 8
	if len(buf) != 1+2*byteLen || buf[0] != 0x04 {
		return Point{}, fmt.Errorf("eccsi: invalid point encoding (len=%d)", len(buf))
	}
	x := new(big.Int).SetBytes(buf[1 : 1+byteLen])
	y := new(big.Int).SetBytes(buf[1+byteLen:])
	if !Curve.IsOnCurve(x, y) {
		return Point{}, errors.New("eccsi: point not on curve")
	}
	return Point{X: x, Y: y}, nil
}

// KMSKey is the KMS root key-pair per RFC 6507 §4.1:
//
//   - KSAK (KMS Secret Authentication Key) — private scalar.
//   - KPAK (KMS Public Authentication Key) — KSAK · G.
//
// The KMS publishes KPAK in its Root KMS Certificate (TS 33.180
// D.3.2 PubAuthKey) so any party can verify SSK/PVT pairs.
type KMSKey struct {
	KSAK *big.Int
	KPAK Point
}

// GenerateKMSKey creates a fresh KMS root key-pair using rng.
func GenerateKMSKey(rng io.Reader) (*KMSKey, error) {
	if rng == nil {
		rng = rand.Reader
	}
	n := Curve.Params().N
	ksak, err := randScalar(rng, n)
	if err != nil {
		return nil, err
	}
	x, y := Curve.ScalarBaseMult(ksak.Bytes())
	return &KMSKey{KSAK: ksak, KPAK: Point{X: x, Y: y}}, nil
}

// NewKMSKeyFromSecret reconstructs a persistent RFC 6507 KMS root from its
// canonical 32-byte big-endian secret scalar.
func NewKMSKeyFromSecret(secret []byte) (*KMSKey, error) {
	byteLen := (Curve.Params().BitSize + 7) / 8
	if len(secret) != byteLen {
		return nil, fmt.Errorf("eccsi: KSAK is %d bytes, want %d", len(secret), byteLen)
	}
	ksak := new(big.Int).SetBytes(secret)
	if ksak.Sign() <= 0 || ksak.Cmp(Curve.Params().N) >= 0 {
		return nil, errors.New("eccsi: KSAK is outside [1,n-1]")
	}
	x, y := Curve.ScalarBaseMult(secret)
	return &KMSKey{KSAK: ksak, KPAK: Point{X: x, Y: y}}, nil
}

// SecretBytes returns the canonical 32-byte KSAK representation for transfer
// to an encrypted custody provider. Callers must wipe the returned copy.
func (k *KMSKey) SecretBytes() ([]byte, error) {
	if k == nil || k.KSAK == nil || k.KSAK.Sign() <= 0 || k.KSAK.Cmp(Curve.Params().N) >= 0 {
		return nil, errors.New("eccsi: invalid KMS key")
	}
	out := make([]byte, (Curve.Params().BitSize+7)/8)
	k.KSAK.FillBytes(out)
	return out, nil
}

// UserKeyPair is a per-user signing credential issued by the KMS
// (RFC 6507 §4.2):
//
//   - PVT (Public Validation Token) — v · G.
//   - SSK (Secret Signing Key) — (KSAK + HS · v) mod n, where HS is
//     a hash combining the identifier and KPAK.
//
// Identifier is the MCX identity string (e.g. "sip:user@mcptt.example"
// || period || key-period-number) the key is bound to. The verifier
// reconstructs HS locally during signature validation, so SSK is
// never transmitted beyond the user's client.
type UserKeyPair struct {
	Identifier []byte
	SSK        *big.Int
	PVT        Point
}

// IssueUserKey runs the KMS side of RFC 6507 §4.2: given KMSKey and
// an identifier, generate (SSK, PVT). rng, if nil, uses crypto/rand.
func IssueUserKey(kms *KMSKey, identifier []byte, rng io.Reader) (*UserKeyPair, error) {
	if kms == nil {
		return nil, errors.New("eccsi: nil KMS key")
	}
	if rng == nil {
		rng = rand.Reader
	}
	n := Curve.Params().N
	v, err := randScalar(rng, n)
	if err != nil {
		return nil, err
	}
	pvtX, pvtY := Curve.ScalarBaseMult(v.Bytes())
	pvt := Point{X: pvtX, Y: pvtY}

	hs := computeHS(identifier, pvt, kms.KPAK, n)
	// SSK = (KSAK + HS * v) mod n.
	prod := new(big.Int).Mul(hs, v)
	ssk := new(big.Int).Add(kms.KSAK, prod)
	ssk.Mod(ssk, n)

	return &UserKeyPair{
		Identifier: append([]byte(nil), identifier...),
		SSK:        ssk,
		PVT:        pvt,
	}, nil
}

// Signature is a (r, s, PVT) tuple as defined in §5.2.1. Wire
// encoding per RFC 6507 §3.3: N||N||2*N+1 bytes.
type Signature struct {
	R, S *big.Int
	PVT  Point
}

// Sign produces an ECCSI signature over message using the user's
// key pair and the KMS root (needed to recompute HS).
func Sign(user *UserKeyPair, kpak Point, message []byte, rng io.Reader) (Signature, error) {
	if user == nil {
		return Signature{}, errors.New("eccsi: nil user key")
	}
	if rng == nil {
		rng = rand.Reader
	}
	n := Curve.Params().N
	for {
		// 1. j random in [1, n-1].
		j, err := randScalar(rng, n)
		if err != nil {
			return Signature{}, err
		}
		// 2. J = j * G; r = J_x mod n.
		jx, _ := Curve.ScalarBaseMult(j.Bytes())
		r := new(big.Int).Mod(jx, n)
		if r.Sign() == 0 {
			continue
		}
		// 3. HS = hash(G || KPAK || ID || PVT)
		hs := computeHS(user.Identifier, user.PVT, kpak, n)
		// 4. HE = hash(HS || r || M)
		he := hashHE(hs, r, message, n)
		// 5. s = j * (HE + r * SSK)^{-1}  mod n   (RFC 6507 §5.2.1)
		rSSK := new(big.Int).Mul(r, user.SSK)
		rSSK.Mod(rSSK, n)
		sum := new(big.Int).Add(he, rSSK)
		sum.Mod(sum, n)
		sumInv := new(big.Int).ModInverse(sum, n)
		if sumInv == nil {
			continue
		}
		s := new(big.Int).Mul(j, sumInv)
		s.Mod(s, n)
		if s.Sign() == 0 {
			continue
		}
		return Signature{R: r, S: s, PVT: user.PVT}, nil
	}
}

// Verify checks sig against (identifier, kpak, message) per §5.2.2.
func Verify(identifier []byte, kpak Point, message []byte, sig Signature) error {
	n := Curve.Params().N
	if sig.R == nil || sig.S == nil || sig.R.Sign() == 0 || sig.S.Sign() == 0 {
		return errors.New("eccsi: r or s is zero")
	}
	if sig.R.Cmp(n) >= 0 || sig.S.Cmp(n) >= 0 {
		return errors.New("eccsi: r or s out of range")
	}
	if !Curve.IsOnCurve(sig.PVT.X, sig.PVT.Y) {
		return errors.New("eccsi: PVT not on curve")
	}

	// Y = [HS]PVT + KPAK
	hs := computeHS(identifier, sig.PVT, kpak, n)
	pvtScaledX, pvtScaledY := Curve.ScalarMult(sig.PVT.X, sig.PVT.Y, hs.Bytes())
	yX, yY := Curve.Add(pvtScaledX, pvtScaledY, kpak.X, kpak.Y)

	// HE = hash(HS || r || M)
	he := hashHE(hs, sig.R, message, n)

	// J = [s]([HE]G + [r]Y)
	geX, geY := Curve.ScalarBaseMult(he.Bytes())
	yrX, yrY := Curve.ScalarMult(yX, yY, sig.R.Bytes())
	sumX, sumY := Curve.Add(geX, geY, yrX, yrY)
	jX, _ := Curve.ScalarMult(sumX, sumY, sig.S.Bytes())

	// Accept iff r ≡ J_x (mod n).
	check := new(big.Int).Mod(jX, n)
	if check.Cmp(sig.R) != 0 {
		return errors.New("eccsi: signature verification failed")
	}
	return nil
}

// computeHS = hash(G || KPAK || ID || PVT) mod n.
func computeHS(id []byte, pvt, kpak Point, n *big.Int) *big.Int {
	h := sha256.New()
	// Base point G.
	gx, gy := Curve.Params().Gx, Curve.Params().Gy
	h.Write(Point{X: gx, Y: gy}.Bytes())
	h.Write(kpak.Bytes())
	h.Write(id)
	h.Write(pvt.Bytes())
	hs := new(big.Int).SetBytes(h.Sum(nil))
	hs.Mod(hs, n)
	return hs
}

// hashHE = hash(HS || r || M) mod n.
func hashHE(hs, r *big.Int, message []byte, n *big.Int) *big.Int {
	byteLen := (Curve.Params().BitSize + 7) / 8
	h := sha256.New()
	var b [32]byte
	hs.FillBytes(b[:])
	h.Write(b[:byteLen])
	r.FillBytes(b[:])
	h.Write(b[:byteLen])
	h.Write(message)
	he := new(big.Int).SetBytes(h.Sum(nil))
	he.Mod(he, n)
	return he
}

// randScalar returns a random integer in [1, max-1].
func randScalar(rng io.Reader, max *big.Int) (*big.Int, error) {
	for {
		k, err := rand.Int(rng, max)
		if err != nil {
			return nil, fmt.Errorf("eccsi: random scalar: %w", err)
		}
		if k.Sign() != 0 {
			return k, nil
		}
	}
}
