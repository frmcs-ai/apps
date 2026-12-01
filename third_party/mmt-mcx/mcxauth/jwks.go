// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// JWKS client + JWT signature verification for ID tokens and access
// tokens issued by the MCX IdMS. TS 33.180 B.11 delegates token
// validation to OpenID Connect §3.1.3.7 (ID tokens) and RFC 7519
// (access tokens) — both require verifying the JWS signature against
// the issuer's JSON Web Key Set.

// JWK is one entry in a JSON Web Key Set per RFC 7517.
type JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid,omitempty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	// RSA
	N string `json:"n,omitempty"`
	E string `json:"e,omitempty"`
	// EC
	Crv string `json:"crv,omitempty"`
	X   string `json:"x,omitempty"`
	Y   string `json:"y,omitempty"`
	// X.509
	X5c []string `json:"x5c,omitempty"`
	X5t string   `json:"x5t,omitempty"`
}

// JWKS is a set of JWKs.
type JWKS struct {
	Keys []JWK `json:"keys"`
}

// PublicKey converts a JWK into a Go crypto public key
// (*rsa.PublicKey or *ecdsa.PublicKey).
func (k JWK) PublicKey() (any, error) {
	switch k.Kty {
	case "RSA":
		if len(k.X5c) > 0 {
			return parseX5c(k.X5c[0])
		}
		if k.N == "" || k.E == "" {
			return nil, errors.New("mcxauth: RSA JWK missing n/e")
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			return nil, fmt.Errorf("mcxauth: decode RSA n: %w", err)
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			return nil, fmt.Errorf("mcxauth: decode RSA e: %w", err)
		}
		e := 0
		for _, b := range eBytes {
			e = e<<8 | int(b)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}, nil
	case "EC":
		if len(k.X5c) > 0 {
			return parseX5c(k.X5c[0])
		}
		var curve elliptic.Curve
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return nil, fmt.Errorf("mcxauth: unsupported EC curve %q", k.Crv)
		}
		if k.X == "" || k.Y == "" {
			return nil, errors.New("mcxauth: EC JWK missing x/y")
		}
		xB, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil {
			return nil, fmt.Errorf("mcxauth: decode EC x: %w", err)
		}
		yB, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil {
			return nil, fmt.Errorf("mcxauth: decode EC y: %w", err)
		}
		return &ecdsa.PublicKey{Curve: curve, X: new(big.Int).SetBytes(xB), Y: new(big.Int).SetBytes(yB)}, nil
	default:
		return nil, fmt.Errorf("mcxauth: unsupported JWK kty %q", k.Kty)
	}
}

func parseX5c(b64 string) (any, error) {
	der, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		// Some JWKS encode x5c using base64url.
		der, err = base64.RawStdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("mcxauth: decode x5c: %w", err)
		}
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		pemDecoded, _ := pem.Decode([]byte(b64))
		if pemDecoded != nil {
			cert, err = x509.ParseCertificate(pemDecoded.Bytes)
		}
		if err != nil {
			return nil, fmt.Errorf("mcxauth: parse x5c certificate: %w", err)
		}
	}
	return cert.PublicKey, nil
}

// ErrJWKSUnavailable marks a failure to obtain the issuer's public
// keys — the endpoint was unreachable, answered non-200, or returned
// something that is not a JWKS. It is deliberately distinct from a
// token rejection: a resource server that cannot fetch the key set
// cannot judge any credential, and answering 401 in that state tells
// every operator their credentials are wrong when the truth is that
// the service is broken. Callers answer 503 on this.
var ErrJWKSUnavailable = errors.New("mcxauth: JWKS unavailable")

// JWKSClient fetches and caches a JWKS document from the IdMS. The
// cache is refreshed automatically when a kid is not found (with a
// short cooldown to prevent hot-looping on missing keys).
type JWKSClient struct {
	// JWKSURL is the IdMS JWKS endpoint URL.
	JWKSURL string
	// HTTP, if nil, uses http.DefaultClient.
	HTTP *http.Client
	// MinRefreshInterval caps how often a miss can trigger a refresh.
	// Zero uses the sensible default of 30 seconds.
	MinRefreshInterval time.Duration

	mu          sync.Mutex
	keys        map[string]JWK
	lastRefresh time.Time
}

