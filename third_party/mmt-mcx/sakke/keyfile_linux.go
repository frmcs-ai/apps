// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux

package sakke

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

func readMasterSecret(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("sakke: open master key without following links: %w", err)
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("sakke: open master key: invalid file descriptor")
	}
	defer f.Close()
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil {
		return nil, fmt.Errorf("sakke: stat open master key: %w", err)
	}
	if stat.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil, fmt.Errorf("sakke: master key path is not a regular file")
	}
	if stat.Mode&0o077 != 0 {
		return nil, fmt.Errorf("sakke: master key file permissions are %04o, want 0600 or stricter", stat.Mode&0o777)
	}
	secret, err := io.ReadAll(io.LimitReader(f, masterSecretSize+1))
	if err != nil {
		return nil, fmt.Errorf("sakke: read master key file: %w", err)
	}
	return secret, nil
}
