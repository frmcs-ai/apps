// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// gmc.go — the on-board CCTV publisher as group management client
// (3GPP TS 24.481 clause 6.3.13.2.1) for the CCTV group: it is keyed
// by the KMS as its MCVideo ID, subscribes to the GMS for the group's
// GKTPs element, receives the GMK of TS 33.180 clause 5.7 and protects
// the MCVideo push with it (clause 7.3: CS-ID 5 for MCVideo, MKI =
// GMK-ID || GUK-ID, 7.4.2). This replaces the retired provisioning-file
// path that carried an already-issued GMK with an "authenticated
// provisioning" assertion. Off unless -cctv-gms-server is set; then
// the MCVideo push is clear RTP and the status says so.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcgms"
	"github.com/makemytechnology/mmt-mcx/srtp"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
)

var (
	cctvGMSServer   = flag.String("cctv-gms-server", "", "host:port of the group management server's SIP listener. Empty = group keying not deployed: the MCVideo push is clear RTP.")
	cctvGMSPSI      = flag.String("cctv-gms-psi", "", "GMS public service identity for subscriptions (TS 24.481 §6.3.13.2.1 b)")
	cctvGMSURI      = flag.String("cctv-gms-uri", "", "GMS server URI every GKTP must be signed as (TS 33.180 §5.7.2 step 2)")
	cctvGMSXCAPRoot = flag.String("cctv-gms-xcap-root", "", "XCAP root URI configured in this client (TS 24.481 §6.3.13.2.1 a)")
	cctvGMCPort     = flag.Int("cctv-gmc-port", 0, "UDP port of this client's group management SIP endpoint (its Contact for NOTIFYs)")
	cctvGMSGroup    = flag.String("cctv-gms-group", "", "MC group ID of the CCTV group whose GMK keys the MCVideo push")
	cctvGMSExpires  = flag.Duration("cctv-gms-expires", 0, "Subscription lifetime requested from the GMS (RFC 6665 §4.1.2.1)")
	cctvGMSToken    = flag.String("cctv-gms-access-token", "", "<mcptt-access-token> for the SUBSCRIBE (TS 24.481 §6.3.13.2.1 c); empty only against a GMS configured not-deployed")
	cctvGMSSkew     = flag.Duration("cctv-gms-clock-skew", 0, "Allowed |now − GKTP I_MESSAGE timestamp| and replay window (RFC 3830 §5.4)")
	cctvKMSBase     = flag.String("cctv-kms-base", "", "KMS HTTPS root including the TS 33.180 D.2.1 tree")
	cctvKMSURI      = flag.String("cctv-kms-uri", "", "KMS URI (KmsUri of the KMS certificate)")
	cctvTrKFile     = flag.String("cctv-kms-transport-key-file", "", "File holding the 32-octet Transport Key shared with the KMS (TS 33.180 D.3.4.1)")
	cctvKMSCAFile   = flag.String("cctv-kms-server-ca", "", "PEM CA bundle that signs the KMS HTTPS certificate (empty = system roots)")
	cctvKMSTimeout  = flag.Duration("cctv-kms-timeout", 10*time.Second, "HTTP timeout for KMS provisioning")
)

// cctvGMC is the running client; nil when group keying is not deployed.
var cctvGMC *mcxsip.GMC

// startGMC mounts the client from the -cctv-gms-* / -cctv-kms-* flags,
// keyed as the MCVideo ID of -cctv-mcvideo-id.
func startGMC(ctx context.Context, logger *log.Logger) error {
	if *cctvGMSServer == "" {
		logger.Printf("cctv gmc: group keying NOT deployed (-cctv-gms-server empty): the MCVideo push is clear RTP (GAP-RUN-001 CCTV open in this deployment)")
		return nil
	}
	if *cctvGMSPSI == "" || *cctvGMSURI == "" || *cctvGMSXCAPRoot == "" || *cctvGMCPort <= 0 || *cctvGMSGroup == "" || *cctvGMSExpires <= 0 || *cctvGMSSkew <= 0 {
		return errors.New("cctv gmc: -cctv-gms-psi, -cctv-gms-uri, -cctv-gms-xcap-root, -cctv-gmc-port, -cctv-gms-group, -cctv-gms-expires and -cctv-gms-clock-skew are required with -cctv-gms-server")
	}
	if *mcvID == "" || *cctvKMSBase == "" || *cctvKMSURI == "" || *cctvTrKFile == "" {
		return errors.New("cctv gmc: the client is keyed as -cctv-mcvideo-id by the KMS of -cctv-kms-base / -cctv-kms-uri / -cctv-kms-transport-key-file")
	}
	gmc, err := mcxsip.StartGMC(ctx, mcxsip.GMCOptions{
		LocalIP: *localAppIP, Port: *cctvGMCPort, Server: *cctvGMSServer,
		Config: mcgms.ClientConfig{UserID: *mcvID, PSI: *cctvGMSPSI, XCAPRoot: *cctvGMSXCAPRoot, GMSURI: *cctvGMSURI, AccessToken: *cctvGMSToken, Expires: *cctvGMSExpires},
		KMS:    mcxsip.KMSOptions{Base: *cctvKMSBase, URI: *cctvKMSURI, TransportKeyFile: *cctvTrKFile, ServerCAFile: *cctvKMSCAFile, Timeout: *cctvKMSTimeout, ClockSkew: *cctvGMSSkew},
		Groups: []string{*cctvGMSGroup}, Log: logger.Printf})
	if err != nil {
		return err
	}
	cctvGMC = gmc
	return nil
}

// groupProtector derives this publisher's SRTP context for the CCTV
// group (TS 33.180 7.4.2: CS-ID 5 MCVideo, own GUK-ID) and returns
// the protector with its MKI (GMK-ID || GUK-ID).
func groupProtector() (RTPProtector, []byte, error) {
	if cctvGMC == nil {
		return nil, nil, errors.New("group keying not deployed")
	}
	txCtx, gk, err := cctvGMC.Transmit(*cctvGMSGroup, 5)
	if err != nil {
		return nil, nil, fmt.Errorf("cctv gmc: no GMK for %s: %w", *cctvGMSGroup, err)
	}
	p, err := srtp.NewGCM(txCtx.MasterKey, txCtx.MasterSalt, txCtx.MKI)
	if err != nil {
		return nil, nil, err
	}
	_ = gk
	return p, txCtx.MKI, nil
}

// gmcSnapshot is the /status view of the client.
func gmcSnapshot() map[string]any {
	if cctvGMC == nil {
		return map[string]any{"deployed": false}
	}
	s := cctvGMC.Snapshot()
	s["deployed"] = true
	s["group"] = *cctvGMSGroup
	return s
}
