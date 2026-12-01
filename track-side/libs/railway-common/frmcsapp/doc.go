// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package frmcsapp provides the standard bootstrap for a trackside
// FRMCS service: flag parsing, TLS cert loading, TS_APP client
// construction, Local Binding (FFFIS §10.1.11), signal-driven
// graceful shutdown, and an event-loop dispatcher that routes each
// TsEventType variant to a user-supplied handler.
//
// Typical usage — a whole service main() is:
//
//	func main() {
//	    frmcsapp.App{
//	        Name:            "pki",
//	        Description:     "Trackside PKI (UIC FRMCS FIS Fig 2; SRS §15)",
//	        AppCategory:     "ext.pki",
//	        DefaultStaticID: "pki-trackside-01",
//	    }.Main()
//	}
//
// Services that need custom behaviour set the On* func fields on App.
// Any unset hook falls back to a logging default (incoming sessions
// are rejected).
package frmcsapp
