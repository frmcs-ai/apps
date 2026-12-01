// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package kmssrv provides the HTTPS-side adapter for a KMS (Key
// Management Server) conforming to 3GPP TS 33.180 Annex D. It maps
// the six KMS request subdirectories (init, keyprov, certcache, cert,
// lookup, redirect) onto a Handler interface whose methods receive
// decoded kmsmsg.KmsRequest values and return kmsmsg.KmsResponse
// values.
//
// The server enforces only the HTTP-layer shape (POST method, path
// routing, application/xml encoding). Business logic — certificate
// issuance, key provisioning, cache management, redirect audit — is
// entirely up to the Handler implementation, since those require the
// local KMS private key material and policy that live outside this
// package.
//
// Transport security (HTTPS) and KMS message signing/encryption are
// both the caller's responsibility: wrap NewHandler's http.Handler in
// an http.Server with a TLS config, and post-process the response
// with an XML-dsig / XML-enc pipeline if the security extension of
// D.2.2 is in use.
package kmssrv
