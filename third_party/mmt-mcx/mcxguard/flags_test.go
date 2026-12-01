// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxguard

import (
	"strings"
	"testing"
)

// The point of these cases is the default one: a service started with
// no authentication flags must not start. Every other outcome here is
// ordinary; that one is the gap this package closes.
func TestBuildRefusesToStartUnguardedByOmission(t *testing.T) {
	cases := []struct {
		name     string
		opts     Options
		wantErr  string
		verifies bool
	}{
		{
			name:    "nothing configured at all",
			opts:    Options{},
			wantErr: "does not start unguarded by omission",
		},
		{
			name:    "issuer alone is not a configuration",
			opts:    Options{Issuer: "https://idms.example"},
			wantErr: "Audience",
		},
		{
			name:    "audience and jwks but no issuer",
			opts:    Options{Audience: "mcptt.example", JWKSURL: "https://idms.example/jwks"},
			wantErr: "Issuer",
		},
		{
			name: "both forms at once is an operator mistake, not a precedence question",
			opts: Options{
				Issuer: "https://idms.example", Audience: "mcptt.example",
				JWKSURL: "https://idms.example/jwks", NotDeployed: "bench",
			},
			wantErr: "configured both ways",
		},
		{
			name:     "the full verifying form",
			opts:     Options{Issuer: "https://idms.example", Audience: "mcptt.example", JWKSURL: "https://idms.example/jwks"},
			verifies: true,
		},
		{
			name: "the stated unauthenticated form",
			opts: Options{NotDeployed: "deployable on an isolated segment, no IdMS in reach"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, err := tc.opts.Build()
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected a refusal, got a guard: %+v", g)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("refusal must say %q; got: %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if g.Verifies() != tc.verifies {
				t.Fatalf("Verifies()=%v, want %v", g.Verifies(), tc.verifies)
			}
		})
	}
}