// Get returns the JWK with matching kid. On a miss, refetches the
// JWKS and retries once (subject to MinRefreshInterval).
func (c *JWKSClient) Get(ctx context.Context, kid string) (JWK, error) {
	c.mu.Lock()
	if k, ok := c.keys[kid]; ok {
		c.mu.Unlock()
		return k, nil
	}
	canRefresh := time.Since(c.lastRefresh) >= c.minRefresh()
	c.mu.Unlock()

	if !canRefresh {
		return JWK{}, fmt.Errorf("mcxauth: kid %q not found (recent refresh, cooldown)", kid)
	}
	if err := c.Refresh(ctx); err != nil {
		return JWK{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if k, ok := c.keys[kid]; ok {
		return k, nil
	}
	return JWK{}, fmt.Errorf("mcxauth: kid %q not found in JWKS after refresh", kid)
}

// Refresh unconditionally re-fetches the JWKS.
func (c *JWKSClient) Refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.JWKSURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: fetch %s: %v", ErrJWKSUnavailable, c.JWKSURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s returned %d", ErrJWKSUnavailable, c.JWKSURL, resp.StatusCode)
	}
	var set JWKS
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return fmt.Errorf("%w: decode %s: %v", ErrJWKSUnavailable, c.JWKSURL, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keys = make(map[string]JWK, len(set.Keys))
	for _, k := range set.Keys {
		if k.Kid != "" {
			c.keys[k.Kid] = k
		}
	}
	c.lastRefresh = time.Now()
	return nil
}

func (c *JWKSClient) minRefresh() time.Duration {
	if c.MinRefreshInterval == 0 {
		return 30 * time.Second
	}
	return c.MinRefreshInterval
}

// AllowedAlg is the set of JWS algorithms the verifier accepts.
// "none" is never accepted per best-practice (CVE-2015-9235 class).
type AllowedAlg string

const (
	AlgRS256 AllowedAlg = "RS256"
	AlgRS384 AllowedAlg = "RS384"
	AlgRS512 AllowedAlg = "RS512"
	AlgES256 AllowedAlg = "ES256"
	AlgES384 AllowedAlg = "ES384"
	AlgES512 AllowedAlg = "ES512"
)

var defaultAlgs = map[string]bool{
	string(AlgRS256): true, string(AlgRS384): true, string(AlgRS512): true,
	string(AlgES256): true, string(AlgES384): true, string(AlgES512): true,
}

// Verifier verifies JWS-signed JWTs against a JWKS.
type Verifier struct {
	// JWKS resolves kid → JWK. Required.
	JWKS *JWKSClient
	// AllowedAlgs, if non-empty, restricts accepted algorithms.
	// Empty = the defaultAlgs set (all RSxxx / ESxxx variants).
	AllowedAlgs []AllowedAlg
	// Now, if non-nil, overrides time.Now for clock-skew handling —
	// used by tests.
	Now func() time.Time
	// Leeway is the permitted clock skew when checking exp/iat.
	Leeway time.Duration
}

// Verify parses jwt, fetches the JWK by the header's kid, and
// verifies the JWS signature. Returns the decoded header and the
// raw claims segment; callers unmarshal the claims themselves (or
// use the typed helpers in tokens.go).
//
// Time claims (exp, iat) are NOT checked here — callers do so after
// decoding because the access token is opaque to generic checks.
// Use VerifyIDToken / VerifyAccessToken for full validation.
func (v *Verifier) Verify(ctx context.Context, jwt string) (header map[string]any, payload []byte, err error) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil, nil, fmt.Errorf("mcxauth: JWT must have 3 segments, got %d", len(parts))
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, nil, fmt.Errorf("mcxauth: decode JWT header: %w", err)
	}
	payload, err = base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, nil, fmt.Errorf("mcxauth: decode JWT payload: %w", err)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, nil, fmt.Errorf("mcxauth: decode JWT signature: %w", err)
	}

	var hdr map[string]any
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return nil, nil, fmt.Errorf("mcxauth: parse JWT header: %w", err)
	}
	alg, _ := hdr["alg"].(string)
	kid, _ := hdr["kid"].(string)

	if !v.algAllowed(alg) {
		return nil, nil, fmt.Errorf("mcxauth: JWT alg %q not allowed", alg)
	}
	if v.JWKS == nil {
		return nil, nil, errors.New("mcxauth: Verifier.JWKS is nil")
	}
	jwk, err := v.JWKS.Get(ctx, kid)
	if err != nil {
		return nil, nil, err
	}
	pub, err := jwk.PublicKey()
	if err != nil {
		return nil, nil, err
	}
	signedInput := parts[0] + "." + parts[1]
	if err := verifySignature(alg, []byte(signedInput), signature, pub); err != nil {
		return nil, nil, err
	}
	return hdr, payload, nil
}

func (v *Verifier) algAllowed(alg string) bool {
	if alg == "none" || alg == "" {
		return false
	}
	if len(v.AllowedAlgs) == 0 {
		return defaultAlgs[alg]
	}
	for _, a := range v.AllowedAlgs {
		if string(a) == alg {
			return true
		}
	}
	return false
}

