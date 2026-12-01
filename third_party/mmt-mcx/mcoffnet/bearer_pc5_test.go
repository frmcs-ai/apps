// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"errors"
	"strings"
	"testing"
)

// TestPC5RefusesToStart proves the radio-bearer adapter never hands
// back something that looks like a working sidelink: every
// configuration is refused with ErrRadioBearerNotImplemented and a
// message naming the missing radio bearer, mirroring
// mciwf.NewAdapter's refusal for an LMR system with no gateway.
func TestPC5RefusesToStart(t *testing.T) {
	cases := []struct {
		name string
		cfg  PC5Config
	}{
		{"zero value config", PC5Config{}},
		{"fully specified config changes nothing", PC5Config{SidelinkPool: "n79-sl-1", GroupL2ID: 0x123456, SourceL2ID: 0x1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bearer, err := NewPC5(tc.cfg)
			if bearer != nil {
				t.Fatalf("NewPC5 must never return a usable bearer, got %#v", bearer)
			}
			if err == nil {
				t.Fatal("NewPC5 must refuse to start")
			}
			if !errors.Is(err, ErrRadioBearerNotImplemented) {
				t.Fatalf("error does not wrap ErrRadioBearerNotImplemented: %v", err)
			}
			for _, want := range []string{"PC5", "not implemented", "sidelink"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not name %q", err.Error(), want)
				}
			}
		})
	}
}
