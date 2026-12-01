// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcrecord

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// storeInterfaceCheck fails to compile if FileStore stops satisfying
// the Store interface.
var _ Store = (*FileStore)(nil)

func TestFileStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "custody", "mcrecord.log")
	store, err := OpenFileStore(path)
	if err != nil {
		t.Fatalf("OpenFileStore: %v", err)
	}
	if store.Path() != filepath.Clean(path) {
		t.Fatalf("Path() = %q, want %q", store.Path(), path)
	}
	if head, err := store.Head(ctx); err != nil || !bytes.Equal(head, GenesisDigest()) {
		t.Fatalf("Head() on an empty store = (%x, %v), want the genesis digest", head, err)
	}

	chain := buildChain(t, 4)
	for _, e := range chain.Entries() {
		if err := store.Append(ctx, e); err != nil {
			t.Fatalf("Append(%d): %v", e.Index, err)
		}
	}

	loaded, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded) != 4 {
		t.Fatalf("Load() returned %d entries, want 4", len(loaded))
	}
	if idx, err := VerifyEntries(loaded); err != nil || idx != -1 {
		t.Fatalf("a round-tripped chain does not verify: (%d, %v)", idx, err)
	}
	if !bytes.Equal(loaded[3].Digest, chain.Head()) {
		t.Fatalf("stored head %x does not match the in-memory head %x", loaded[3].Digest, chain.Head())
	}
	// Digests survive JSON: this is what canon.go's time encoding is
	// for, since a time.Time loses its monotonic reading on the way
	// through.
	for i, e := range loaded {
		if !bytes.Equal(e.Digest, entryDigest(e)) {
			t.Fatalf("entry %d digest did not survive the round trip", i)
		}
	}

	// Re-opening picks up where it left off.
	reopened, err := OpenFileStore(path)
	if err != nil {
		t.Fatalf("re-OpenFileStore: %v", err)
	}
	head, err := reopened.Head(ctx)
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	if !bytes.Equal(head, chain.Head()) {
		t.Fatalf("re-opened head %x, want %x", head, chain.Head())
	}
}

func TestFileStoreRefusesToOverwrite(t *testing.T) {
	ctx := context.Background()
	entries := buildChain(t, 3).Entries()

	cases := []struct {
		name    string
		stored  int // how many entries to write first
		append  func(entries []Entry) Entry
		wantErr string
	}{
		{
			name:    "re-appending an entry already stored",
			stored:  3,
			append:  func(e []Entry) Entry { return e[2] },
			wantErr: "refusing to write entry 2: the store holds 3 entries and appends only at index 3",
		},
		{
			name:    "rewriting the first entry",
			stored:  3,
			append:  func(e []Entry) Entry { return e[0] },
			wantErr: "refusing to write entry 0",
		},
		{
			name:   "skipping an index",
			stored: 1,
			append: func(e []Entry) Entry { return e[2] },
			// Index 2 cannot follow a store holding one entry.
			wantErr: "appends only at index 1",
		},
		{
			name:   "grafting an entry from another chain",
			stored: 2,
			append: func(e []Entry) Entry {
				forked := e[2].clone()
				forked.PrevDigest = bytes.Repeat([]byte{0xEE}, digestLen)
				forked.Digest = entryDigest(forked)
				return forked
			},
			wantErr: "is not the stored head",
		},
		{
			name:   "entry edited after it was built",
			stored: 2,
			append: func(e []Entry) Entry {
				edited := e[2].clone()
				edited.Record.SessionID = "tampered@ps.example.org"
				return edited
			},
			wantErr: "does not match its content",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "mcrecord.log")
			store, err := OpenFileStore(path)
			if err != nil {
				t.Fatalf("OpenFileStore: %v", err)
			}
			for i := 0; i < tc.stored; i++ {
				if err := store.Append(ctx, entries[i]); err != nil {
					t.Fatalf("setup Append(%d): %v", i, err)
				}
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read log: %v", err)
			}
			err = store.Append(ctx, tc.append(entries))
			if err == nil {
				t.Fatalf("Append() = nil, want an error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Append() = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read log: %v", err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("a refused append changed the log on disk")
			}
			loaded, err := store.Load(ctx)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if len(loaded) != tc.stored {
				t.Fatalf("log holds %d entries after a refused append, want %d", len(loaded), tc.stored)
			}
		})
	}
}

