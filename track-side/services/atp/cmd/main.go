// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// atp — Automatic Train Protection trackside application, registered
// as AppCategory "etcs" per the EU profile (FRS §1.2.1.1.11). Hosts
// the ATP-TS entity — implemented as an ETCS RBC when running under
// ERTMS/ETCS.
//
// Specs: UIC FRMCS FIS §4.1 ATP flows + §4.1.6 handover; FRS §11.4;
// ERA Subset-037-1 architecture, Subset-037-3 packet-switched data
// bearer (on-board ETCS EVC ↔ RBC), Subset-098 RBC-RBC safe
// communication (adjacent RBC handover), Subset-054 ETCS variables.
//
// Two peer profiles per incoming TS_APP session:
//   - CommunicationCategory `atp-etcs` / `atp-handover` — train-
//     facing ETCS EVC, application-plane frames are Subset-037-3
//     PDUs (see libs/railway-common/subset037).
//   - CommunicationCategory `rbc-rbc` — peer Radio Block Centre,
//     application-plane frames are Subset-098 SAI messages (see
//     libs/railway-common/subset098).
//
// Both profiles are tracked by the BearerRegistry so /status shows
// live peer counts, last sequence numbers, and last-heard timestamps.
package main

import (
	"context"
	"flag"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats = flag.String("atp-accept-category",
		"atp-etcs,atp-handover,rbc-rbc",
		"Comma-separated CommunicationCategory values accepted (Subset-037-3 EVC + Subset-098 RBC-RBC)")
	localAppIP = flag.String("atp-local-ip", "127.0.0.1", "Local application IPv4 address for Accept responses")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz address. Empty = disabled.")
)

var bearers = newBearerRegistry()

func main() {
	frmcsapp.App{
		Name:            "atp",
		Description:     "Trackside ATP / ETCS RBC (UIC FRMCS FIS §4.1; FRS §11.4; Subset-037-1/3, Subset-098, Subset-054)",
		AppCategory:     tsapp.AppETCS,
		DefaultStaticID: "etcs-ts-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				tsapp.V4From(tsapp.Ipv4Address(*localAppIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "atp",
				Extra:   func() map[string]any { return map[string]any{"bearer": bearers.Snapshot()} },
			}.Start(ctx, rt)
		},
		OnIncomingSession: func(ctx context.Context, rt *frmcsapp.Runtime, ev *tsapp.IncomingSessionNotifData) (tsapp.IncomingSessionNotificationResponseData, error) {
			if rt.Router == nil || rt.Router.Decide(ev.CommunicationCategory) != frmcsapp.PolicyAccept {
				rt.Log.Printf("atp: reject sid=%s cat=%s", ev.SessionId, ev.CommunicationCategory)
				return tsapp.Reject(), nil
			}
			kind := peerKindForCategory(string(ev.CommunicationCategory))
			bearers.Track(string(ev.SessionId), kind)
			rt.Log.Printf("atp: accept %s peer sid=%s remote=%s cat=%s", kind, ev.SessionId, ev.RemoteId, ev.CommunicationCategory)
			return tsapp.Accept(rt.Router.LocalAppIP), nil
		},
		OnSessionClosure: func(ctx context.Context, rt *frmcsapp.Runtime, ev *tsapp.SessionClosureNotifData) {
			bearers.Remove(string(ev.SessionId))
			rt.Log.Printf("atp: session closed sid=%s by=%s", ev.SessionId, ev.SessionOriginator)
		},
	}.Main()
}
