// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// mciwf — the interworking function between the FRMCS MCX plane and a
// legacy radio system (railway GAP-INT-002: GSM-R for the EU transition,
// the VHF / analogue estate in India), on the shared mmt-mcx/mciwf core
// (3GPP TS 23.283; TS 29.379 on IWF-1; TS 29.582 on IWF-2). The GSM-R
// and analogue-FM sides are explicit not-deployed adapters until a
// corridor names its legacy radio; the loopback side is the bench.
// The service itself is the shared mmt-mcx/mcxsip/iwfsrv package (the
// same code on both planes); this binary owns the -iwf-* flags and the
// process shell.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxsip/iwfsrv"
)

var (
	statusAddr   = flag.String("status-addr", "", "HTTP status/healthz/intake address (required)")
	mapFile      = flag.String("iwf-map", "", "JSON identity mapping (TS 23.283 8.1): system, iwf_id, users, groups; required")
	lmrSystem    = flag.String("iwf-lmr", "", "LMR side: loopback | gsm-r | analogue-fm | tetra | p25 | dmr (must match the map's system); required")
	lmrGateway   = flag.String("iwf-lmr-gateway", "", "Legacy gateway address for the LMR side; empty = that side explicitly not deployed")
	localIP      = flag.String("iwf-local-ip", "127.0.0.1", "Local IPv4 for SIP, RTP and floor control")
	sipPort      = flag.Int("iwf-sip-port", 0, "Local UDP port of the IWF's SIP endpoint toward the MCPTT server (required)")
	rtpPort      = flag.Int("iwf-rtp-port", 0, "Local RTP port the IWF offers for speech (TS 29.379 6.6.2.1.1.1); required")
	floorPort    = flag.Int("iwf-floor-port", 0, "Local port the IWF offers for the media-floor control entity (6.6.2.1.1.1 item 4); required")
	mcpttServer  = flag.String("iwf-mcptt-server", "", "host:port of the MCPTT server's SIP listener (IWF-1); required")
	controlPSI   = flag.String("iwf-controlling-psi", "", "Public service identity of the controlling MCPTT function for the interworking groups (10.1.3.1.1 item 2); required")
	partPSI      = flag.String("iwf-participating-psi", "", "PSI of the participating MCPTT function for private calls toward MC users (TS 24.379 11.1.1.2.1.1 item 1)")
	sessExpires  = flag.Int("iwf-session-expires", 1800, "Session-Expires the IWF includes (6.6.2.1.2 item 1)")
	mcdataServer = flag.String("iwf-mcdata-server", "", "host:port of the MCData server (IWF-2); empty = SDS interworking NOT deployed")
	mcdataPSI    = flag.String("iwf-mcdata-psi", "", "Participating MCData function PSI (MESSAGE Request-URI)")
	mcdataPort   = flag.Int("iwf-mcdata-sip-port", 0, "Local UDP port of the IWF's MCData client(s)")
	mcdataMax    = flag.Int("iwf-mcdata-max-sds-bytes", 0, "<max-data-size-sds-bytes> (TS 24.484)")
)

func main() {
	flag.Parse()
	logger := log.New(os.Stderr, "[mciwf] ", log.LstdFlags|log.Lmicroseconds)
	if *statusAddr == "" {
		logger.Fatal("required: -status-addr")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	f, err := iwfsrv.Start(ctx, iwfsrv.Options{ServiceName: "mciwf", MapFile: *mapFile, LMRSystem: *lmrSystem, LMRGateway: *lmrGateway, LocalIP: *localIP,
		SIPPort: *sipPort, RTPPort: *rtpPort, FloorPort: *floorPort, MCPTTServer: *mcpttServer, ControllingPSI: *controlPSI, ParticipatingPSI: *partPSI,
		SessionExpires: *sessExpires, MCDataServer: *mcdataServer, MCDataPSI: *mcdataPSI, MCDataPort: *mcdataPort, MCDataMaxSDSBytes: *mcdataMax}, logger)
	if err != nil {
		logger.Fatalf("%v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	for path, h := range f.Routes() {
		mux.Handle(path, h)
	}
	hs := &http.Server{Addr: *statusAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatalf("status: %v", err)
		}
	}()
	<-ctx.Done()
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = hs.Shutdown(c)
}
