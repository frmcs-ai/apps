// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import (
	"encoding/json"
	"fmt"
)

// Audiences is the "aud" claim of RFC 7519 4.1.3, which is either a
// single string or an array of strings. Both forms occur in practice
// from different IdMS products, and a resource server that handles
// only one of them rejects valid tokens from the other — so both are
// decoded into the same slice here rather than left to each caller.
type Audiences []string

// UnmarshalJSON accepts either wire form. Anything else is an error
// rather than an empty audience: a token whose audience could not be
// read must not be treated as a token addressed to everyone.
func (a *Audiences) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = Audiences{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err == nil {
		*a = Audiences(many)
		return nil
	}
	return fmt.Errorf("mcxauth: aud is neither a string nor an array of strings: %s", string(b))
}

// MarshalJSON emits the single-string form when there is exactly one
// audience, which is what RFC 7519 4.1.3 says a producer MAY do and
// what every IdMS in this estate's interop set emits.
func (a Audiences) MarshalJSON() ([]byte, error) {
	if len(a) == 1 {
		return json.Marshal(a[0])
	}
	return json.Marshal([]string(a))
}

// Contains reports whether want is one of the audiences.
func (a Audiences) Contains(want string) bool {
	for _, v := range a {
		if v == want {
			return true
		}
	}
	return false
}
