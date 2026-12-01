// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package frmcsapp provides the standard bootstrap for an on-board
// FRMCS service: flag parsing, TLS cert loading, OB_APP client
// construction, Local Binding (FFFIS §9.1.12), signal-driven graceful
// shutdown, and an event-loop dispatcher that routes each ObEventType
// variant to a user-supplied handler.
//
// The on-board bootstrap is a sibling of the trackside bootstrap at
// ../../../../track-side/libs/railway-common/frmcsapp — both follow
// the same pattern but are typed against their respective reference
// point (OB_APP here, TS_APP trackside).
//
// Typical usage — a whole service main() is:
//
//	func main() {
//	    frmcsapp.App{
//	        Name:            "rec",
//	        Description:     "On-board Railway Emergency Comms (FRS §10.11)",
//	        AppCategory:     "vas",
//	        DefaultStaticID: "rec-onboard-01",
//	    }.Main()
//	}
//
// Services that need custom behaviour set the On* func fields on App.
// Any unset hook falls back to a logging default (incoming sessions
// are rejected).
package frmcsapp
