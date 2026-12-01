// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sakke

// This file is an independent implementation of RFC 6508 and RFC 6509
// Parameter Set 1. It uses only the Go standard library. The formulas follow
// the RFC 6508 Simplified-BSD pseudocode; no third-party cryptographic source
// is incorporated.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"sync"
)

const (
	fieldElementSize = 128
	masterSecretSize = 128
)

var (
	fieldPrime = hexInteger(
		"997ABB1F0A563FDA65C61198DAD0657A416C0CE19CB48261BE9AE358B3E01A2E" +
			"F40AAB27E2FC0F1B228730D531A59CB0E791B39FF7C88A19356D27F4A666A6D0" +
			"E26C6487326B4CD4512AC5CD65681CE1B6AFF4A831852A82A7CF3C521C3C09AA" +
			"9F94D6AF56971F1FFCE3E82389857DB080C5DF10AC7ACE87666D807AFEA85FEB")
	groupOrder = hexInteger(
		"265EAEC7C2958FF69971846636B4195E905B0338672D20986FA6B8D62CF8068B" +
			"BD02AAC9F8BF03C6C8A1CC354C69672C39E46CE7FDF222864D5B49FD2999A9B4" +
			"389B1921CC9AD335144AB173595A07386DABFD2A0C614AA0A9F3CF14870F026A" +
			"A7E535ABD5A5C7C7FF38FA08E2615F6C203177C42B1EB3A1D99B601EBFAA17FB")
	basePoint = point{
		x: hexInteger(
			"53FC09EE332C29AD0A7990053ED9B52A2B1A2FD60AEC69C698B2F204B6FF7CBF" +
				"B5EDB6C0F6CE2308AB10DB9030B09E1043D5F22CDB9DFA55718BD9E7406CE890" +
				"9760AF765DD5BCCB337C86548B72F2E1A702C3397A60DE74A7C1514DBA66910D" +
				"D5CFB4CC80728D87EE9163A5B63F73EC80EC46C4967E0979880DC8ABEAE63895"),
		y: hexInteger(
			"0A8249063F6009F1F9F1F0533634A135D3E82016029906963D778D821E141178" +
				"F5EA69F4654EC2B9E7F7F5E5F0DE55F66B598CCF9A140B2E416CFF0CA9E032B9" +
				"70DAE117AD547C6CCAD696B5B7652FE0AC6F1E80164AA989492D979FC5A4D5F2" +
				"13515AD7E9CB99A980BDAD5AD5BB4636ADB9B5706A67DCDE75573FD71BEF16D7"),
	}
	pairingBase = hexInteger(
		"66FC2A432B6EA392148F15867D623068C6A87BD1FB94C41E27FABE658E015A87" +
			"371E94744C96FEDA449AE9563F8BC446CBFDA85D5D00EF577072DA8F541721BE" +
			"EE0FAED1828EAB90B99DFB0138C7843355DF0460B4A9FD74B4F1A32BCAFA1FFA" +
			"D682C033A7942BCCE3720F20B9B7B0403C8CAE87B7A0042ACDE0FAB36461EA46")
	twoTo128 = new(big.Int).Lsh(big.NewInt(1), 128)

	selfTestOnce sync.Once
	selfTestErr  error
)

type point struct {
	x, y *big.Int
	inf  bool
}

type fp2 struct {
	a, b *big.Int // a + i*b, i^2 = -1
}

// NativeProvider is the in-repository RFC 6508 implementation. When created
// without a master secret it provides KEM operations; with a master secret it
// also supplies KMS public-key and RSK issuance operations.
type NativeProvider struct {
	master *big.Int
}

// NewNativeKEM creates a Parameter Set 1 KEM that has no KMS master secret.
func NewNativeKEM() *NativeProvider { return &NativeProvider{} }

// NewNativeProvider creates a KMS provider from a canonical 128-byte master
// secret. The value must be in RFC 6508's range [2,q-1].
func NewNativeProvider(masterSecret []byte) (*NativeProvider, error) {
	if len(masterSecret) != masterSecretSize {
		return nil, fmt.Errorf("sakke: master secret is %d bytes, want %d", len(masterSecret), masterSecretSize)
	}
	z := new(big.Int).SetBytes(masterSecret)
	if z.Cmp(big.NewInt(2)) < 0 || z.Cmp(groupOrder) >= 0 {
		return nil, errors.New("sakke: master secret is outside [2,q-1]")
	}
	return &NativeProvider{master: z}, nil
}

