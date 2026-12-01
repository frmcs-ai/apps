// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsrun

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The Shared Transport Key wraps every user key the KMS issues, so the way it
// is supplied is a security decision, not a convenience one. These tests pin
// the three properties that matter: the file form works, an ambiguous
// configuration is refused rather than resolved, and a key readable by other
// users on the host is rejected.

const key32 = "0123456789abcdef0123456789abcdef"

func withConfig(t *testing.T, c *Config) {
	t.Helper()
	prev := cfg
	cfg = c
	t.Cleanup(func() { cfg = prev })
}

func writeKey(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "trk")
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return p
}

func TestTransportKeyFromFile(t *testing.T) {
	withConfig(t, &Config{TransportKeyFile: writeKey(t, key32, 0o600)})
	got, err := transportKey()
	if err != nil {
		t.Fatalf("transportKey: %v", err)
	}
	if string(got) != key32 {
		t.Fatalf("key = %q, want %q", got, key32)
	}
}

func TestTransportKeyFileTrailingNewlineIsNotPartOfTheKey(t *testing.T) {
	withConfig(t, &Config{TransportKeyFile: writeKey(t, key32+"\r\n", 0o600)})
	got, err := transportKey()
	if err != nil {
		t.Fatalf("transportKey: %v", err)
	}
	if string(got) != key32 {
		t.Fatalf("key = %q, want the key without the editor's newline", got)
	}
}

func TestTransportKeyInlineStillWorks(t *testing.T) {
	withConfig(t, &Config{TransportKey: key32})
	got, err := transportKey()
	if err != nil {
		t.Fatalf("transportKey: %v", err)
	}
	if string(got) != key32 {
		t.Fatalf("key = %q, want %q", got, key32)
	}
}

func TestTransportKeyBothFormsIsRefusedNotResolved(t *testing.T) {
	withConfig(t, &Config{TransportKey: key32, TransportKeyFile: writeKey(t, key32, 0o600)})
	_, err := transportKey()
	if err == nil {
		t.Fatal("supplying both forms must be refused; a KMS that silently picks one may wrap keys under the wrong TrK")
	}
	if !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("error should say what to do, got %q", err)
	}
}

func TestTransportKeyWrongLengthIsRefused(t *testing.T) {
	withConfig(t, &Config{TransportKeyFile: writeKey(t, "short", 0o600)})
	if _, err := transportKey(); err == nil {
		t.Fatal("a key that is not 32 bytes cannot key kw-aes256 and must be refused")
	}
}

func TestTransportKeyMissingFileIsRefused(t *testing.T) {
	withConfig(t, &Config{TransportKeyFile: filepath.Join(t.TempDir(), "absent")})
	if _, err := transportKey(); err == nil {
		t.Fatal("a named key file that does not exist must be an error, not an empty key")
	}
}

func TestTransportKeyNotConfiguredIsNotAnError(t *testing.T) {
	withConfig(t, &Config{})
	got, err := transportKey()
	if err != nil {
		t.Fatalf("no TrK configured is a legitimate state: %v", err)
	}
	if got != nil {
		t.Fatalf("expected no key, got %q", got)
	}
}

func TestTransportKeyFileReadableByOthersIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not enforced on Windows")
	}
	withConfig(t, &Config{TransportKeyFile: writeKey(t, key32, 0o644)})
	_, err := transportKey()
	if err == nil {
		t.Fatal("key material readable by group or other is not key material")
	}
	if !strings.Contains(err.Error(), "readable by group or other") {
		t.Fatalf("error should name the problem, got %q", err)
	}
}
