// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Store is durable custody for a chain. It has no update and no
// delete: the only operation that changes a store is appending, and
// a disposition is itself an append. An implementation that offered
// a way to rewrite an entry would defeat the chain it holds.
type Store interface {
	// Load returns every entry in chain order.
	Load(ctx context.Context) ([]Entry, error)
	// Append adds one entry. It must refuse an entry that does not
	// continue the stored chain, naming the reason.
	Append(ctx context.Context, entry Entry) error
	// Head returns the digest of the last stored entry, or the
	// genesis digest when the store is empty.
	Head(ctx context.Context) ([]byte, error)
}

// FileStore is a Store backed by one append-only file holding one
// JSON-encoded entry per line.
//
// The file is opened with O_APPEND and never with O_TRUNC, and the
// mode discipline is keycustody's: 0600 on the file, 0700 on its
// directory, refused if broader. Line-delimited JSON is used rather
// than one JSON array because an array cannot be appended to without
// rewriting its last byte, and rewriting is what this file must not
// do.
//
// The file is not encrypted. See the package comment: an operator who
// needs confidentiality at rest must supply it underneath.
type FileStore struct {
	mu    sync.Mutex
	path  string
	count uint64
	head  []byte
}

// OpenFileStore opens or creates the store at path, verifying
// whatever is already there. It refuses to open a file whose chain is
// broken, reporting the position of the break, because appending to a
// broken chain would bury the break under later entries.
func OpenFileStore(path string) (*FileStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("mcrecord: store path is required")
	}
	clean := filepath.Clean(path)
	if err := ensurePrivateDirectory(filepath.Dir(clean)); err != nil {
		return nil, err
	}
	s := &FileStore{path: clean, head: GenesisDigest()}
	entries, err := s.read()
	if err != nil {
		return nil, err
	}
	if idx, err := VerifyEntries(entries); err != nil {
		return nil, fmt.Errorf("mcrecord: stored chain of custody broken at entry %d: %w", idx, err)
	}
	s.count = uint64(len(entries))
	if len(entries) > 0 {
		s.head = append([]byte(nil), entries[len(entries)-1].Digest...)
	}
	return s, nil
}

// Path reports the file the store writes to.
func (s *FileStore) Path() string { return s.path }

// Load returns every stored entry.
func (s *FileStore) Load(ctx context.Context) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Head returns the digest of the last stored entry.
func (s *FileStore) Head(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.head...), nil
}

// Append writes one entry to the end of the file.
//
// Three checks stand between a caller and a corrupted store, and all
// three refuse rather than repair: the entry's index must be exactly
// the next one, so an already-stored index cannot be written over;
// its predecessor digest must be the stored head, so a fork cannot be
// grafted on; and its digest must match its own content, so an entry
// edited between being built and being stored is caught here rather
// than at the next verification.
func (s *FileStore) Append(ctx context.Context, entry Entry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry.Index != s.count {
		return fmt.Errorf("mcrecord: refusing to write entry %d: the store holds %d entries and appends only at index %d", entry.Index, s.count, s.count)
	}
	if !bytes.Equal(entry.PrevDigest, s.head) {
		return fmt.Errorf("mcrecord: refusing to write entry %d: its predecessor digest %x is not the stored head %x", entry.Index, entry.PrevDigest, s.head)
	}
	if err := verifyEntryAt(int(entry.Index), entry, s.head); err != nil {
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("mcrecord: encode entry %d: %w", entry.Index, err)
	}
	if bytes.ContainsRune(line, '\n') {
		// json.Marshal escapes newlines inside strings, so this can
		// only fire if that ever stops being true. One entry per line
		// is the file format; a line break inside one would silently
		// split an entry in two on the next read.
		return fmt.Errorf("mcrecord: encoded entry %d contains a line break and would corrupt the log", entry.Index)
	}
	line = append(line, '\n')
	f, err := os.OpenFile(s.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("mcrecord: open custody log for append: %w", err)
	}
	defer f.Close()
	if err := checkPrivateFile(f, s.path); err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		return fmt.Errorf("mcrecord: append entry %d: %w", entry.Index, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("mcrecord: sync custody log: %w", err)
	}
	s.count++
	s.head = append([]byte(nil), entry.Digest...)
	return nil
}

// read parses the whole file. A store that does not exist yet reads
// as an empty chain; every other error is returned.
func (s *FileStore) read() ([]Entry, error) {
	f, err := os.Open(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	if err := checkPrivateFile(f, s.path); err != nil {
		return nil, err
	}
	var entries []Entry
	// bufio.Reader rather than bufio.Scanner: a record with many
	// participants or transitions can exceed Scanner's token limit,
	// and a store that silently stops reading at a long line is worse
	// than one that is slower.
	r := bufio.NewReader(f)
	for lineNo := 1; ; lineNo++ {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var entry Entry
			if jsonErr := json.Unmarshal(bytes.TrimSpace(line), &entry); jsonErr != nil {
				return nil, fmt.Errorf("mcrecord: decode custody log line %d: %w", lineNo, jsonErr)
			}
			entries = append(entries, entry)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return entries, nil
			}
			return nil, fmt.Errorf("mcrecord: read custody log line %d: %w", lineNo, err)
		}
	}
}

// checkPrivateFile enforces the same mode discipline keycustody
// applies to its envelopes.
func checkPrivateFile(f *os.File, path string) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("mcrecord: custody log %s must be a regular file", path)
	}
	// Windows does not carry POSIX mode bits: every file reports
	// 0666, so this check would refuse every log and the store could
	// not be exercised on a development host at all. The guarantee is
	// a POSIX one and is enforced where it means something — the same
	// exemption keycustody makes for its custody envelope.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("mcrecord: custody log %s permissions %o are broader than 0600", path, info.Mode().Perm())
	}
	return nil
}

func ensurePrivateDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("mcrecord: create custody directory: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("mcrecord: custody directory %s must be a non-symlink directory", dir)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("mcrecord: custody directory %s permissions %o are broader than 0700", dir, info.Mode().Perm())
	}
	return nil
}