func TestFileStoreRefusesABrokenLog(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mcrecord.log")
	store, err := OpenFileStore(path)
	if err != nil {
		t.Fatalf("OpenFileStore: %v", err)
	}
	for _, e := range buildChain(t, 4).Entries() {
		if err := store.Append(ctx, e); err != nil {
			t.Fatalf("Append(%d): %v", e.Index, err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := bytes.Split(bytes.TrimRight(raw, "\n"), []byte("\n"))
	if len(lines) != 4 {
		t.Fatalf("log holds %d lines, want 4", len(lines))
	}
	// Excise line 2, the way an editor with file access would.
	spliced := bytes.Join([][]byte{lines[0], lines[1], lines[3]}, []byte("\n"))
	spliced = append(spliced, '\n')
	if err := os.WriteFile(path, spliced, 0o600); err != nil {
		t.Fatalf("write spliced log: %v", err)
	}
	if _, err := OpenFileStore(path); err == nil {
		t.Fatal("OpenFileStore() accepted a log with an entry excised")
	} else if !strings.Contains(err.Error(), "broken at entry 2") {
		t.Fatalf("OpenFileStore() = %q, want it to name entry 2", err.Error())
	}
}

func TestFileStorePathRequired(t *testing.T) {
	if _, err := OpenFileStore("   "); err == nil {
		t.Fatal("OpenFileStore(blank) = nil error, want a refusal naming the missing path")
	} else if !strings.Contains(err.Error(), "store path is required") {
		t.Fatalf("OpenFileStore(blank) = %q, want it to name the missing path", err.Error())
	}
}

func TestFileStorePermissions(t *testing.T) {
	// Windows reports 0666 for every file, so asserting the mode
	// there would fail a correct implementation. The guarantee is a
	// POSIX one; keycustody makes the same exemption.
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode bits are not carried on Windows")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "custody")
	path := filepath.Join(dir, "mcrecord.log")
	store, err := OpenFileStore(path)
	if err != nil {
		t.Fatalf("OpenFileStore: %v", err)
	}
	entries := buildChain(t, 1).Entries()
	if err := store.Append(ctx, entries[0]); err != nil {
		t.Fatalf("Append: %v", err)
	}

	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat log: %v", err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("custody log mode = %o, want 0600", fileInfo.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat directory: %v", err)
	}
	if dirInfo.Mode().Perm()&0o077 != 0 {
		t.Fatalf("custody directory mode = %o, want no group or other bits", dirInfo.Mode().Perm())
	}

	// A log widened after the fact is refused rather than read.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if _, err := store.Load(ctx); err == nil {
		t.Fatal("Load() read a world-readable custody log")
	} else if !strings.Contains(err.Error(), "broader than 0600") {
		t.Fatalf("Load() = %q, want it to name the permission problem", err.Error())
	}
}

func TestFileStoreRejectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	path := filepath.Join(t.TempDir(), "mcrecord.log")
	store, err := OpenFileStore(path)
	if err != nil {
		t.Fatalf("OpenFileStore: %v", err)
	}
	entries := buildChain(t, 1).Entries()
	if err := store.Append(ctx, entries[0]); err == nil {
		t.Fatal("Append() ignored a cancelled context")
	}
	if _, err := store.Load(ctx); err == nil {
		t.Fatal("Load() ignored a cancelled context")
	}
	if _, err := store.Head(ctx); err == nil {
		t.Fatal("Head() ignored a cancelled context")
	}
}

func TestFileStoreRejectsMalformedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcrecord.log")
	if err := os.WriteFile(path, []byte("{not json}\n"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}
	if _, err := OpenFileStore(path); err == nil {
		t.Fatal("OpenFileStore() accepted a malformed log")
	} else if !strings.Contains(err.Error(), "decode custody log line 1") {
		t.Fatalf("OpenFileStore() = %q, want it to name the line", err.Error())
	}
}

// TestFileStoreCarriesDispositions checks that the tombstone survives
// storage, so that a later reader can see both the record and the
// fact that it was disposed of.
func TestFileStoreCarriesDispositions(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mcrecord.log")
	store, err := OpenFileStore(path)
	if err != nil {
		t.Fatalf("OpenFileStore: %v", err)
	}
	chain, ends := dueChain(t)
	for _, e := range chain.Entries() {
		if err := store.Append(ctx, e); err != nil {
			t.Fatalf("Append(%d): %v", e.Index, err)
		}
	}
	tomb, err := chain.Dispose(0, ends[0].Add(31*24*time.Hour), "records-officer/kd-4", "retention period elapsed")
	if err != nil {
		t.Fatalf("Dispose: %v", err)
	}
	if err := store.Append(ctx, tomb); err != nil {
		t.Fatalf("Append(tombstone): %v", err)
	}

	loaded, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if idx, err := VerifyEntries(loaded); err != nil || idx != -1 {
		t.Fatalf("stored chain with a tombstone does not verify: (%d, %v)", idx, err)
	}
	last := loaded[len(loaded)-1]
	if last.Kind != KindDisposition || last.Tombstone == nil {
		t.Fatal("the stored tombstone lost its kind or content")
	}
	if last.Tombstone.RecordIndex != 0 || !bytes.Equal(last.Tombstone.RecordDigest, loaded[0].Digest) {
		t.Fatal("the stored tombstone no longer names the record it disposed of")
	}
	if last.Tombstone.PolicyAuthority == "" || last.Tombstone.DisposedBy == "" {
		t.Fatal("the stored tombstone lost its authority or its operator")
	}

	// The whole thing reloads into a chain that still refuses a
	// second disposal of the same record.
	reloaded, err := LoadChain(testPolicies(t), loaded)
	if err != nil {
		t.Fatalf("LoadChain: %v", err)
	}
	if _, err := reloaded.Dispose(0, ends[0].Add(60*24*time.Hour), "kd-5", "again"); err == nil {
		t.Fatal("a reloaded chain allowed a second disposal of the same record")
	}
}
