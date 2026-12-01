// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sakke

import (
	"fmt"
	"os"
	"path/filepath"
)

// LoadNativeProvider loads a canonical Parameter Set 1 master secret through
// the platform's restricted-file reader. Linux validates the already-open file
// descriptor and rejects symbolic links; Windows fails closed until a native
// DACL verifier is implemented.
func LoadNativeProvider(path string) (*NativeProvider, error) {
	secret, err := readMasterSecret(path)
	if err != nil {
		return nil, err
	}
	defer wipeBytes(secret)
	return NewNativeProvider(secret)
}

// WriteNewMasterSecret creates a new Parameter Set 1 master-secret file with
// mode 0600 and refuses to overwrite an existing path.
func WriteNewMasterSecret(path string) error {
	secret, err := GenerateMasterSecret()
	if err != nil {
		return err
	}
	defer wipeBytes(secret)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("sakke: create key directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("sakke: create master key file: %w", err)
	}
	if _, err := f.Write(secret); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return fmt.Errorf("sakke: write master key file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return fmt.Errorf("sakke: sync master key file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("sakke: close master key file: %w", err)
	}
	return nil
}
