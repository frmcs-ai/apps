// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcxguard puts an identity in front of an HTTP operation
// that changes what a mission-critical system does.
//
// Why it exists. Every operator-facing HTTP surface in this estate —
// start a broadcast call, revoke a floor, publish a warning to a cell
// broadcast area, patch two talkgroups, dispatch a unit — answered
// any caller that could reach the port. That is recorded as the most
// consequential item in docs/PS-FEATURE-GAPS-2026-09-07.md: the
// authorisation model exists in the library (mcxauth implements the
// TS 33.180 Annex B OpenID Connect profile in full, including
// signature verification) and no service consumed it. This package is
// the piece that lets a service consume it in one line per route.
//
// What it does. Guard.Protect wraps a handler so that a request must
// carry a Bearer access token (RFC 6750 2.1) that mcxauth accepts for
// this service — right issuer, right audience, unexpired, and
// carrying the scope the route states it needs (TS 33.180 B.4.2.2
// scope values). The accepted claims are placed in the request
// context so the handler can record WHO performed the operation,
// which is what an evidentiary record needs and what an anonymous
// surface can never supply.
//
// What it deliberately refuses to do.
//
//   - There is no default configuration. New refuses a Config missing
//     the issuer, the audience or the JWKS URL, because each omission
//     turns the check into a formality. A service that cannot build a
//     Guard must not start.
//   - There is no fallback to unauthenticated when the identity
//     service is unreachable. A guard that cannot fetch the issuer's
//     keys answers 503 with a message naming the endpoint, never 200
//     and never 401 — 401 would tell an operator their credentials
//     are wrong when the truth is that this service cannot check
//     them.
//   - Running without authentication is possible, because a bench and
//     an isolated deployable both need it, but only by saying so:
//     NotDeployed requires a written reason, records it, puts it in
//     Status for the /status document, and marks every response with
//     the X-MCX-Authentication header so a caller cannot mistake an
//     unguarded system for a guarded one.
//
// What is still absent with this package in place, stated so a
// deployment is not read as more protected than it is:
//
//   - No revocation. mcxauth has no introspection (RFC 7662) call and
//     no revocation list, so a leaked token is valid until its exp.
//   - No authorisation beyond scope. A scope says which class of
//     operation the holder may perform, not which groups, units or
//     areas they may perform it on. Per-object authorisation belongs
//     to each service's own policy and is not modelled here.
//   - No mutual TLS, and no transport requirement of any kind: this
//     package checks a token, and a token on a cleartext link is a
//     token anyone on the path can copy. Terminating TLS is the
//     deployment's job and this package cannot verify it was done.
//   - No audit trail of its own. It puts the caller's identity in the
//     request context; retaining that is mcrecord's business, and a
//     service that does not do so leaves no record of who acted.
package mcxguard
