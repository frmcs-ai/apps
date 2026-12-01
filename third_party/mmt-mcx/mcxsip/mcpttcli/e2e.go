// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// e2e.go — end-to-end media security for private calls, initiator
// (MC client) side (3GPP TS 33.180 clause 7.2.2; TS 24.379 §6.2.1 item 4).
//
// Before a call the client is provisioned by its KMS (TS 33.180 D.2:
// KMS Initialize + KeyProvision, keys unwrapped under the TrK). For
// each call it generates a PCK and PCK-ID, encapsulates the PCK to the
// terminating user's UID in a MIKEY-SAKKE I_MESSAGE signed as its own
// UID (RFC 6509), carries the I_MESSAGE in the SDP offer as
// a=key-mgmt:mikey (RFC 4567), and derives the SRTP master key and
// salt for both directions (clause 7.4.1, CS-ID 0 for the stream it
// sends, 1 for the stream it receives; Table E.1.3-1). Media is then
// protected with AEAD_AES_128_GCM and the PCK-ID as MKI (clause 7.5).
//
// Policy is explicit: "required" (the default) refuses to place a
// call without key material and never sends clear RTP; "off" is the
// only other value and must be named on the command line.
package mcpttcli

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/makemytechnology/mmt-mcx/sakke"
	"github.com/makemytechnology/mmt-mcx/srtp"
)

// E2EKeying is the initiator's key-management state.
type E2EKeying struct {
	log    *log.Logger
	kms    mikey.KMSParams
	keys   *kmsmsg.UserKeys
	sender *mikey.Sender

	mu    sync.Mutex
	calls map[string]*CallKeys // Call-ID → SRTP contexts
	built int
}

// CallKeys is the SRTP context pair of one private call, or the group
// contexts of one group call: the transmit context under this user's
// GUK-ID and one receive context per transmitter, derived from the MKI
// of its media on first sight (TS 33.180 7.4.2, 7.5.2 step 1).
type CallKeys struct {
	material mikey.KeyMaterial
	group    string // "" for a private call
	gmkID    mikey.KeyID
	txMKI    []byte
	tx, rx   *srtp.GCM
	txIndex  srtp.IndexTracker
	rxIndex  srtp.IndexTracker
	rxGroup  map[string]*groupRx // hex MKI -> transmitter context (group calls)
	mu       sync.Mutex
}

// groupRx is one group transmitter's receive context.
type groupRx struct {
	rx    *srtp.GCM
	index srtp.IndexTracker
}

// NewE2EKeying provisions the client from its KMS according to the
// policy flags. It returns (nil, nil) only for the explicit "off"
// policy.
func NewE2EKeying(ctx context.Context, logger *log.Logger) (*E2EKeying, error) {
	switch cfg.E2E.Policy {
	case "off":
		logger.Printf("mcptt e2e: security OFF by explicit configuration — private calls carry no key management and media is clear RTP")
		return nil, nil
	case "required":
	default:
		return nil, fmt.Errorf("mcptt e2e: -"+cfg.Prefix+"-e2e-security must be required or off, got %q", cfg.E2E.Policy)
	}
	for name, v := range map[string]string{"-" + cfg.Prefix + "-mc-id": cfg.E2E.MCID, "-" + cfg.Prefix + "-kms-base": cfg.E2E.KMSBase, "-" + cfg.Prefix + "-kms-uri": cfg.E2E.KMSURI, "-" + cfg.Prefix + "-kms-transport-key-file": cfg.E2E.TrKFile} {
		if v == "" {
			return nil, fmt.Errorf("mcptt e2e: %s is required when end-to-end security is required", name)
		}
	}
	trk, err := loadTransportKey(cfg.E2E.TrKFile)
	if err != nil {
		return nil, err
	}
	httpClient, err := kmsHTTPClient(cfg.E2E.KMSCAFile, cfg.E2E.KMSTimeout)
	if err != nil {
		return nil, err
	}
	client := &kmsmsg.Client{Base: cfg.E2E.KMSBase, HTTP: httpClient, UserURI: cfg.E2E.MCID, KMSURI: cfg.E2E.KMSURI, MaxBody: 1 << 20}
	kms, keys, err := mikey.Provision(ctx, client, trk, time.Now())
	if err != nil {
		return nil, fmt.Errorf("mcptt e2e: KMS provisioning: %w", err)
	}
	kem := sakke.NewNativeKEM()
	if _, err := kem.Health(ctx); err != nil {
		return nil, fmt.Errorf("mcptt e2e: SAKKE self-test: %w", err)
	}
	e := &E2EKeying{
		log: logger, kms: kms, keys: keys, calls: map[string]*CallKeys{},
		sender: &mikey.Sender{URI: cfg.E2E.MCID, KMS: kms, Signer: keys.Signer(), KEM: kem, RNG: rand.Reader, Now: time.Now},
	}
	logger.Printf("mcptt e2e: provisioned %s by %s for key period %d (UID %s)", cfg.E2E.MCID, kms.URI, keys.KeyPeriodNo, mikey.UIDBase64(keys.UID))
	return e, nil
}

