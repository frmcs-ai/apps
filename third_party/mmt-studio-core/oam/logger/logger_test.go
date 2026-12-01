// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"strings"
	"testing"
)

func TestBasicLogging(t *testing.T) {
	ClearBuffer()
	log := Get("test.basic")
	log.Info("hello world")
	log.Warn("be careful")
	log.Error("boom")

	ents := GetEntries(0, "", "", "", 10)
	if len(ents) != 3 {
		t.Fatalf("want 3 entries, got %d", len(ents))
	}
	if ents[0].Level != "INFO" || !strings.Contains(ents[0].Message, "hello") {
		t.Errorf("first entry wrong: %+v", ents[0])
	}
	if ents[1].Level != "WARNING" {
		t.Errorf("warn level name wrong: %s", ents[1].Level)
	}
	if ents[2].Level != "ERROR" {
		t.Errorf("error level name wrong: %s", ents[2].Level)
	}
}

func TestIMSIFilter(t *testing.T) {
	ClearBuffer()
	SetIMSIFilter([]string{"001010000000001"})
	defer SetIMSIFilter(nil)

	log := Get("test.filter")
	log.Info("match", "imsi", "001010000000001")
	log.Info("drop", "imsi", "999999999999999")
	log.Info("untagged infra log")

	ents := GetEntries(0, "", "", "", 10)
	if len(ents) != 2 {
		t.Fatalf("want 2 entries (matching IMSI + untagged), got %d: %+v", len(ents), ents)
	}
	if ents[0].IMSI != "001010000000001" {
		t.Errorf("want IMSI tag on first, got %q", ents[0].IMSI)
	}
	if ents[1].IMSI != "" {
		t.Errorf("want untagged second entry, got %q", ents[1].IMSI)
	}
}

func TestLevelFiltering(t *testing.T) {
	ClearBuffer()
	if !SetLevel("WARN") {
		t.Fatal("SetLevel WARN failed")
	}
	defer SetLevel("INFO")

	log := Get("test.level")
	log.Debug("should drop")
	log.Info("should drop")
	log.Warn("should keep")
	log.Error("should keep")

	ents := GetEntries(0, "", "", "", 10)
	if len(ents) != 2 {
		t.Fatalf("want 2 entries, got %d", len(ents))
	}
}

func TestEntriesFilter(t *testing.T) {
	ClearBuffer()
	log := Get("amf.ngap")
	log2 := Get("upf.dataplane")
	log.Info("a")
	log2.Info("b")

	ents := GetEntries(0, "", "", "amf", 10)
	if len(ents) != 1 || !strings.HasPrefix(ents[0].Module, "mmt-core.amf") {
		t.Fatalf("module filter failed: %+v", ents)
	}
}

func TestGetLevelName(t *testing.T) {
	SetLevel("DEBUG")
	if GetLevel() != "DEBUG" {
		t.Errorf("want DEBUG, got %s", GetLevel())
	}
	SetLevel("INFO")
}

// TestSeqMonotonicAcrossSinks pins the invariant that the per-entry
// Seq counter is allocated ONCE per *Logger.log() call and threaded
// to BOTH the formatted line (via the `_seq` slog attribute that
// multiHandler.Handle reads) and the in-memory ring buffer (via
// pushBuffer). If they ever drift — e.g. from two parallel Add(1)
// calls — gap detection becomes unreliable.
//
// Asserts:
//   1. Each Entry's Seq is greater than the previous (strictly
//      monotonic).
//   2. Differences are exactly +1 (no skips inside a single
//      process).
func TestSeqMonotonicAcrossSinks(t *testing.T) {
	ClearBuffer()
	log := Get("test.seq")
	for i := 0; i < 8; i++ {
		log.Info("entry", "i", i)
	}
	ents := GetEntries(0, "", "", "test.seq", 16)
	if len(ents) != 8 {
		t.Fatalf("want 8 entries, got %d", len(ents))
	}
	for i := 1; i < len(ents); i++ {
		if ents[i].Seq != ents[i-1].Seq+1 {
			t.Errorf("seq gap at i=%d: prev=%d cur=%d", i,
				ents[i-1].Seq, ents[i].Seq)
		}
	}
}
