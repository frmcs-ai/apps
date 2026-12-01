// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// cctv — Trackside CCTV / Video FRMCS application. UIC FRMCS FIS
// Fig 2; FRS §12 Video FRMCS applications (critical §12.3, non-
// critical §12.4); FRS §11.30 Transfer of CCTV archives.
//
// Accepts incoming video session requests. Critical (live) streams
// and non-critical (archive) requests are distinguished by
// CommunicationCategory. With -cctv-sip-port set it is also the MCVideo
// server the on-board CCTV pushes video to under TS 24.581 transmission
// control — the shared mmt-mcx/mcxsip/mcvideosrv mount, the same code
// the public-safety control-room MCVideo server runs, keyed by the CCTV
// group's GMK from the GMS (-cctv-gms-*). This binary owns the TS_APP
// Local Binding and category router and the -cctv-* flags.
package main

import (
	"context"
	"flag"

	"github.com/makemytechnology/mmt-mcx/mcxsip/mcvideosrv"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats = flag.String("cctv-accept-category",
		"video-critical,video-noncritical,cctv-archive",
		"Comma-separated CommunicationCategory values accepted")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz address. Empty = disabled.")

	// cfg carries the -cctv-* flags of the shared MCVideo server mount
	// (the MCVideo-specific ones as -cctv-mcvideo-…, as they always were).
	cfg = mcvideosrv.Flags("cctv", "mcvideo-", "127.0.0.1")
)

func main() {
	cfg.Optional = true // -cctv-sip-port 0 = MCVideo server off; FRMCS sessions are still accepted
	frmcsapp.App{
		Name:            "cctv",
		Description:     "Trackside CCTV / Video (UIC FRMCS FRS §12, §11.30)",
		AppCategory:     "ext.cctv",
		DefaultStaticID: "cctv-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			rt.Router = frmcsapp.NewCategoryRouter(
				tsapp.V4From(tsapp.Ipv4Address(cfg.LocalIP)),
				frmcsapp.SplitCategories(*acceptCats)...,
			)
			// Group keying (TS 33.180 clause 7.3): this server is a
			// member of the CCTV group and authenticates the pushed
			// video under its GMK from the GMS.
			if err := mcvideosrv.StartGMC(ctx, rt.Log); err != nil {
				return err
			}
			srv, err := mcvideosrv.Start(ctx, cfg, rt.Log)
			if err != nil {
				return err
			}
			if srv == nil {
				rt.Log.Printf("track-side CCTV accepts FRMCS sessions only, no transmission control (GAP-PRO-003 open in this deployment)")
			}
			extra := func() map[string]any {
				if srv == nil {
					return map[string]any{"mcvideo": "off"}
				}
				return map[string]any{"mcvideo": srv.Snapshot()}
			}
			return frmcsapp.StatusServer{Addr: *statusAddr, Service: "cctv", Extra: extra}.Start(ctx, rt)
		},
	}.Main()
}
