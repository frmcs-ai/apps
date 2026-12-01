// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package keycustody

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// AESGCMSealer is intended for controlled development or an encrypted host
// whose 32-byte KEK file is itself provisioned by a secrets manager. AWS KMS
// or HelperSealer is preferred for production custody.
type AESGCMSealer struct {
	id  string
	key [32]byte
}

func NewAESGCMSealer(id string, key []byte) (*AESGCMSealer, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("keycustody: AES-GCM KEK is %d bytes, want 32", len(key))
	}
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("keycustody: AES-GCM sealer ID is required")
	}
	s := &AESGCMSealer{id: "aesgcm:" + id}
	copy(s.key[:], key)
	return s, nil
}

func NewFileSealer(path string) (*AESGCMSealer, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("keycustody: KEK must be a regular non-symlink file")
	}
	if runtime.GOOS == "windows" {
		return nil, errors.New("keycustody: local KEK files are disabled on Windows; use AWS KMS or an HSM helper")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("keycustody: KEK permissions %o are broader than 0600", info.Mode().Perm())
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer wipe(key)
	return NewAESGCMSealer(filepath.Base(path), key)
}

func (s *AESGCMSealer) ID() string { return s.id }
func (s *AESGCMSealer) aead() (cipher.AEAD, error) {
	block, err := aes.NewCipher(s.key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (s *AESGCMSealer) Seal(_ context.Context, context string, plain []byte) ([]byte, error) {
	aead, err := s.aead()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, []byte(context)), nil
}
func (s *AESGCMSealer) Open(_ context.Context, context string, sealed []byte) ([]byte, error) {
	aead, err := s.aead()
	if err != nil {
		return nil, err
	}
	if len(sealed) < aead.NonceSize() {
		return nil, errors.New("keycustody: sealed value is shorter than the nonce")
	}
	return aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte(context))
}

// HelperSealer uses a narrow JSON/stdin protocol so a PKCS#11, CNG, TPM or
// network-HSM adapter can keep its credentials and handles out of this process.
type HelperSealer struct{ path, keyRef string }

func NewHelperSealer(path, keyRef string) (*HelperSealer, error) {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(keyRef) == "" {
		return nil, errors.New("keycustody: helper path and key reference are required")
	}
	return &HelperSealer{path: path, keyRef: keyRef}, nil
}
func (s *HelperSealer) ID() string { return "helper:" + s.keyRef }

type helperRequest struct {
	Version   int    `json:"version"`
	Operation string `json:"operation"`
	KeyRef    string `json:"keyRef"`
	Context   string `json:"context"`
	Data      string `json:"data"`
}
type helperResponse struct {
	Version int    `json:"version"`
	Data    string `json:"data"`
	Error   string `json:"error,omitempty"`
}

func (s *HelperSealer) call(ctx context.Context, operation, label string, input []byte) ([]byte, error) {
	request, err := json.Marshal(helperRequest{Version: 1, Operation: operation, KeyRef: s.keyRef, Context: label, Data: base64.StdEncoding.EncodeToString(input)})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, s.path)
	cmd.Stdin = strings.NewReader(string(request) + "\n")
	output, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("keycustody: HSM helper failed: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, fmt.Errorf("keycustody: HSM helper: %w", err)
	}
	var response helperResponse
	if err := json.Unmarshal(output, &response); err != nil {
		return nil, fmt.Errorf("keycustody: HSM helper response: %w", err)
	}
	if response.Version != 1 || response.Error != "" {
		return nil, fmt.Errorf("keycustody: HSM helper error: %s", response.Error)
	}
	decoded, err := base64.StdEncoding.DecodeString(response.Data)
	if err != nil {
		return nil, fmt.Errorf("keycustody: HSM helper data: %w", err)
	}
	return decoded, nil
}
func (s *HelperSealer) Seal(ctx context.Context, label string, plain []byte) ([]byte, error) {
	return s.call(ctx, "seal", label, plain)
}
func (s *HelperSealer) Open(ctx context.Context, label string, sealed []byte) ([]byte, error) {
	return s.call(ctx, "open", label, sealed)
}
