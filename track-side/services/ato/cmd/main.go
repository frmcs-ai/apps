// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// ato — Automatic Train Operation trackside application.
// UIC FRMCS FIS Fig 2; FIS §4.2 ATO flows; FRS §11.5 ATO
// communication. Application-plane framing per ERA Subset-037-3
// v4.1.4 packet-switched binding.
//
// Hosts the ATO-TS trackside entity. Accepts incoming ATO sessions
// from on-board ATO clients, tracks per-train bearer state
// (sequence numbers, frame counters, last-heard) via the
// BearerRegistry, and surfaces live stats at /status.
package main

import (
	"context"
	"flag"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats = flag.String("ato-accept-category",
		"ato-comm,ato-handover",
		"Comma-separated CommunicationCategory values accepted (FRS §11.5)")
	localAppIP = flag.String("ato-local-ip", "127.0.0.1", "Local application IPv4 address for Accept responses")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz address. Empty = disabled.")
)

var bearers = newBearerRegistry()

func main() {
	frmcsapp.App{
		Name:            "ato",
		Description:     "Trackside Automatic Train Operation (UIC FRMCS FIS §4.2; FRS §11.5; Subset-037-3)",
		AppCategory:     tsapp.AppATO,
		DefaultStaticID: "ato-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				tsapp.V4From(tsapp.Ipv4Address(*localAppIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "ato",
				Extra:   func() map[string]any { return map[string]any{"bearer": bearers.Snapshot()} },
			}.Start(ctx, rt)
		},
		OnIncomingSession: func(ctx context.Context, rt *frmcsapp.Runtime, ev *tsapp.IncomingSessionNotifData) (tsapp.IncomingSessionNotificationResponseData, error) {
			if rt.Router == nil || rt.Router.Decide(ev.CommunicationCategory) != frmcsapp.PolicyAccept {
				rt.Log.Printf("ato: reject sid=%s cat=%s", ev.SessionId, ev.CommunicationCategory)
				return tsapp.Reject(), nil
			}
			bearers.Track(string(ev.SessionId))
			rt.Log.Printf("ato: accept sid=%s remote=%s", ev.SessionId, ev.RemoteId)
			return tsapp.Accept(rt.Router.LocalAppIP), nil
		},
		OnSessionClosure: func(ctx context.Context, rt *frmcsapp.Runtime, ev *tsapp.SessionClosureNotifData) {
			bearers.Remove(string(ev.SessionId))
			rt.Log.Printf("ato: session closed sid=%s by=%s", ev.SessionId, ev.SessionOriginator)
		},
	}.Main()
}