// GenerateMasterSecret returns a uniformly sampled Parameter Set 1 KMS
// master secret in canonical 128-byte form.
func GenerateMasterSecret() ([]byte, error) {
	span := new(big.Int).Sub(groupOrder, big.NewInt(2))
	z, err := rand.Int(rand.Reader, span)
	if err != nil {
		return nil, fmt.Errorf("sakke: generate master secret: %w", err)
	}
	z.Add(z, big.NewInt(2))
	return fixedBytes(z, masterSecretSize), nil
}

func (p *NativeProvider) Health(context.Context) (Health, error) {
	selfTestOnce.Do(func() { selfTestErr = appendixASelfTest() })
	if selfTestErr != nil {
		return Health{}, fmt.Errorf("sakke: RFC 6508 Appendix A self-test: %w", selfTestErr)
	}
	h := Health{
		Implementation: "MMT pure-Go RFC 6508", Version: "1",
		ParameterSet: ParameterSet1, RFC6508AppendixA: true,
	}
	return h, ValidateHealth(h)
}

func (p *NativeProvider) PublicKey(context.Context) ([]byte, error) {
	if p == nil || p.master == nil {
		return nil, errors.New("sakke: KMS master secret is not configured")
	}
	z, err := scalarMult(basePoint, p.master)
	if err != nil {
		return nil, err
	}
	return encodePoint(z), nil
}

func (p *NativeProvider) IssueRSK(_ context.Context, identity []byte) ([]byte, error) {
	if p == nil || p.master == nil {
		return nil, errors.New("sakke: KMS master secret is not configured")
	}
	b, err := identityInteger(identity)
	if err != nil {
		return nil, err
	}
	denominator := new(big.Int).Add(b, p.master)
	denominator.Mod(denominator, groupOrder)
	inverse := new(big.Int).ModInverse(denominator, groupOrder)
	if inverse == nil {
		return nil, errors.New("sakke: identity has no RSK for this master secret")
	}
	rsk, err := scalarMult(basePoint, inverse)
	if err != nil {
		return nil, err
	}
	return encodePoint(rsk), nil
}

func (p *NativeProvider) Encapsulate(_ context.Context, publicKey, identity, ssv []byte) (Encapsulation, error) {
	if err := validateSSV("SSV", ssv); err != nil {
		return Encapsulation{}, err
	}
	z, err := parsePoint("public key Z_T", publicKey)
	if err != nil {
		return Encapsulation{}, err
	}
	b, err := identityInteger(identity)
	if err != nil {
		return Encapsulation{}, err
	}
	return encapsulate(z, b, identity, ssv)
}

func (p *NativeProvider) Derive(_ context.Context, publicKey, rskData, identity, encryptedSSV, auth []byte) ([]byte, error) {
	if err := validateSSV("encapsulated SSV", encryptedSSV); err != nil {
		return nil, err
	}
	z, err := parsePoint("public key Z_T", publicKey)
	if err != nil {
		return nil, err
	}
	rsk, err := parsePoint("receiver secret key", rskData)
	if err != nil {
		return nil, err
	}
	r, err := parsePoint("authentication point", auth)
	if err != nil {
		return nil, err
	}
	b, err := identityInteger(identity)
	if err != nil {
		return nil, err
	}
	return derive(z, rsk, r, b, identity, encryptedSSV)
}

func encapsulate(z point, b *big.Int, identity, ssv []byte) (Encapsulation, error) {
	rInput := make([]byte, 0, len(ssv)+len(identity))
	rInput = append(rInput, ssv...)
	rInput = append(rInput, identity...)
	r := hashToIntegerRange(rInput, groupOrder)
	bp, err := scalarMult(basePoint, b)
	if err != nil {
		return Encapsulation{}, err
	}
	publicForIdentity, err := addPoints(bp, z)
	if err != nil {
		return Encapsulation{}, err
	}
	auth, err := scalarMult(publicForIdentity, r)
	if err != nil {
		return Encapsulation{}, err
	}
	gr, err := pfPow(pairingBase, r)
	if err != nil {
		return Encapsulation{}, err
	}
	mask := fixedBytes(hashToIntegerRange(fixedBytes(gr, fieldElementSize), twoTo128), SSVSize)
	hint := make([]byte, SSVSize)
	for i := range hint {
		hint[i] = ssv[i] ^ mask[i]
	}
	return Encapsulation{EncryptedSSV: hint, Auth: encodePoint(auth)}, nil
}

