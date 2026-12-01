// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// location.go — the MC client as MC location
// management client (3GPP TS 24.379 clause 13.3; TS 23.280 §10.9): it
// receives the MCPTT server's location reporting configuration and explicit
// requests over a SIP MESSAGE endpoint, evaluates the configured
// triggers (cell change, travelled distance, area enter / exit,
// periodic, signalling events) against the position the plane feeds,
// and sends location reports
// to the MCPTT server gated by minimumReportInterval. The procedures live in the
// shared mmt-mcx/mclocation; this file is the flags, the OB_APP feed
// and the SIP messenger. Off unless -" + cfg.Prefix + "-location-port is set.
package mcpttcli

import (
	"context"
	"errors"
	"log"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mclocation"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
)

var locationClient *mclocation.Client

// StartLocation binds the messenger and builds the client.
func StartLocation(ctx context.Context, logger *log.Logger) error {
	if cfg.Location.Port <= 0 {
		logger.Printf("location management off (-" + cfg.Prefix + "-location-port 0): no MC location reporting (GAP-PRO-005 open in this deployment)")
		return nil
	}
	if cfg.Location.Server == "" {
		return errors.New("mcptt location: -" + cfg.Prefix + "-location-server is required")
	}
	handle := func(req mcdata.Request) (mcdata.Response, bool) {
		if req.Method != "MESSAGE" || locationClient == nil {
			return mcdata.Response{Code: 405, Reason: "Method Not Allowed"}, true
		}
		return locationClient.HandleMessage(req, req.PAssertedIdentity)
	}
	msg, err := mcxsip.StartMessenger(ctx, mcxsip.MessengerOptions{LocalIP: cfg.LocalIP, Port: cfg.Location.Port, Server: cfg.Location.Server, Handle: handle, Log: logger.Printf})
	if err != nil {
		return err
	}
	c, err := mclocation.NewClient(mclocation.ServiceMCPTT, cfg.SIPLocalURI, msg, logger.Printf)
	if err != nil {
		return err
	}
	locationClient = c
	logger.Printf("location management client %s on %s:%d, reports to %s", cfg.SIPLocalURI, cfg.LocalIP, cfg.Location.Port, cfg.Location.Server)
	return nil
}

// LocationClient is the running location management client, nil when
// location management is off.
func LocationClient() *mclocation.Client { return locationClient }
