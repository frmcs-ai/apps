// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sipua

import "testing"

func TestResourcePriorityTag(t *testing.T) {
	cases := []struct {
		p    Priority
		want string
	}{
		{PriorityNormal, "mcpr.100"},
		{PriorityImminentPeril, "mcpr.300"},
		{PriorityEmergency, "mcpr.500"},
	}
	for _, c := range cases {
		if got := c.p.ResourcePriorityTag(); got != c.want {
			t.Fatalf("priority %d: got %q want %q", c.p, got, c.want)
		}
	}
}

func TestUserOnly(t *testing.T) {
	cases := map[string]string{
		"sip:rec-onboard-01@frmcs.example.com": "rec-onboard-01",
		"sip:alice@example.com":                "alice",
		"bob@ims.local":                        "bob",
		"nouri":                                "nouri",
	}
	for in, want := range cases {
		if got := userOnly(in); got != want {
			t.Fatalf("userOnly(%q): got %q want %q", in, got, want)
		}
	}
}

func TestRandHexLength(t *testing.T) {
	for _, n := range []int{4, 8, 12, 16} {
		s := randHex(n)
		if len(s) != n {
			t.Fatalf("randHex(%d): got len %d", n, len(s))
		}
		for _, c := range s {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				t.Fatalf("randHex(%d) produced non-hex %q", n, s)
			}
		}
	}
}