func derive(z, rsk, auth point, b *big.Int, identity, hint []byte) ([]byte, error) {
	bp, err := scalarMult(basePoint, b)
	if err != nil {
		return nil, err
	}
	publicForIdentity, err := addPoints(bp, z)
	if err != nil {
		return nil, err
	}
	// RFC 6508 section 6.1.2 requires RSK validation before use.
	checkRSK, err := pairing(publicForIdentity, rsk)
	if err != nil {
		return nil, fmt.Errorf("sakke: validate RSK: %w", err)
	}
	if checkRSK.Cmp(pairingBase) != 0 {
		return nil, errors.New("sakke: receiver secret key validation failed")
	}
	w, err := pairing(auth, rsk)
	if err != nil {
		return nil, fmt.Errorf("sakke: pairing: %w", err)
	}
	mask := fixedBytes(hashToIntegerRange(fixedBytes(w, fieldElementSize), twoTo128), SSVSize)
	ssv := make([]byte, SSVSize)
	for i := range ssv {
		ssv[i] = hint[i] ^ mask[i]
	}
	rInput := make([]byte, 0, len(ssv)+len(identity))
	rInput = append(rInput, ssv...)
	rInput = append(rInput, identity...)
	r := hashToIntegerRange(rInput, groupOrder)
	test, err := scalarMult(publicForIdentity, r)
	if err != nil {
		wipeBytes(ssv)
		return nil, err
	}
	if subtle.ConstantTimeCompare(encodePoint(test), encodePoint(auth)) != 1 {
		wipeBytes(ssv)
		return nil, errors.New("sakke: encapsulated SSV authentication failed")
	}
	return ssv, nil
}

func hashToIntegerRange(input []byte, modulus *big.Int) *big.Int {
	a := sha256.Sum256(input)
	ceilLog2 := modulus.BitLen()
	if isPowerOfTwo(modulus) {
		ceilLog2--
	}
	blocks := (ceilLog2 + sha256.Size*8 - 1) / (sha256.Size * 8)
	h := make([]byte, sha256.Size)
	v := make([]byte, 0, blocks*sha256.Size)
	for i := 0; i < blocks; i++ {
		nextH := sha256.Sum256(h)
		h = append(h[:0], nextH[:]...)
		material := make([]byte, 0, 2*sha256.Size)
		material = append(material, h...)
		material = append(material, a[:]...)
		vi := sha256.Sum256(material)
		v = append(v, vi[:]...)
	}
	return new(big.Int).Mod(new(big.Int).SetBytes(v), modulus)
}

func pairing(r, qPoint point) (*big.Int, error) {
	if r.inf || qPoint.inf {
		return nil, errors.New("pairing input is infinity")
	}
	v := fp2{a: big.NewInt(1), b: new(big.Int)}
	cPoint := clonePoint(r)
	loop := new(big.Int).Sub(groupOrder, big.NewInt(1))
	for bit := loop.BitLen() - 2; bit >= 0; bit-- {
		lambda, err := doubleSlope(cPoint)
		if err != nil {
			return nil, err
		}
		line := pairingLine(lambda, qPoint, cPoint)
		v = fp2Mul(fp2Square(v), line)
		cPoint, err = doublePoint(cPoint)
		if err != nil {
			return nil, err
		}
		if loop.Bit(bit) == 1 {
			lambda, err = addSlope(cPoint, r)
			if err != nil {
				return nil, err
			}
			line = pairingLine(lambda, qPoint, cPoint)
			v = fp2Mul(v, line)
			cPoint, err = addPoints(cPoint, r)
			if err != nil {
				return nil, err
			}
		}
	}
	c := new(big.Int).Add(fieldPrime, big.NewInt(1))
	c.Div(c, groupOrder)
	t := fp2Pow(v, c)
	inv := new(big.Int).ModInverse(t.a, fieldPrime)
	if inv == nil {
		return nil, errors.New("pairing representative has zero real component")
	}
	return fMul(t.b, inv), nil
}

