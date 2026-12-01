// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build !linux && !windows

package sakke

import (
	"errors"
	"fmt"
	"os"
)

func readMasterSecret(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("sakke: lstat master key file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("sakke: master key path is not a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("sakke: master key file permissions are %04o, want 0600 or stricter", info.Mode().Perm())
	}
	secret, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sakke: read master key file: %w", err)
	}
	return secret, nil
}
