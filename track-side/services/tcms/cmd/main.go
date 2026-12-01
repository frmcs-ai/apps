// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// tcms — Train Control and Management System trackside application.
// UIC FRMCS FIS Fig 2; FIS §4.5 "TCMS Train to Track Communication";
// FRS §11.x TCMS-related data applications. On-board physical layer
// per ERA Subset-147 v1.0.0 (consist network + TRDP Process Data).
//
// Trackside TCMS accepts telemetry sessions opened by on-board TCMS
// gateways inside trains. The session's RemoteId is parsed as an
// IEC 61375-2-5 URI (device.function@vehicle.consist.train) so the
// operator /status view groups peers by train/consist/vehicle.
// Incoming application-plane frames are decoded as Subset-147 TRDP
// Process Data telegrams via the ConsistRegistry.
package main

import (
	"context"
	"flag"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats = flag.String("tcms-accept-category", "tcms-data", "Comma-separated CommunicationCategory values accepted")
	localAppIP = flag.String("tcms-local-ip", "127.0.0.1", "Local application IPv4 address for Accept responses")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz address (e.g. :8080). Empty = disabled.")
)

var consist = newConsistRegistry()

func main() {
	frmcsapp.App{
		Name:            "tcms",
		Description:     "Trackside Train Control & Management System (UIC FRMCS FIS §4.5; Subset-147)",
		AppCategory:     tsapp.AppTCMS,
		DefaultStaticID: "tcms-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				tsapp.V4From(tsapp.Ipv4Address(*localAppIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "tcms",
				Extra:   func() map[string]any { return map[string]any{"consist": consist.Snapshot()} },
			}.Start(ctx, rt)
		},
		OnIncomingSession: func(ctx context.Context, rt *frmcsapp.Runtime, ev *tsapp.IncomingSessionNotifData) (tsapp.IncomingSessionNotificationResponseData, error) {
			if rt.Router == nil || rt.Router.Decide(ev.CommunicationCategory) != frmcsapp.PolicyAccept {
				rt.Log.Printf("tcms: reject sid=%s cat=%s", ev.SessionId, ev.CommunicationCategory)
				return tsapp.Reject(), nil
			}
			consist.Track(string(ev.SessionId), string(ev.RemoteId))
			rt.Log.Printf("tcms: accept sid=%s remote=%s", ev.SessionId, ev.RemoteId)
			return tsapp.Accept(rt.Router.LocalAppIP), nil
		},
		OnSessionClosure: func(ctx context.Context, rt *frmcsapp.Runtime, ev *tsapp.SessionClosureNotifData) {
			consist.Remove(string(ev.SessionId))
			rt.Log.Printf("tcms: session closed sid=%s by=%s", ev.SessionId, ev.SessionOriginator)
		},
	}.Main()
}
