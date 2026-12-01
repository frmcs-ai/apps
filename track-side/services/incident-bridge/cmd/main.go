// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// incident-bridge — the railway incident and control-room system bridge
// (GAP-INT-004) and the OCC copilot runtime (GAP-OPS-002): the shared
// mmt-app-commons/incidentbridge service (the same code the
// public-safety CAD bridge runs) with the railway source-system
// adapters of adapters.go:
//
//	POST /tms/incident          traffic-management incident record
//	POST /railmadad/complaint   passenger helpline / Rail Madad record
//
// Each record becomes a normalised incident; the operator's rule set
// (-rules-file) decides which conformant services are called
// (advisory-messaging /advisory, trackside-warning /warn, pis /announce,
// …) through -services-map; the operator surface, the OCC copilot and
// its human apply gate are the shared service's. Nothing flows back to
// the source systems.
//
// Authentication. The shared module classifies every route on both
// listeners and will not start without a guard, so this binary
// registers mcxguard's flags: -incident-bridge-auth-issuer,
// -incident-bridge-auth-audience and -incident-bridge-auth-jwks-url,
// or -incident-bridge-auth-not-deployed "<why>". There is no third
// form and no default.
//
//	POST /tms/incident          3gpp:mc:data_service
//	POST /railmadad/complaint   3gpp:mc:data_service
//	GET  /healthz               open — liveness only
//
// and on the operator surface, POST /incidents/close,
// /copilot/summarise, /copilot/propose, /proposals/approve and
// /proposals/reject require 3gpp:mc:data_service, while /status,
// /healthz, /incidents, /incidents/get and /proposals are open reads —
// which means every retained incident's text, location and dispatch
// trail is readable by anything that can reach the status port.
//
// TS 33.180 B.4.2.2 mints no scope for an incident record; the shared
// module states why the data-service scope is what all of them ask for.
//
// This is the only railway service that takes a guard. The rest of this
// plane's operator surfaces are still unauthenticated; that is a wider
// piece of work and not something this binary can claim to have done.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/makemytechnology/mmt-app-commons/incident"
	"github.com/makemytechnology/mmt-app-commons/incidentbridge"
	"github.com/makemytechnology/mmt-mcx/mcxguard"
)

// auth is this service's authentication configuration. It is declared
// at package level so the flags exist before flag.Parse below.
var auth = mcxguard.Flags("incident-bridge")

func main() {
	cfg := incidentbridge.Flags("OCC")
	flag.Parse()
	logger := log.New(os.Stderr, "[incident-bridge] ", log.LstdFlags|log.Lmicroseconds)
	if cfg.RulesFile == "" || cfg.Intake == "" || cfg.ServicesMap == "" {
		logger.Println("incident-bridge — TMS / Rail Madad → FRMCS incident bridge + OCC copilot")
		logger.Println("Required: -rules-file, -services-map, -intake-listen")
		flag.Usage()
		os.Exit(2)
	}
	// The guard is built before anything binds, so a deployment that
	// stated neither form of authentication stops here with the reason
	// on stderr rather than after the ports are already answering.
	guard, err := auth.Build()
	if err != nil {
		logger.Fatalf("%v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if _, err := incidentbridge.Run(ctx, cfg, incidentbridge.Options{
		Name:     "incident-bridge",
		Persona:  "OCC",
		Adapters: []incident.Adapter{tmsAdapter{}, railMadadAdapter{}},
		Intake:   map[string]string{"/tms/incident": "tms", "/railmadad/complaint": "railmadad"},
		Guard:    guard,
	}, logger); err != nil {
		logger.Fatalf("%v", err)
	}
	<-ctx.Done()
	logger.Println("shutdown complete")
}
