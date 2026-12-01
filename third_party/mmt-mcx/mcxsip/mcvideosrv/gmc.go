// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// gmc.go — the MCVideo server as a member of the video group: a group management client (3GPP TS 24.481 clause 6.3.13.2.1)
// keyed by the KMS as its own MCVideo ID, subscribed to the GMS for
// the group's GKTPs element, holding the GMK of TS 33.180 clause 5.7
// and authenticating every pushed video packet under it (clause 7.5.2:
// the MKI GMK-ID || GUK-ID selects the transmitter's context, derived
// on first sight per 7.4.2 with CS-ID 5). With group keying deployed,
// clear RTP is rejected; without it (-" + cfg.Prefix + "-gms-server empty) the push
// is accepted in the clear and the status says so.
package mcvideosrv

import (
	"context"
	"encoding/hex"
	"errors"
	"log"
	"sync"

	"github.com/makemytechnology/mmt-mcx/mcgms"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/makemytechnology/mmt-mcx/srtp"
)

// gmcRef is the running client; nil when group keying is not deployed.
var gmcRef *mcxsip.GMC

// groupRx is one transmitter's receive context, keyed by its MKI.
type groupRx struct {
	rx    *srtp.GCM
	index srtp.IndexTracker
	mu    sync.Mutex
}

var (
	groupRxMu sync.Mutex
	groupRxs  = map[string]*groupRx{}
)

// startGMC mounts the client from the -" + cfg.Prefix + "-gms-* / -" + cfg.Prefix + "-kms-* flags.
// StartGMC mounts the group management client from Config.GMC / KMS;
// without a GMS server group keying is explicitly not deployed.
func StartGMC(ctx context.Context, logger *log.Logger) error {
	if cfg.GMC.Server == "" {
		logger.Printf("mcvideo gmc: group keying NOT deployed (-" + cfg.Prefix + "-gms-server empty): pushed video is accepted as clear RTP (GAP-RUN-001 CCTV open in this deployment)")
		return nil
	}
	if cfg.GMC.PSI == "" || cfg.GMC.URI == "" || cfg.GMC.XCAPRoot == "" || cfg.GMC.Port <= 0 || cfg.GMC.Group == "" || cfg.GMC.Expires <= 0 || cfg.GMC.ClockSkew <= 0 {
		return errors.New("mcvideo gmc: -" + cfg.Prefix + "-gms-psi, -" + cfg.Prefix + "-gms-uri, -" + cfg.Prefix + "-gms-xcap-root, -" + cfg.Prefix + "-gmc-port, -" + cfg.Prefix + "-gms-group, -" + cfg.Prefix + "-gms-expires and -" + cfg.Prefix + "-gms-clock-skew are required with -" + cfg.Prefix + "-gms-server")
	}
	if cfg.KMS.MCID == "" || cfg.KMS.Base == "" || cfg.KMS.URI == "" || cfg.KMS.TrKFile == "" {
		return errors.New("mcvideo gmc: -" + cfg.Prefix + "-mc-id, -" + cfg.Prefix + "-kms-base, -" + cfg.Prefix + "-kms-uri and -" + cfg.Prefix + "-kms-transport-key-file are required with -" + cfg.Prefix + "-gms-server")
	}
	gmc, err := mcxsip.StartGMC(ctx, mcxsip.GMCOptions{
		LocalIP: cfg.LocalIP, Port: cfg.GMC.Port, Server: cfg.GMC.Server,
		Config: mcgms.ClientConfig{UserID: cfg.KMS.MCID, PSI: cfg.GMC.PSI, XCAPRoot: cfg.GMC.XCAPRoot, GMSURI: cfg.GMC.URI, AccessToken: cfg.GMC.Token, Expires: cfg.GMC.Expires},
		KMS:    mcxsip.KMSOptions{Base: cfg.KMS.Base, URI: cfg.KMS.URI, TransportKeyFile: cfg.KMS.TrKFile, ServerCAFile: cfg.KMS.CAFile, Timeout: cfg.KMS.Timeout, ClockSkew: cfg.GMC.ClockSkew},
		Groups: []string{cfg.GMC.Group}, Log: logger.Printf})
	if err != nil {
		return err
	}
	gmcRef = gmc
	return nil
}

// unprotectGroup authenticates and decrypts one pushed SRTP packet
// under the CCTV group GMK (TS 33.180 7.5.2 step 1): the trailing
// 8-octet MKI GMK-ID || GUK-ID selects (and on first sight derives,
// 7.4.2, CS-ID 5) the transmitter's context. It returns the clear RTP
// packet and the MKI as hex.
func unprotectGroup(packet []byte) ([]byte, string, error) {
	const rtpHeader, gcmTag = 12, 16
	if len(packet) < rtpHeader+gcmTag+mikey.GroupMKILen {
		return nil, "", errors.New("packet too short for group SRTP (AEAD tag + GMK-ID || GUK-ID); clear RTP is not accepted under group keying")
	}
	mki := packet[len(packet)-mikey.GroupMKILen:]
	if mikey.Purpose(mki[0]>>4) != mikey.PurposeGMK {
		return nil, hex.EncodeToString(mki), errors.New("MKI purpose tag is not GMK (TS 33.180 Annex G)")
	}
	key := hex.EncodeToString(mki)
	groupRxMu.Lock()
	g, ok := groupRxs[key]
	if !ok {
		rxCtx, err := gmcRef.Receive(cfg.GMC.Group, 5, mki)
		if err != nil {
			groupRxMu.Unlock()
			return nil, key, err
		}
		rx, err := srtp.NewGCM(rxCtx.MasterKey, rxCtx.MasterSalt, rxCtx.MKI)
		if err != nil {
			groupRxMu.Unlock()
			return nil, key, err
		}
		g = &groupRx{rx: rx}
		groupRxs[key] = g
	}
	groupRxMu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	seq := uint16(packet[2])<<8 | uint16(packet[3])
	roc := g.index.Estimate(seq)
	plain, err := g.rx.Unprotect(packet, roc)
	if err != nil {
		return nil, key, err
	}
	g.index.Commit(seq, roc)
	return plain, key, nil
}

// GMCSnapshot is the status view of the client.
func GMCSnapshot() map[string]any {
	if gmcRef == nil {
		return map[string]any{"deployed": false}
	}
	s := gmcRef.Snapshot()
	s["deployed"] = true
	s["group"] = cfg.GMC.Group
	groupRxMu.Lock()
	var mkis []string
	for k := range groupRxs {
		mkis = append(mkis, k)
	}
	groupRxMu.Unlock()
	s["transmitters"] = mkis
	return s
}