func pairingLine(lambda *big.Int, qPoint, cPoint point) fp2 {
	real := fSub(fMul(lambda, fAdd(qPoint.x, cPoint.x)), cPoint.y)
	return fp2{a: real, b: cloneInt(qPoint.y)}
}

func pfPow(base, exponent *big.Int) (*big.Int, error) {
	result := new(big.Int) // PF identity has representative zero.
	x := cloneInt(base)
	for bit := exponent.BitLen() - 1; bit >= 0; bit-- {
		var err error
		result, err = pfMul(result, result)
		if err != nil {
			return nil, err
		}
		if exponent.Bit(bit) == 1 {
			result, err = pfMul(result, x)
			if err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

func pfMul(a, b *big.Int) (*big.Int, error) {
	numerator := fAdd(a, b)
	denominator := fSub(big.NewInt(1), fMul(a, b))
	inverse := new(big.Int).ModInverse(denominator, fieldPrime)
	if inverse == nil {
		return nil, errors.New("PF_p multiplication reached the order-2 element")
	}
	return fMul(numerator, inverse), nil
}

func scalarMult(p point, scalar *big.Int) (point, error) {
	if scalar.Sign() < 0 {
		return point{}, errors.New("negative scalar")
	}
	result := point{inf: true}
	addend := clonePoint(p)
	var err error
	for bit := 0; bit < scalar.BitLen(); bit++ {
		if scalar.Bit(bit) == 1 {
			result, err = addPoints(result, addend)
			if err != nil {
				return point{}, err
			}
		}
		addend, err = doublePoint(addend)
		if err != nil {
			return point{}, err
		}
	}
	return result, nil
}

func addPoints(a, b point) (point, error) {
	if a.inf {
		return clonePoint(b), nil
	}
	if b.inf {
		return clonePoint(a), nil
	}
	if a.x.Cmp(b.x) == 0 {
		if fAdd(a.y, b.y).Sign() == 0 {
			return point{inf: true}, nil
		}
		return doublePoint(a)
	}
	lambda, err := addSlope(a, b)
	if err != nil {
		return point{}, err
	}
	return pointFromSlope(a, b, lambda), nil
}

func doublePoint(a point) (point, error) {
	if a.inf || a.y.Sign() == 0 {
		return point{inf: true}, nil
	}
	lambda, err := doubleSlope(a)
	if err != nil {
		return point{}, err
	}
	return pointFromSlope(a, a, lambda), nil
}

func pointFromSlope(a, b point, lambda *big.Int) point {
	x := fSub(fSub(fMul(lambda, lambda), a.x), b.x)
	y := fSub(fMul(lambda, fSub(a.x, x)), a.y)
	return point{x: x, y: y}
}

func doubleSlope(a point) (*big.Int, error) {
	numerator := fMul(big.NewInt(3), fSub(fMul(a.x, a.x), big.NewInt(1)))
	denominator := fMul(big.NewInt(2), a.y)
	inv := new(big.Int).ModInverse(denominator, fieldPrime)
	if inv == nil {
		return nil, errors.New("point doubling has no slope")
	}
	return fMul(numerator, inv), nil
}

func addSlope(a, b point) (*big.Int, error) {
	numerator := fSub(a.y, b.y)
	denominator := fSub(a.x, b.x)
	inv := new(big.Int).ModInverse(denominator, fieldPrime)
	if inv == nil {
		return nil, errors.New("point addition has no finite slope")
	}
	return fMul(numerator, inv), nil
}

func parsePoint(label string, encoded []byte) (point, error) {
	if err := ValidateRawPoint(label, encoded); err != nil {
		return point{}, err
	}
	x := new(big.Int).SetBytes(encoded[1 : 1+fieldElementSize])
	y := new(big.Int).SetBytes(encoded[1+fieldElementSize:])
	if x.Cmp(fieldPrime) >= 0 || y.Cmp(fieldPrime) >= 0 {
		return point{}, fmt.Errorf("sakke: %s coordinate is outside F_p", label)
	}
	p := point{x: x, y: y}
	if !onCurve(p) {
		return point{}, fmt.Errorf("sakke: %s is not on the Parameter Set 1 curve", label)
	}
	check, err := scalarMult(p, groupOrder)
	if err != nil || !check.inf {
		return point{}, fmt.Errorf("sakke: %s is not in the order-q subgroup", label)
	}
	return p, nil
}

func onCurve(p point) bool {
	if p.inf {
		return false
	}
	left := fMul(p.y, p.y)
	right := fSub(fMul(fMul(p.x, p.x), p.x), fMul(big.NewInt(3), p.x))
	return left.Cmp(right) == 0
}

func encodePoint(p point) []byte {
	if p.inf {
		return nil
	}
	out := make([]byte, RawPointSize)
	out[0] = 0x04
	copy(out[1:1+fieldElementSize], fixedBytes(p.x, fieldElementSize))
	copy(out[1+fieldElementSize:], fixedBytes(p.y, fieldElementSize))
	return out
}

func identityInteger(identity []byte) (*big.Int, error) {
	if len(identity) == 0 || len(identity) > fieldElementSize {
		return nil, fmt.Errorf("sakke: identity must be 1..%d bytes", fieldElementSize)
	}
	b := new(big.Int).SetBytes(identity)
	if b.Cmp(big.NewInt(2)) < 0 || b.Cmp(groupOrder) >= 0 {
		return nil, errors.New("sakke: identity integer is outside [2,q-1]")
	}
	return b, nil
}

func fp2Mul(x, y fp2) fp2 {
	return fp2{
		a: fSub(fMul(x.a, y.a), fMul(x.b, y.b)),
		b: fAdd(fMul(x.a, y.b), fMul(x.b, y.a)),
	}
}

func fp2Square(x fp2) fp2 { return fp2Mul(x, x) }

func fp2Pow(base fp2, exponent *big.Int) fp2 {
	result := fp2{a: big.NewInt(1), b: new(big.Int)}
	for bit := exponent.BitLen() - 1; bit >= 0; bit-- {
		result = fp2Square(result)
		if exponent.Bit(bit) == 1 {
			result = fp2Mul(result, base)
		}
	}
	return result
}

func fAdd(a, b *big.Int) *big.Int { return fMod(new(big.Int).Add(a, b)) }
func fSub(a, b *big.Int) *big.Int { return fMod(new(big.Int).Sub(a, b)) }
func fMul(a, b *big.Int) *big.Int { return fMod(new(big.Int).Mul(a, b)) }
func fMod(a *big.Int) *big.Int    { return new(big.Int).Mod(a, fieldPrime) }

func fixedBytes(x *big.Int, size int) []byte {
	out := make([]byte, size)
	x.FillBytes(out)
	return out
}

func cloneInt(x *big.Int) *big.Int { return new(big.Int).Set(x) }

func clonePoint(p point) point {
	if p.inf {
		return point{inf: true}
	}
	return point{x: cloneInt(p.x), y: cloneInt(p.y)}
}

func isPowerOfTwo(x *big.Int) bool {
	if x.Sign() <= 0 {
		return false
	}
	m := new(big.Int).Sub(x, big.NewInt(1))
	return new(big.Int).And(new(big.Int).Set(x), m).Sign() == 0
}

func hexInteger(value string) *big.Int {
	x, ok := new(big.Int).SetString(value, 16)
	if !ok {
		panic("invalid SAKKE parameter")
	}
	return x
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func appendixASelfTest() error {
	if !onCurve(basePoint) {
		return errors.New("base point is not on curve")
	}
	qP, err := scalarMult(basePoint, groupOrder)
	if err != nil || !qP.inf {
		return errors.New("base point order mismatch")
	}
	r := hashToIntegerRange(append(append([]byte(nil), rfcSSV...), rfcIdentity...), groupOrder)
	if !bytes.Equal(fixedBytes(r, fieldElementSize), rfcR) {
		return errors.New("HashToIntegerRange vector mismatch")
	}
	z, err := parsePoint("Appendix A public key", rfcPublicKey)
	if err != nil {
		return err
	}
	b, err := identityInteger(rfcIdentity)
	if err != nil {
		return err
	}
	enc, err := encapsulate(z, b, rfcIdentity, rfcSSV)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(enc.EncryptedSSV, rfcEncryptedSSV) != 1 || subtle.ConstantTimeCompare(enc.Auth, rfcAuth) != 1 {
		return errors.New("encapsulation vector mismatch")
	}
	rsk, err := parsePoint("Appendix A RSK", rfcRSK)
	if err != nil {
		return err
	}
	auth, err := parsePoint("Appendix A auth", rfcAuth)
	if err != nil {
		return err
	}
	ssv, err := derive(z, rsk, auth, b, rfcIdentity, rfcEncryptedSSV)
	if err != nil {
		return err
	}
	defer wipeBytes(ssv)
	if subtle.ConstantTimeCompare(ssv, rfcSSV) != 1 {
		return errors.New("derivation vector mismatch")
	}
	return nil
}

var (
	rfcPublicKey = mustHexBytes("04" +
		"5958EF1B1679BF099B3A030DF255AA6A23C1D8F143D4D23F753E69BD27A832F38CB4AD53DDEF4260B0FE8BB45C4C1FF510EFFE300367A37B61F701D914AEF09724825FA0707D61A6DFF4FBD7273566CDDE352A0B04B7C16A78309BE640697DE747613A5FC195E8B9F328852A579DB8F99B1D0034479EA9C5595F47C4B2F54FF2" +
		"1508D37514DCF7A8E143A6058C09A6BF2C9858CA37C258065AE6BF7532BC8B5B63383866E0753C5AC0E72709F8445F2E6178E065857E0EDA10F68206B63505ED87E534FB2831FF957FB7DC619DAE61301EEACC2FDA3680EA4999258A833CEA8FC67C6D19487FB449059F26CC8AAB655AB58B7CC796E24E9A394095754F5F8BAE")
	rfcRSK = mustHexBytes("04" +
		"93AF67E5007BA6E6A80DA793DA300FA4B52D0A74E25E6E7B2B3D6EE9D18A9B5C5023597BD82D8062D34019563BA1D25C0DC56B7B979D74AA50F29FBF11CC2C93F5DFCA615E609279F6175CEADB00B58C6BEE1E7A2A47C4F0C456F05259A6FA94A634A40DAE1DF593D4FECF688D5FC678BE7EFC6DF3D6835325B83B2C6E69036B" +
		"155F0A27241094B04BFB0BDFAC6C670A65C325D39A069F03659D44CA27D3BE8DF311172B554160181CBE94A2A783320CED590BC42644702CF371271E496BF20F588B78A1BC01ECBB6559934BDD2FB65D2884318A33D1A42ADF5E33CC5800280B28356497F87135BAB9612A17260424409AC15FEE996B744C332151235DECB0F5")
	rfcIdentity     = mustHexBytes("323031312D30320074656C3A2B34343737303039303031323300")
	rfcSSV          = mustHexBytes("123456789ABCDEF0123456789ABCDEF0")
	rfcEncryptedSSV = mustHexBytes("89E0BC661AA1E91638E6ACC84E496507")
	rfcAuth         = mustHexBytes("04" +
		"44E8AD44AB8592A6A5A3DDCA5CF896C718043606A01D650DEF37A01F37C228C332FC317354E2C274D4DAF8AD001054C76CE57971C6F4486D5723043261C506EBF5BE438F53DE04F067C776E0DD3B71A6290133283725A532F21AF145126DC1D777ECC27BE50835BD28098B8A73D9F801D893793A41FF5C49B87E79F2BE4D56CE" +
		"557E134AD85BB1D4B9CE4F8BE4B08A12BABF55B1D6F1D7A638019EA28E15AB1C9F76375FDD1210D4F4351B9A009486B7F3ED46C965DED2D80DADE4F38C6721D52C3AD103A10EBD2959248B4EF006836BF097448E6107C9EDEE9FB704823DF199F832C905AE45F8A247A072D8EF729EABC5E27574B07739B34BE74A532F747B86")
	rfcR = mustHexBytes(
		"13EE3E1B8DAC5DB168B1CEB32F0566A4C273693F78BAFFA2A2EE6A686E6BD90F" +
			"8206CCAB84E7F42ED39BD4FB131012ECCA2ECD2119414560C17CAB46B956A80F" +
			"58A3302EB3E2C9A228FBA7ED34D8ACA2392DA1FFB0B17B2320AE09AAEDFD0235" +
			"F6FE0EB65337A63F9CC97728B8E5AD0460FADE144369AA5B2166213247712096")
)

func mustHexBytes(value string) []byte {
	x := hexInteger(value)
	return fixedBytes(x, (len(value)+1)/2)
}
