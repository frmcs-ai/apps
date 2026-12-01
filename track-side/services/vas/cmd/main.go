// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// vas — Voice Application Subsystem trackside FRMCS application.
// UIC FRMCS FIS Fig 2; SRS §24 Voice Application Subsystem;
// FRS §10 voice applications — REC §10.11, generic voice §10.2,
// shunting §10.8, safety device; FIS §4.3 (REC flows) + §4.4 (voice).
//
// The MCPTT server itself — TS 24.379 call control and procedures,
// TS 24.380 floor control, TS 33.180 end-to-end security and group
// keying, MC QoS invocation, LMR interworking — is the shared
// mmt-mcx/mcxsip/mcpttsrv mount, the same code the public-safety
// control-room MCPTT server runs. This binary owns what is railway:
// the TS_APP Local Binding and category router, the four FIS Figure 2
// sub-apps and their admission policy (subapps.go), the FRMCS
// Application Catalogue binding for MC QoS (catalogue.go) and the
// -vas-* flags.
package main

import (
	"context"
	"flag"

	"github.com/makemytechnology/mmt-mcx/mcxsip/mcpttsrv"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats = flag.String("vas-accept-category",
		DefaultCategories,
		"Comma-separated CommunicationCategory values accepted — covers the 4 FIS Fig 2 blue-pill sub-apps: REC / VOICE / SHUNTING / SAFETY-DEVICE")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz address, e.g. :8080. Empty = disabled.")

	// cfg carries every -vas-* flag of the shared mount (the names both
	// planes have always used: -vas-sip-port, -vas-e2e-security, …).
	cfg = mcpttsrv.Flags("vas", mcpttsrv.Defaults{
		LocalIP:    "127.0.0.1",
		ServiceURI: "sip:mcptt-participating@frmcs.example.com",
		WarnAgent:  "vas",
	})
)

func main() {
	frmcsapp.App{
		Name:            "vas",
		Description:     "Trackside Voice Application Subsystem (UIC FRMCS SRS §24; FRS §10; FIS §4.3, §4.4; 3GPP TS 24.379)",
		AppCategory:     tsapp.AppVAS,
		DefaultStaticID: "vas-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				tsapp.V4From(tsapp.Ipv4Address(cfg.LocalIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			cfg.Policy = railwayPolicy()
			cfg.QoS.AppID = "frmcs-vas"
			cfg.QoS.ForSubApp = forSubApp
			cfg.QoS.ResPrio = resPrioFor
			srv, err := mcpttsrv.Start(ctx, cfg, rt.Log)
			if err != nil {
				return err
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "vas",
				Extra:   srv.Snapshot,
				Routes:  srv.Routes(),
			}.Start(ctx, rt)
		},
	}.Main()
}
