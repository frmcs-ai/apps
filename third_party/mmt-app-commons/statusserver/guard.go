// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package statusserver

import "net/http"

// Guard is whatever decides which callers may perform an operation.
// The implementation this estate uses is mmt-mcx/mcxguard, which
// checks a 3GPP TS 33.180 Annex B access token; the interface is
// stated in terms of plain strings and net/http so that this package
// keeps no dependency of its own and a plane can supply a different
// one.
//
// ProtectScopes wraps a handler so it runs only for a caller
// authorised for every scope named. Status is the disclosure that
// goes into the /status document: which of the two states the service
// is in — checking credentials, or explicitly and visibly not.
type Guard interface {
	ProtectScopes(next http.Handler, scopes []string) http.Handler
	Status() map[string]any
}

// Protected is a route whose handler changes something, together with
// the authorisation a caller needs to reach it.
//
// Scopes must be non-empty. A route that names no authorisation is one
// nobody decided the answer for, and admitting any authenticated
// caller to it would make the guard weaker as more routes adopted it.
type Protected struct {
	Handler http.Handler
	Scopes  []string
}

// ProtectedFunc is Protected for a bare handler function.
func ProtectedFunc(h http.HandlerFunc, scopes ...string) Protected {
	return Protected{Handler: h, Scopes: scopes}
}
