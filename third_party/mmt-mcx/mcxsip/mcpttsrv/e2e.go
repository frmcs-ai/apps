// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// e2e.go — end-to-end media security for private calls, terminating
// side (3GPP TS 33.180 clause 7.2.2; TS 24.379 §6.2.1 item 4).
//
// The server is keyed by its KMS as its own MC service ID. An INVITE's
// SDP offer must carry the initiator's MIKEY-SAKKE I_MESSAGE
// (a=key-mgmt:mikey, RFC 4567); the server authenticates it against the
// initiator's UID, decapsulates the PCK to its own UID, derives the
// SRTP contexts (clause 7.4.1: CS-ID 0 is the initiator's stream, 1 the
// VAS's) and thereafter accepts only SRTP whose MKI is the PCK-ID
// (clause 7.5). An offer without key management, or one whose
// I_MESSAGE fails, is refused with 488 Not Acceptable Here and a
// Warning header (RFC 4567 §4.1.2; TS 24.379 reason 136) — the call is
// never accepted in the clear.
package mcpttsrv

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/makemytechnology/mmt-mcx/mcxid"
	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/makemytechnology/mmt-mcx/sakke"
	"github.com/makemytechnology/mmt-mcx/sdp"
	"github.com/makemytechnology/mmt-mcx/srtp"
)

// e2eRef is the terminating-side key management; nil when the policy
// is explicitly off.
var e2eRef *e2eTerminator

// e2eTerminator holds the server's KMS material and the SRTP contexts of
// the calls it terminates.
type e2eTerminator struct {
	log      *log.Logger
	kms      mikey.KMSParams
	keys     *kmsmsg.UserKeys
	receiver *mikey.Receiver

	mu          sync.Mutex
	byMKI       map[string]*termKeys      // hex MKI (4 octets PCK-ID, 8 octets GMK-ID || GUK-ID) -> context
	byCall      map[string][]string       // Call-ID -> MKIs it owns
	groupCall   map[string]string         // Call-ID -> group ID (GMK-keyed calls)
	groupTXRTCP map[string]*srtp.SRTCPGCM // Call-ID -> this VAS's own SRTCP transmit context for that group call
	accepted    uint64                    // I_MESSAGEs accepted
	groupOK     uint64                    // group calls admitted under the GMK
	refused     uint64                    // I_MESSAGEs refused
	unkeyed     uint64                    // offers without key management
	srtpOK      uint64                    // packets authenticated
	srtpBad     uint64                    // packets failing authentication / unknown MKI
	clearDrop   uint64                    // packets too short to be SRTP under this policy
}

// termKeys is one terminated call's SRTP context pair (private call:
// the PCK-ID context; group call: one per transmitter GUK-ID).
type termKeys struct {
	callID    string
	initiator string
	group     string // "" for a private call
	keyID     mikey.KeyID
	rx, tx    *srtp.GCM
	// rxRTCP/txRTCP are the SRTCP AEAD contexts (TS 33.180 clause 7.6)
	// sharing rx/tx's crypto session — same master key, salt and MKI
	// (clause 7.4.1) — so floor control is never weaker than the media
	// it accompanies. tx-side context is set whenever tx is; rx-side
	// likewise for rx.
	rxRTCP, txRTCP *srtp.SRTCPGCM
	mu             sync.Mutex
	rxIndex        srtp.IndexTracker
	txIndex        srtp.IndexTracker
}

