// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestJSONSinkSchema pins the wire format ELK/Loki/Splunk pipelines
// parse. Keys are stable; "imsi" is omitted when empty so structured
// pipelines don't see a noisy empty-string field for infra logs.
func TestJSONSinkSchema(t *testing.T) {
	var buf bytes.Buffer
	s := newJSONSink(&buf)
	now := time.Date(2026, 4, 25, 10, 21, 55, int(6*time.Millisecond), time.UTC)
	s.Emit([]*Entry{
		{Seq: 1, TS: now, Level: "INFO", Module: "mmt-core.amf.ngap",
			IMSI: "001011234567098", Message: "hello"},
		{Seq: 2, TS: now, Level: "WARNING", Module: "mmt-core.infra.timers",
			Message: "no imsi"},
	})

	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %q", len(lines), buf.String())
	}

	var rec1 jsonRecord
	if err := json.Unmarshal([]byte(lines[0]), &rec1); err != nil {
		t.Fatalf("unmarshal line 1: %v", err)
	}
	if rec1.Seq != 1 || rec1.Level != "INFO" || rec1.IMSI != "001011234567098" ||
		rec1.Module != "mmt-core.amf.ngap" || rec1.Msg != "hello" {
		t.Errorf("rec1 mismatch: %+v", rec1)
	}

	// Second record: IMSI must be OMITTED, not "" — verify by parsing
	// into a generic map and checking the key isn't present.
	var raw map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &raw); err != nil {
		t.Fatalf("unmarshal line 2: %v", err)
	}
	if _, ok := raw["imsi"]; ok {
		t.Errorf("rec2 must omit empty imsi key, got %+v", raw)
	}
}
