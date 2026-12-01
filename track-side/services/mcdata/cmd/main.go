// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// mcdata — MCData server for the FRMCS track-side plane: the
// participating and controlling MCData functions of 3GPP TS 24.282 for
// standalone short data service over the signalling control plane
// (§9.2.2.3, §9.2.2.4) and disposition notifications (§12.2), as
// implemented once in the shared mmt-mcx/mcdata.Server. It is the
// server the FRMCS v2 messaging applications (critical advisory
// messaging FRS §11.15, driver advisory §11.25, trackside maintenance
// warning §11.7, PIS text) ride for SDS; on-board and track-side
// application clients register with it and exchange SIP MESSAGE
// requests through it.
//
// Like the KMS it is mounted as a trackside FRMCS application
// (TS_APP local binding, category "mcx-data") so the FRMCS gateway sees
// it, and it plays the SIP registrar of RFC 3261 §10.3 because no IMS
// core asserts identities on this plane (TS 24.282 §7.3 binding).
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats    = flag.String("mcdata-accept-category", "mcx-data", "Comma-separated CommunicationCategory values accepted on the TS_APP side")
	statusAddr    = flag.String("status-addr", "", "HTTP status/healthz address, e.g. :8080. Empty = disabled.")
	localAppIP    = flag.String("mcdata-local-ip", "", "Local IPv4 address placed in Via and Warning headers and returned on TS_APP accept (required)")
	sipListenHost = flag.String("mcdata-sip-host", "0.0.0.0", "SIP listen host")
	sipListenPort = flag.Int("mcdata-sip-port", 0, "SIP listen port (UDP, required)")
	serverPSI     = flag.String("mcdata-psi", "", "Public service identity of this MCData server, e.g. sip:mcdata@frmcs.example.com (required; TS 24.282 §9.2.2.4.1.1 item 7)")
	maxSDSBytes   = flag.Int("mcdata-max-data-size-sds-bytes", 0, "<max-data-size-sds-bytes> of the MCData service configuration document (TS 24.484; TS 24.282 §11.1 items 3/5; required)")
	regExpires    = flag.Duration("mcdata-register-default-expires", 0, "Locally configured registration lifetime used when a REGISTER carries no Expires (RFC 3261 §10.3 item 7; required)")
)

func main() {
	frmcsapp.App{
		Name:            "mcdata",
		Description:     "Track-side MCData server (3GPP TS 24.282 standalone SDS; FRMCS FRS §11.15/§11.25/§11.7 messaging transport)",
		AppCategory:     "ext.mcdata",
		DefaultStaticID: "mcdata-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			if *localAppIP == "" || *sipListenPort <= 0 {
				return fmt.Errorf("mcdata: -mcdata-local-ip and -mcdata-sip-port are required")
			}
			rt.Router = frmcsapp.NewCategoryRouter(tsapp.V4From(tsapp.Ipv4Address(*localAppIP)), frmcsapp.SplitCategories(*acceptCats)...)
			groups, err := newMCGroups()
			if err != nil {
				return err
			}
			srv, err := mcxsip.StartServer(ctx, mcxsip.ServerOptions{ListenHost: *sipListenHost, Port: *sipListenPort, LocalIP: *localAppIP, PSI: *serverPSI,
				MaxSDSBytes: *maxSDSBytes, DefaultExpires: *regExpires, Groups: groups, Log: rt.Log.Printf})
			if err != nil {
				return err
			}
			rt.Log.Printf("MCData SIP listener bound to %s:%d (UDP) as %s", *sipListenHost, *sipListenPort, *serverPSI)
			return frmcsapp.StatusServer{Addr: *statusAddr, Service: "mcdata", Extra: srv.Snapshot, Routes: map[string]http.Handler{}}.Start(ctx, rt)
		},
	}.Main()
}