// offer builds the I_MESSAGE for a private call to callee (the
// terminating user's MC service ID) and returns it with the key
// material the caller binds to the Call-ID once the INVITE exists.
func (e *E2EKeying) Offer(ctx context.Context, callee string) ([]byte, mikey.KeyMaterial, error) {
	wire, _, km, err := e.sender.Build(ctx, callee, e.kms, mikey.PurposePCK, false)
	if err != nil {
		return nil, km, fmt.Errorf("mcptt e2e: I_MESSAGE for %s: %w", callee, err)
	}
	e.mu.Lock()
	e.built++
	e.mu.Unlock()
	return wire, km, nil
}

// bind derives the SRTP contexts of a call (TS 33.180 7.4.1: PCK as
// TGK, PCK-ID as CSB ID, the transmitted RAND; CS-ID 0 = initiator's
// stream, 1 = receiver's stream) and records them under its Call-ID.
func (e *E2EKeying) Bind(callID string, km mikey.KeyMaterial) error {
	txCtx, err := mikey.DerivePrivate(km.Key, km.KeyID.Bytes(), km.RAND, 0)
	if err != nil {
		return err
	}
	rxCtx, err := mikey.DerivePrivate(km.Key, km.KeyID.Bytes(), km.RAND, 1)
	if err != nil {
		return err
	}
	tx, err := srtp.NewGCM(txCtx.MasterKey, txCtx.MasterSalt, txCtx.MKI)
	if err != nil {
		return err
	}
	rx, err := srtp.NewGCM(rxCtx.MasterKey, rxCtx.MasterSalt, rxCtx.MKI)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls[callID] = &CallKeys{material: km, tx: tx, rx: rx}
	return nil
}

// bindGroup keys a group call with the group's GMK (TS 33.180 7.3.1):
// this client transmits under its own GUK-ID with CS-ID 4 and the MKI
// GMK-ID || GUK-ID (7.4.2); reception is keyed per transmitter from
// the MKI (unprotect).
func (e *E2EKeying) BindGroup(callID, group string) error {
	if gmcRef == nil {
		return errors.New("group keying not deployed (no GMS)")
	}
	txCtx, gk, err := gmcRef.Transmit(group, 4)
	if err != nil {
		return err
	}
	tx, err := srtp.NewGCM(txCtx.MasterKey, txCtx.MasterSalt, txCtx.MKI)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls[callID] = &CallKeys{group: group, gmkID: gk.ID, txMKI: txCtx.MKI, tx: tx, rxGroup: map[string]*groupRx{}}
	return nil
}

// contexts returns the SRTP contexts of a call.
func (e *E2EKeying) Contexts(callID string) (*CallKeys, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ck, ok := e.calls[callID]
	return ck, ok
}

// release forgets a call's key material.
func (e *E2EKeying) Release(callID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ck, ok := e.calls[callID]; ok {
		for i := range ck.material.Key {
			ck.material.Key[i] = 0
		}
		delete(e.calls, callID)
	}
}

