// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// gmc.go — the MC client as group management client
// (3GPP TS 24.481 clause 6.3.13.2.1): it subscribes to the GMS for the
// GKTPs element of each group it is a member of, receives the GMKs of
// TS 33.180 clause 5.7 and keys group-call media with them (clause
// 7.3: CS-ID 4, MKI = GMK-ID || GUK-ID; other members' streams are
// keyed from their MKI, 7.4.2). Off unless -" + cfg.Prefix + "-gms-server is set;
// then a call to a group carries a private-call PCK the terminating
// side refuses, which is the honest outcome of an undeployed GMS.
package mcpttcli

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcgms"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
)

// gmcRef is the running client; nil when group keying is not deployed.
var gmcRef *mcxsip.GMC

// StartGMC mounts the client from the -" + cfg.Prefix + "-gms-* flags, reusing the
// client's KMS identity and provisioning flags (e2e.go).
func StartGMC(ctx context.Context, logger *log.Logger) error {
	if cfg.GMC.Server == "" {
		logger.Printf("mcptt gmc: group keying NOT deployed (-" + cfg.Prefix + "-gms-server empty): group calls carry no GMK")
		return nil
	}
	if cfg.GMC.PSI == "" || cfg.GMC.URI == "" || cfg.GMC.XCAPRoot == "" || cfg.GMC.Port <= 0 || cfg.GMC.Groups == "" || cfg.GMC.Expires <= 0 || cfg.GMC.ClockSkew <= 0 {
		return errors.New("mcptt gmc: -" + cfg.Prefix + "-gms-psi, -" + cfg.Prefix + "-gms-uri, -" + cfg.Prefix + "-gms-xcap-root, -" + cfg.Prefix + "-gmc-port, -" + cfg.Prefix + "-gms-groups, -" + cfg.Prefix + "-gms-expires and -" + cfg.Prefix + "-gms-clock-skew are required with -" + cfg.Prefix + "-gms-server")
	}
	if cfg.E2E.MCID == "" || cfg.E2E.KMSBase == "" || cfg.E2E.KMSURI == "" || cfg.E2E.TrKFile == "" {
		return errors.New("mcptt gmc: the group management client is keyed as -" + cfg.Prefix + "-mc-id by the KMS of -" + cfg.Prefix + "-kms-base / -" + cfg.Prefix + "-kms-uri / -" + cfg.Prefix + "-kms-transport-key-file")
	}
	var groups []string
	for _, g := range strings.Split(cfg.GMC.Groups, ",") {
		if g = strings.TrimSpace(g); g != "" {
			groups = append(groups, g)
		}
	}
	gmc, err := mcxsip.StartGMC(ctx, mcxsip.GMCOptions{
		LocalIP: cfg.LocalIP, Port: cfg.GMC.Port, Server: cfg.GMC.Server,
		Config: mcgms.ClientConfig{UserID: cfg.E2E.MCID, PSI: cfg.GMC.PSI, XCAPRoot: cfg.GMC.XCAPRoot, GMSURI: cfg.GMC.URI, AccessToken: cfg.GMC.Token, Expires: cfg.GMC.Expires},
		KMS:    mcxsip.KMSOptions{Base: cfg.E2E.KMSBase, URI: cfg.E2E.KMSURI, TransportKeyFile: cfg.E2E.TrKFile, ServerCAFile: cfg.E2E.KMSCAFile, Timeout: cfg.E2E.KMSTimeout, ClockSkew: cfg.GMC.ClockSkew},
		Groups: groups, Log: logger.Printf})
	if err != nil {
		return err
	}
	gmcRef = gmc
	return nil
}

// IsKeyedGroup reports whether recipient is a group this client
// subscribes GMKs for.
func IsKeyedGroup(recipient string) bool {
	if gmcRef == nil {
		return false
	}
	for _, g := range gmcRef.Groups() {
		if g == recipient {
			return true
		}
	}
	return false
}

// GMCSnapshot is the /status view of the client.
func GMCSnapshot() map[string]any {
	if gmcRef == nil {
		return map[string]any{"deployed": false}
	}
	s := gmcRef.Snapshot()
	s["deployed"] = true
	s["checked_at"] = time.Now().UTC().Format(time.RFC3339)
	return s
}
