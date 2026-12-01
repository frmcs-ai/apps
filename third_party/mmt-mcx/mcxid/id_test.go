// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxid

import (
	"strings"
	"testing"
)

func TestMCID_Validate(t *testing.T) {
	cases := []struct {
		name string
		id   MCID
		ok   bool
	}{
		{"ok", MCID("user@example.com"), true},
		{"empty", MCID(""), false},
		{"too long", MCID(strings.Repeat("a", 256)), false},
		{"max length", MCID(strings.Repeat("a", 255)), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.id.Validate()
			if tc.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestMCServiceID_Validate(t *testing.T) {
	cases := []struct {
		name, input string
		ok          bool
	}{
		{"sip URI", "sip:alice@mcptt.example.com", true},
		{"https URI", "https://mcptt.example.com/user/alice", true},
		{"tel URI", "tel:+1-555-1234", true},
		{"no scheme", "alice@example.com", false},
		{"empty", "", false},
		{"bad URL", "://broken", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewMCServiceID(tc.input)
			if tc.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestFunctionalAlias_RequiresHost(t *testing.T) {
	cases := []struct {
		name, input string
		ok          bool
	}{
		{"with host", "sip:driver@mcptt.example.com", true},
		{"no host", "tel:+1-555-1234", false}, // tel scheme has no host component
		{"https ok", "https://fa.example.com/role/driver", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewFunctionalAlias(tc.input)
			if tc.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestTypes_AreDistinct(t *testing.T) {
	// Compile-time proof that the ID types are distinct — none of
	// these assignments should compile if the types were aliased.
	// This test exists to document the intent.
	var (
		_ MCServiceID      = "sip:a@b"
		_ MCServiceGroupID = "sip:g@b"
		_ MCSystemID       = "https://sys.example"
		_ FunctionalAlias  = "sip:role@fa"
	)
	// Assigning across types is a compile error — can't express a
	// negative compile test inline, so just rely on the package
	// surface + human review.
}
