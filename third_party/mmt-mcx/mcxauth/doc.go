// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package mcxauth implements the OpenID Connect profile for MCX
// defined in 3GPP TS 33.180 v19.4.0 Annex B (normative). It provides
// Go types and parsing helpers for MC ID tokens, access tokens, and
// security tokens — the JWTs exchanged with the Identity Management
// Server (IdMS) before any trackside service can talk to an MCX
// resource server.
//
// What's in scope here:
//
//   - Scope constants for every MCX resource server (Annex B.4.2.2).
//   - Standard + MCX claims for ID tokens (B.2.1), access tokens
//     (B.2.2), and security tokens (B.8).
//   - JSON wire types for the authentication and token endpoints:
//     AuthRequest (B.4.2.2), TokenResponse (B.4.2.5 / B.5.3),
//     TokenExchangeRequest (B.7.2), TokenExchangeResponse (B.7.3).
//   - Claim parsing from JWT compact serialisation (RFC 7519).
//   - PKCE helpers (RFC 7636) for the native client flow (B.4.2.1).
//   - JWS signature verification against the IdMS JWKS endpoint
//     (jwks.go: JWKSClient, Verifier), with "none" and unlisted
//     algorithms refused.
//   - The HTTP client for the Authorization Code and token-exchange
//     flows (client.go).
//   - Strict resource-server admission of an access token
//     (VerifyAccessTokenFor in verifyfor.go): issuer, audience,
//     expiry — which this profile requires rather than treats as
//     optional — not-before, and the scopes an operation requires.
//     Use it, not VerifyAccessToken, on anything that changes state:
//     VerifyAccessToken checks the signature and the expiry only, so
//     on its own it admits a token minted for a different service.
//
// What's out of scope:
//
//   - Token storage and refresh scheduling on the client side.
//   - Any decision about WHICH scope an operation needs; that is the
//     resource server's, and in this estate it is stated at the
//     route (see mmt-mcx/mcxguard).
//   - Revocation. A token is accepted until it expires; there is no
//     introspection call (RFC 7662) and no revocation list, so the
//     expiry an IdMS mints is the only bound on a leaked credential.
package mcxauth
