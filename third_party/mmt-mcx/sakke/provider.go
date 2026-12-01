// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sakke

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	// ParameterSet1 is the only SAKKE parameter set registered for
	// MIKEY-SAKKE by RFC 6509.
	ParameterSet1 = 1
	// RawPointSize is 0x04 followed by two 1024-bit coordinates.
	RawPointSize = 1 + 128 + 128
	// SSVSize is the 128-bit GMK/PCK transported by the 3GPP MCX profile.
	SSVSize = 16
	// AuthSize is the RFC 6508 encapsulation point encoding.
	AuthSize = RawPointSize
)

// Health is the cryptographic implementation identity returned by a provider
// self-test. RFC6508AppendixA is set only after all published known-answer
// vectors have passed in the current process.
type Health struct {
	Implementation   string `json:"implementation"`
	Version          string `json:"implementationVersion"`
	ParameterSet     int    `json:"parameterSet"`
	RFC6508AppendixA bool   `json:"rfc6508AppendixA"`
}

// Provider supplies KMS public encryption and per-user receiver secret keys.
// The native implementation keeps the master secret in memory only while the
// KMS process is running and loads it from a permission-restricted file.
type Provider interface {
	Health(context.Context) (Health, error)
	PublicKey(context.Context) ([]byte, error)
	IssueRSK(context.Context, []byte) ([]byte, error)
}

// Encapsulation is the SAKKE payload split into its encrypted SSV and
// uncompressed authentication point. The caller is responsible for placing
// these bytes in an authenticated MIKEY-SAKKE I_MESSAGE.
type Encapsulation struct {
	EncryptedSSV []byte
	Auth         []byte
}

// KEM provides the operational SAKKE sender and receiver operations. It is a
// separate interface because the KMS only needs Provider key issuance.
type KEM interface {
	Encapsulate(ctx context.Context, publicKey, identity, ssv []byte) (Encapsulation, error)
	Derive(ctx context.Context, publicKey, rsk, identity, encryptedSSV, auth []byte) ([]byte, error)
}

// ValidateHealth rejects generic curves, untested implementations, and
// unidentified implementations before any key material can be issued.
func ValidateHealth(h Health) error {
	if strings.TrimSpace(h.Implementation) == "" {
		return errors.New("sakke: implementation did not identify itself")
	}
	if h.ParameterSet != ParameterSet1 {
		return fmt.Errorf("sakke: parameter set %d is not RFC 6509 Parameter Set 1", h.ParameterSet)
	}
	if !h.RFC6508AppendixA {
		return errors.New("sakke: implementation has not passed the RFC 6508 Appendix A known-answer test")
	}
	return nil
}

// ValidateRawPoint validates the canonical uncompressed point representation
// used at a serialization boundary. Native KEM operations additionally check
// field ranges, the curve equation, and order-q subgroup membership.
func ValidateRawPoint(label string, point []byte) error {
	if len(point) != RawPointSize {
		return fmt.Errorf("sakke: %s is %d bytes, want %d-byte Parameter Set 1 point", label, len(point), RawPointSize)
	}
	if point[0] != 0x04 {
		return fmt.Errorf("sakke: %s is not an uncompressed point", label)
	}
	return nil
}

func validateSSV(label string, value []byte) error {
	if len(value) != SSVSize {
		return fmt.Errorf("sakke: %s is %d bytes, want %d", label, len(value), SSVSize)
	}
	return nil
}

func decodePoint(label, value string) ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, fmt.Errorf("sakke: decode %s: %w", label, err)
	}
	if err := ValidateRawPoint(label, b); err != nil {
		return nil, err
	}
	return b, nil
}