// newE2ETerminator provisions the server from its KMS according to the
// policy flags. It returns (nil, nil) only for the explicit "off"
// policy.
func newE2ETerminator(ctx context.Context, logger *log.Logger) (*e2eTerminator, error) {
	switch cfg.E2E.Policy {
	case "off":
		logger.Printf("mcptt e2e: security OFF by explicit configuration — offers need no key management and media is clear RTP")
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
	if cfg.E2E.ClockSkew <= 0 {
		return nil, errors.New("mcptt e2e: -" + cfg.Prefix + "-e2e-clock-skew must be positive (RFC 3830 §5.4)")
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
	replay, err := mikey.NewReplayCache(cfg.E2E.ClockSkew)
	if err != nil {
		return nil, err
	}
	t := &e2eTerminator{log: logger, kms: kms, keys: keys, byMKI: map[string]*termKeys{}, byCall: map[string][]string{}, groupCall: map[string]string{}, groupTXRTCP: map[string]*srtp.SRTCPGCM{}}
	t.receiver = &mikey.Receiver{
		URI: cfg.E2E.MCID, KMS: kms, RSK: keys.RSK, RSKPeriod: keys.KeyPeriodNo, KEM: kem,
		ResolveKMS: func(uri string) (mikey.KMSParams, error) {
			if uri != kms.URI {
				return mikey.KMSParams{}, fmt.Errorf("%q is not a KMS this server trusts (only %q)", uri, kms.URI)
			}
			return kms, nil
		},
		Now: time.Now, MaxClockSkew: cfg.E2E.ClockSkew, Replay: replay,
	}
	logger.Printf("mcptt e2e: provisioned %s by %s for key period %d (UID %s)", cfg.E2E.MCID, kms.URI, keys.KeyPeriodNo, mikey.UIDBase64(keys.UID))
	return t, nil
}

// e2eRefusal is a refusal the SIP layer turns into 488 + Warning.
type e2eRefusal struct {
	code   int    // TS 24.379 Table 4.4.2-1 reason code when one applies, else 0
	reason string // Warning text
}

func (e *e2eRefusal) Error() string {
	if e.code != 0 {
		return fmt.Sprintf("%d %s", e.code, e.reason)
	}
	return e.reason
}

// acceptOffer processes the key management of an INVITE's SDP offer
// for the call and installs the SRTP contexts. A call to a group this
// VAS holds a GMK for is keyed by that GMK (TS 33.180 7.3.1; the offer
// carries no I_MESSAGE, the transmitters' contexts are derived from the
// MKI of their media, 7.4.2); every other call is a private call keyed
// by the PCK of the offer's I_MESSAGE (7.2.2).
func (t *e2eTerminator) acceptOffer(ctx context.Context, callID, target, offerBody string) error {
	if isKeyedGroup(target) {
		return t.acceptGroupCall(callID, target)
	}
	session, err := sdp.Parse([]byte(offerBody))
	if err != nil {
		t.count(&t.unkeyed)
		return &e2eRefusal{reason: "SDP offer is not parseable"}
	}
	audio := -1
	for i, m := range session.Media {
		if m.Type == "audio" {
			audio = i
			break
		}
	}
	kms, err := sdp.FindKeyMgmt(session, audio)
	if err != nil {
		t.count(&t.unkeyed)
		return &e2eRefusal{reason: "a=key-mgmt attribute is malformed (RFC 4567 §3.1)"}
	}
	if len(kms) == 0 {
		t.count(&t.unkeyed)
		if gmcRef == nil && groups != nil && len(groups.Members(mcxid.MCServiceGroupID(target))) > 0 {
			// A group call carries no I_MESSAGE by design (TS 33.180
			// 7.3.1); without a GMS nothing can key it.
			return &e2eRefusal{reason: "end-to-end security is required: the offer carries no a=key-mgmt:mikey I_MESSAGE (TS 24.379 §6.2.1 item 4) and group keying is not deployed for the group call to " + target + " (no GMS, TS 33.180 7.3.1)"}
		}
		return &e2eRefusal{reason: "end-to-end security is required: the offer carries no a=key-mgmt:mikey I_MESSAGE (TS 24.379 §6.2.1 item 4)"}
	}
	var wire []byte
	for _, km := range kms {
		if km.Protocol == sdp.KMPIDMikey {
			if wire != nil {
				t.count(&t.refused)
				return &e2eRefusal{reason: "more than one mikey key-mgmt attribute applies to the audio stream"}
			}
			wire = km.Data
		}
	}
	if wire == nil {
		t.count(&t.refused)
		return &e2eRefusal{reason: "key-mgmt protocol not supported; only mikey is (RFC 4567 §4.1.1)"}
	}
	rcv, err := t.receiver.Receive(ctx, wire, mikey.PurposePCK)
	if err != nil {
		t.count(&t.refused)
		t.log.Printf("mcptt e2e: call %s: I_MESSAGE refused: %v", callID, err)
		return &e2eRefusal{code: 136, reason: "authentication of the MIKEY-SAKKE I_MESSAGE failed"}
	}
	// Initiator's stream: CS-ID 0; this server's stream: CS-ID 1 (Table E.1.3-1).
	rxCtx, err := mikey.DerivePrivate(rcv.Key, rcv.KeyID.Bytes(), rcv.RAND, 0)
	if err != nil {
		return err
	}
	txCtx, err := mikey.DerivePrivate(rcv.Key, rcv.KeyID.Bytes(), rcv.RAND, 1)
	if err != nil {
		return err
	}
	rx, err := srtp.NewGCM(rxCtx.MasterKey, rxCtx.MasterSalt, rxCtx.MKI)
	if err != nil {
		return err
	}
	tx, err := srtp.NewGCM(txCtx.MasterKey, txCtx.MasterSalt, txCtx.MKI)
	if err != nil {
		return err
	}
	// Floor control shares this same crypto session (TS 33.180 clause
	// 7.6): its SRTCP session keys are derived from the identical
	// master key/salt/MKI as the media above, just with RFC 3711
	// §4.3.2's SRTCP labels instead of the RTP ones.
	rxRTCP, err := srtp.NewSRTCPGCM(rxCtx.MasterKey, rxCtx.MasterSalt, rxCtx.MKI)
	if err != nil {
		return err
	}
	txRTCP, err := srtp.NewSRTCPGCM(txCtx.MasterKey, txCtx.MasterSalt, txCtx.MKI)
	if err != nil {
		return err
	}
	tk := &termKeys{callID: callID, initiator: rcv.Initiator, keyID: rcv.KeyID, rx: rx, tx: tx, rxRTCP: rxRTCP, txRTCP: txRTCP}
	mki := hex.EncodeToString(rcv.KeyID.Bytes())
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, dup := t.byMKI[mki]; dup {
		t.refused++
		return &e2eRefusal{reason: "PCK-ID collides with an active call"}
	}
	t.byMKI[mki] = tk
	t.byCall[callID] = []string{mki}
	t.accepted++
	t.log.Printf("mcptt e2e: call %s keyed by %s (PCK-ID/MKI %s, I_MESSAGE at %s)", callID, rcv.Initiator, mki, rcv.Timestamp.Format(time.RFC3339))
	return nil
}

// acceptGroupCall admits a call to a GMK-keyed group: this server
// transmits with its own GUK-ID (CS-ID 4) and derives each received
// transmitter's context from the MKI on first sight (unprotect).
func (t *e2eTerminator) acceptGroupCall(callID, group string) error {
	txCtx, gk, err := gmcRef.Transmit(group, 4)
	if err != nil {
		t.count(&t.unkeyed)
		return &e2eRefusal{reason: "group call to " + group + " cannot be keyed: " + err.Error() + " (TS 33.180 7.3.1)"}
	}
	if _, err := srtp.NewGCM(txCtx.MasterKey, txCtx.MasterSalt, txCtx.MKI); err != nil {
		return err
	}
	// Floor control on the group call shares this crypto session too
	// (TS 33.180 clause 7.6): derive this VAS's own SRTCP transmit
	// context from the same GMK-derived master material.
	txRTCP, err := srtp.NewSRTCPGCM(txCtx.MasterKey, txCtx.MasterSalt, txCtx.MKI)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.groupCall[callID] = group
	t.groupTXRTCP[callID] = txRTCP
	t.groupOK++
	t.log.Printf("mcptt e2e: group call %s to %s keyed by GMK %08x (this server transmits with MKI %x)", callID, group, uint32(gk.ID), txCtx.MKI)
	return nil
}

// groupContext derives and caches the receive context of a group
// transmitter from its MKI (TS 33.180 7.5.2 step 1). Caller holds t.mu.
func (t *e2eTerminator) groupContext(mki []byte) (*termKeys, error) {
	if gmcRef == nil {
		return nil, errors.New("group keying not deployed")
	}
	var lastErr error
	for callID, group := range t.groupCall {
		rxCtx, err := gmcRef.Receive(group, 4, mki)
		if err != nil {
			lastErr = err
			continue
		}
		rx, err := srtp.NewGCM(rxCtx.MasterKey, rxCtx.MasterSalt, rxCtx.MKI)
		if err != nil {
			return nil, err
		}
		// Floor control from this transmitter shares its media crypto
		// session (TS 33.180 clause 7.6).
		rxRTCP, err := srtp.NewSRTCPGCM(rxCtx.MasterKey, rxCtx.MasterSalt, rxCtx.MKI)
		if err != nil {
			return nil, err
		}
		id, _ := mikey.KeyIDFromBytes(mki[:mikey.KeyIDSize])
		tk := &termKeys{callID: callID, initiator: "group:" + group, group: group, keyID: id, rx: rx, rxRTCP: rxRTCP}
		key := hex.EncodeToString(mki)
		t.byMKI[key] = tk
		t.byCall[callID] = append(t.byCall[callID], key)
		return tk, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no active group call")
	}
	return nil, lastErr
}

// unprotect authenticates and decrypts an inbound SRTP packet,
// selecting the context by its MKI (TS 33.180 7.5.2 step 1): the MKI
// is the 4-octet PCK-ID (purpose tag 1, Annex G) for a private call or
// the 8-octet GMK-ID || GUK-ID (purpose tag 0) for group media, told
// apart by the purpose tag of the trailing four octets. It returns the
// clear RTP packet and the MKI as hex.
func (t *e2eTerminator) unprotect(packet []byte) ([]byte, string, error) {
	const rtpHeader, gcmTag = 12, 16
	if len(packet) < rtpHeader+gcmTag+mikey.KeyIDSize {
		t.count(&t.clearDrop)
		return nil, "", fmt.Errorf("packet of %d octets cannot be SRTP with a 16-octet AEAD tag and an MKI", len(packet))
	}
	mkiLen := mikey.KeyIDSize
	if mikey.Purpose(packet[len(packet)-mikey.KeyIDSize]>>4) == mikey.PurposeGMK {
		mkiLen = mikey.GroupMKILen
		if len(packet) < rtpHeader+gcmTag+mkiLen {
			t.count(&t.clearDrop)
			return nil, "", errors.New("packet too short for a group MKI")
		}
	}
	mki := packet[len(packet)-mkiLen:]
	key := hex.EncodeToString(mki)
	t.mu.Lock()
	tk, ok := t.byMKI[key]
	var err error
	if !ok && mkiLen == mikey.GroupMKILen {
		tk, err = t.groupContext(mki)
		ok = err == nil
	}
	t.mu.Unlock()
	if !ok {
		t.count(&t.srtpBad)
		if err != nil {
			return nil, key, fmt.Errorf("no security context for MKI %s: %v", key, err)
		}
		return nil, key, fmt.Errorf("no security context for MKI %s", key)
	}
	seq := binary.BigEndian.Uint16(packet[2:4])
	tk.mu.Lock()
	defer tk.mu.Unlock()
	roc := tk.rxIndex.Estimate(seq)
	plain, err := tk.rx.Unprotect(packet, roc)
	if err != nil {
		t.count(&t.srtpBad)
		return nil, key, err
	}
	tk.rxIndex.Commit(seq, roc)
	t.count(&t.srtpOK)
	return plain, key, nil
}

// contextByMKI resolves the termKeys for mki exactly as unprotect does
// for media (TS 33.180 7.5.2 step 1: an already-admitted private call
// is found in byMKI directly; a group transmitter seen for the first
// time is derived via groupContext).
func (t *e2eTerminator) contextByMKI(mki []byte) (*termKeys, error) {
	key := hex.EncodeToString(mki)
	t.mu.Lock()
	tk, ok := t.byMKI[key]
	var err error
	if !ok && len(mki) == mikey.GroupMKILen {
		tk, err = t.groupContext(mki)
		ok = err == nil
	}
	t.mu.Unlock()
	if !ok {
		if err != nil {
			return nil, fmt.Errorf("no security context for MKI %s: %w", key, err)
		}
		return nil, fmt.Errorf("no security context for MKI %s", key)
	}
	return tk, nil
}

// txFloorContext returns the SRTCP context this server transmits
// floor control with for callID (TS 33.180 clause 7.6): the private
// call's termKeys.txRTCP, or the group call's cached transmit
// context. It never returns a nil context silently — callers get an
// error instead, which mcpttsrv turns into a refusal to send.
func (t *e2eTerminator) txFloorContext(callID string) (*srtp.SRTCPGCM, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if group, isGroup := t.groupCall[callID]; isGroup {
		ctx := t.groupTXRTCP[callID]
		if ctx == nil {
			return nil, fmt.Errorf("no SRTCP transmit context cached for group call to %s", group)
		}
		return ctx, nil
	}
	for _, mki := range t.byCall[callID] {
		if tk := t.byMKI[mki]; tk != nil && tk.txRTCP != nil {
			return tk.txRTCP, nil
		}
	}
	return nil, fmt.Errorf("call %s carries no SRTCP transmit context", callID)
}

// rxFloorContext resolves the SRTCP context to authenticate an
// inbound, still-encrypted floor-control packet: the MKI trailing the
// packet (TS 33.180 7.5.2 step 1 — the same rule unprotect applies to
// media) selects the private call's fixed context or derives/caches a
// group transmitter's context on first sight.
func (t *e2eTerminator) rxFloorContext(wire []byte) (*srtp.SRTCPGCM, error) {
	const rtcpTrailer = 4 // E-bit + SRTCP index (RFC 3711 §3.4)
	if len(wire) < mikey.KeyIDSize+rtcpTrailer {
		return nil, errors.New("floor packet too short to carry an MKI")
	}
	mkiLen := mikey.KeyIDSize
	if mikey.Purpose(wire[len(wire)-mikey.KeyIDSize]>>4) == mikey.PurposeGMK {
		mkiLen = mikey.GroupMKILen
	}
	if len(wire) < mkiLen+rtcpTrailer {
		return nil, errors.New("floor packet too short for a group MKI")
	}
	tk, err := t.contextByMKI(wire[len(wire)-mkiLen:])
	if err != nil {
		return nil, err
	}
	if tk.rxRTCP == nil {
		return nil, fmt.Errorf("call %s carries no SRTCP receive context", tk.callID)
	}
	return tk.rxRTCP, nil
}

// release forgets a call's contexts.
func (t *e2eTerminator) release(callID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, mki := range t.byCall[callID] {
		delete(t.byMKI, mki)
	}
	delete(t.byCall, callID)
	delete(t.groupCall, callID)
	delete(t.groupTXRTCP, callID)
}

func (t *e2eTerminator) count(c *uint64) {
	t.mu.Lock()
	*c++
	t.mu.Unlock()
}

// Snapshot is the /status view.
func (t *e2eTerminator) Snapshot() map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	calls := make([]map[string]any, 0, len(t.byMKI))
	for mki, tk := range t.byMKI {
		calls = append(calls, map[string]any{"call_id": tk.callID, "initiator": tk.initiator, "mki": mki, "group": tk.group})
	}
	groupCalls := map[string]string{}
	for c, g := range t.groupCall {
		groupCalls[c] = g
	}
	return map[string]any{
		"policy": "required", "mc_id": cfg.E2E.MCID, "kms_uri": t.kms.URI, "key_period": t.keys.KeyPeriodNo,
		"uid": mikey.UIDBase64(t.keys.UID), "imessages_accepted": t.accepted, "imessages_refused": t.refused,
		"offers_unkeyed": t.unkeyed, "srtp_authenticated": t.srtpOK, "srtp_rejected": t.srtpBad, "clear_dropped": t.clearDrop,
		"keyed_calls": calls, "group_calls_keyed": t.groupOK, "group_calls": groupCalls, "gmc": gmcSnapshot(),
	}
}

// loadTransportKey reads the 32-octet TrK (TS 33.180 D.3.4.1).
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

// mkiHex renders an MKI for records.
func mkiHex(mki string) string { return mki }