func (v *Verifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// VerifyIDToken verifies jwt and unmarshals it into IDTokenClaims,
// rejecting tokens that are expired, issued by the wrong issuer, or
// intended for a different audience.
func (v *Verifier) VerifyIDToken(ctx context.Context, jwt, expectedIssuer, expectedAudience string) (IDTokenClaims, error) {
	_, payload, err := v.Verify(ctx, jwt)
	if err != nil {
		return IDTokenClaims{}, err
	}
	var c IDTokenClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return IDTokenClaims{}, fmt.Errorf("mcxauth: parse ID token claims: %w", err)
	}
	if expectedIssuer != "" && c.Issuer != expectedIssuer {
		return IDTokenClaims{}, fmt.Errorf("mcxauth: ID token iss %q != expected %q", c.Issuer, expectedIssuer)
	}
	if expectedAudience != "" && c.Audience != expectedAudience {
		return IDTokenClaims{}, fmt.Errorf("mcxauth: ID token aud %q != expected %q", c.Audience, expectedAudience)
	}
	if c.Expires != 0 && time.Unix(c.Expires, 0).Add(v.Leeway).Before(v.now()) {
		return IDTokenClaims{}, errors.New("mcxauth: ID token expired")
	}
	return c, nil
}

// VerifyAccessToken verifies jwt and unmarshals it into
// AccessTokenClaims, rejecting expired tokens.
func (v *Verifier) VerifyAccessToken(ctx context.Context, jwt string) (AccessTokenClaims, error) {
	_, payload, err := v.Verify(ctx, jwt)
	if err != nil {
		return AccessTokenClaims{}, err
	}
	var c AccessTokenClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return AccessTokenClaims{}, fmt.Errorf("mcxauth: parse access token claims: %w", err)
	}
	if c.Expires != 0 && time.Unix(c.Expires, 0).Add(v.Leeway).Before(v.now()) {
		return AccessTokenClaims{}, errors.New("mcxauth: access token expired")
	}
	return c, nil
}

// verifySignature dispatches to the algorithm-specific verifier.
func verifySignature(alg string, signedInput, signature []byte, pub any) error {
	switch alg {
	case "RS256", "RS384", "RS512":
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("mcxauth: %s requires RSA public key", alg)
		}
		return verifyRSA(alg, signedInput, signature, rsaPub)
	case "ES256", "ES384", "ES512":
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return fmt.Errorf("mcxauth: %s requires ECDSA public key", alg)
		}
		return verifyECDSA(alg, signedInput, signature, ecPub)
	default:
		return fmt.Errorf("mcxauth: unknown alg %q", alg)
	}
}

func verifyRSA(alg string, signedInput, signature []byte, pub *rsa.PublicKey) error {
	hash, hashed, err := hashByAlg(alg, signedInput)
	if err != nil {
		return err
	}
	return rsaVerifyPKCS1v15(pub, hash, hashed, signature)
}

func verifyECDSA(alg string, signedInput, signature []byte, pub *ecdsa.PublicKey) error {
	_, hashed, err := hashByAlg(alg, signedInput)
	if err != nil {
		return err
	}
	byteLen := (pub.Curve.Params().BitSize + 7) / 8
	if len(signature) != 2*byteLen {
		return fmt.Errorf("mcxauth: ECDSA signature length %d, want %d", len(signature), 2*byteLen)
	}
	r := new(big.Int).SetBytes(signature[:byteLen])
	s := new(big.Int).SetBytes(signature[byteLen:])
	if !ecdsa.Verify(pub, hashed, r, s) {
		return errors.New("mcxauth: ECDSA signature verification failed")
	}
	return nil
}

// hashByAlg maps a JWS alg name to its crypto.Hash ID and computes
// the digest of input. Only SHA-256/384/512 are needed for the
// algorithms listed in defaultAlgs.
func hashByAlg(alg string, input []byte) (cryptoHash, []byte, error) {
	switch alg {
	case "RS256", "ES256":
		h := sha256.Sum256(input)
		return cryptoSHA256, h[:], nil
	case "RS384", "ES384":
		h := sha384Sum(input)
		return cryptoSHA384, h, nil
	case "RS512", "ES512":
		h := sha512Sum(input)
		return cryptoSHA512, h, nil
	}
	return 0, nil, fmt.Errorf("mcxauth: unknown hash for alg %q", alg)
}

// We redeclare the crypto.Hash constants locally to avoid importing
// the full crypto package just for type aliases. rsa.VerifyPKCS1v15
// needs a crypto.Hash enum value.
type cryptoHash int

const (
	cryptoSHA256 cryptoHash = 5 // crypto.SHA256
	cryptoSHA384 cryptoHash = 6 // crypto.SHA384
	cryptoSHA512 cryptoHash = 7 // crypto.SHA512
)