// protect applies SRTP to an outgoing RTP packet of the call.
func (ck *CallKeys) protect(rtp []byte, seq uint16) ([]byte, error) {
	ck.mu.Lock()
	defer ck.mu.Unlock()
	roc := ck.txIndex.Advance(seq)
	return ck.tx.Protect(rtp, roc)
}

// unprotect authenticates and decrypts an incoming SRTP packet of the
// call, advancing the ROC estimate only after authentication
// (RFC 3711 §3.3.1). For a group call the transmitter's context is
// selected, and derived on first sight, from the 8-octet MKI
// GMK-ID || GUK-ID (TS 33.180 7.5.2 step 1).
func (ck *CallKeys) unprotect(packet []byte, seq uint16) ([]byte, error) {
	ck.mu.Lock()
	defer ck.mu.Unlock()
	if ck.group == "" {
		roc := ck.rxIndex.Estimate(seq)
		plain, err := ck.rx.Unprotect(packet, roc)
		if err != nil {
			return nil, err
		}
		ck.rxIndex.Commit(seq, roc)
		return plain, nil
	}
	if len(packet) < 12+16+mikey.GroupMKILen {
		return nil, errors.New("packet too short for group SRTP (AEAD tag + GMK-ID || GUK-ID)")
	}
	mki := packet[len(packet)-mikey.GroupMKILen:]
	key := hex.EncodeToString(mki)
	g, ok := ck.rxGroup[key]
	if !ok {
		if gmcRef == nil {
			return nil, errors.New("group keying not deployed")
		}
		rxCtx, err := gmcRef.Receive(ck.group, 4, mki)
		if err != nil {
			return nil, err
		}
		rx, err := srtp.NewGCM(rxCtx.MasterKey, rxCtx.MasterSalt, rxCtx.MKI)
		if err != nil {
			return nil, err
		}
		g = &groupRx{rx: rx}
		ck.rxGroup[key] = g
	}
	roc := g.index.Estimate(seq)
	plain, err := g.rx.Unprotect(packet, roc)
	if err != nil {
		return nil, err
	}
	g.index.Commit(seq, roc)
	return plain, nil
}

// Stats is the /status view.
func (e *E2EKeying) Stats() map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	calls := make([]map[string]any, 0, len(e.calls))
	for id, ck := range e.calls {
		if ck.group != "" {
			calls = append(calls, map[string]any{"call_id": id, "group": ck.group, "gmk_id": fmt.Sprintf("%08x", uint32(ck.gmkID)), "mki": hex.EncodeToString(ck.txMKI), "purpose": "GMK", "transmitters": len(ck.rxGroup)})
			continue
		}
		calls = append(calls, map[string]any{"call_id": id, "mki": hex.EncodeToString(ck.material.KeyID.Bytes()), "purpose": ck.material.KeyID.Purpose().String()})
	}
	return map[string]any{"e2e": map[string]any{
		"policy": "required", "mc_id": cfg.E2E.MCID, "kms_uri": e.kms.URI, "key_period": e.keys.KeyPeriodNo,
		"uid": mikey.UIDBase64(e.keys.UID), "imessages_built": e.built, "keyed_calls": calls, "gmc": GMCSnapshot(),
	}}
}

// loadTransportKey reads the 32-octet TrK (TS 33.180 D.3.4.1) from a
// file that must not be world- or group-readable.
func loadTransportKey(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("transport key file: %w", err)
	}
	if len(b) != 32 {
		return nil, fmt.Errorf("transport key file %s holds %d octets, the TrK is 32 (TS 33.180 D.3.4.1)", path, len(b))
	}
	return b, nil
}

// kmsHTTPClient builds the HTTPS client for the KMS interface.
func kmsHTTPClient(caFile string, timeout time.Duration) (*http.Client, error) {
	if timeout <= 0 {
		return nil, errors.New("KMS timeout must be positive")
	}
	tr := &http.Transport{}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("KMS server CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("KMS server CA %s holds no certificate", caFile)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: tr, Timeout: timeout}, nil
}
