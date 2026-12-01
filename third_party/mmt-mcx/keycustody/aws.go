// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package keycustody

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// AWSKMSSealer uses an AWS KMS customer-managed key. AWS KMS keys are HSM
// protected; the repository stores only the returned ciphertext blob. The AWS
// CLI obtains credentials from the instance role or named SSO profile.
type AWSKMSSealer struct {
	Command string
	KeyID   string
	Region  string
	Profile string
}

func NewAWSKMSSealer(command, keyID, region, profile string) (*AWSKMSSealer, error) {
	if command == "" {
		command = "aws"
	}
	if strings.TrimSpace(keyID) == "" {
		return nil, errors.New("keycustody: AWS KMS key ID is required")
	}
	return &AWSKMSSealer{Command: command, KeyID: keyID, Region: region, Profile: profile}, nil
}
func (s *AWSKMSSealer) ID() string { return "aws-kms:" + s.KeyID }

func (s *AWSKMSSealer) commonArgs() []string {
	args := []string{}
	if s.Region != "" {
		args = append(args, "--region", s.Region)
	}
	if s.Profile != "" {
		args = append(args, "--profile", s.Profile)
	}
	return args
}
func kmsContext(label string) string {
	sum := sha256.Sum256([]byte(label))
	return fmt.Sprintf("FRMCSContext=%x", sum[:])
}

func (s *AWSKMSSealer) withInput(ctx context.Context, input []byte, invoke func(string) []string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "frmcs-kms-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "input.bin")
	if err := os.WriteFile(path, input, 0o600); err != nil {
		return nil, err
	}
	args := append(invoke("fileb://"+filepath.ToSlash(path)), s.commonArgs()...)
	cmd := exec.CommandContext(ctx, s.Command, args...)
	output, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("keycustody: aws kms failed: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, fmt.Errorf("keycustody: aws kms: %w", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(output)))
	if err != nil {
		return nil, fmt.Errorf("keycustody: aws kms output is not base64: %w", err)
	}
	return decoded, nil
}

type awsEnvelope struct {
	Version    int    `json:"version"`
	WrappedKey string `json:"wrappedKey"`
	Ciphertext string `json:"ciphertext"`
}

func (s *AWSKMSSealer) Seal(ctx context.Context, label string, plain []byte) ([]byte, error) {
	dek := make([]byte, 32)
	if _, err := rand.Read(dek); err != nil {
		return nil, err
	}
	defer wipe(dek)
	local, _ := NewAESGCMSealer("aws-envelope", dek)
	ciphertext, err := local.Seal(ctx, label, plain)
	if err != nil {
		return nil, err
	}
	wrapped, err := s.withInput(ctx, dek, func(uri string) []string {
		return []string{"kms", "encrypt", "--key-id", s.KeyID, "--plaintext", uri,
			"--encryption-context", kmsContext(label), "--query", "CiphertextBlob", "--output", "text"}
	})
	if err != nil {
		wipe(ciphertext)
		return nil, err
	}
	defer wipe(wrapped)
	defer wipe(ciphertext)
	return json.Marshal(awsEnvelope{Version: 1, WrappedKey: base64.StdEncoding.EncodeToString(wrapped), Ciphertext: base64.StdEncoding.EncodeToString(ciphertext)})
}
func (s *AWSKMSSealer) Open(ctx context.Context, label string, sealed []byte) ([]byte, error) {
	var env awsEnvelope
	if err := json.Unmarshal(sealed, &env); err != nil || env.Version != 1 {
		return nil, errors.New("keycustody: invalid AWS KMS envelope")
	}
	wrapped, err := base64.StdEncoding.DecodeString(env.WrappedKey)
	if err != nil {
		return nil, err
	}
	defer wipe(wrapped)
	dek, err := s.withInput(ctx, wrapped, func(uri string) []string {
		return []string{"kms", "decrypt", "--key-id", s.KeyID, "--ciphertext-blob", uri,
			"--encryption-context", kmsContext(label), "--query", "Plaintext", "--output", "text"}
	})
	if err != nil {
		return nil, err
	}
	defer wipe(dek)
	local, err := NewAESGCMSealer("aws-envelope", dek)
	if err != nil {
		return nil, err
	}
	ciphertext, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, err
	}
	defer wipe(ciphertext)
	return local.Open(ctx, label, ciphertext)
}
