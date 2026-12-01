// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// kms — On-board KMS client.
//
// Specs: UIC FRMCS FIS Fig 2 (on-board KMS box); TOBA FRS §15 / §11.27
// places the KMS client on the on-board side. 3GPP TS 33.180 Annex D
// defines the KMS provisioning XML protocol; §5 covers the Initial
// Key Download + KMS Redirect Response flow.
//
// Bootstrap flow (when -kms-peer is set):
//
//  1. OnReady opens an OB_APP session to the configured KMS peer
//     with communicationCategory "ext.kms".
//  2. On openSessionFinalAnswerNotif Success, the
//     destApplicationIPAddress returned by the FRMCS is substituted
//     into the KMS HTTP endpoint — the on-board client no longer
//     needs a pre-resolved -kms-endpoint because it's derived from
//     the tunnel.
//  3. If -kms-auto-provision is true, an Initial Key Download is
//     triggered immediately; otherwise /provision is available for
//     manual triggering.
//
// Cached on success:
//   - KmsCertificate — root certificate with KPAK (D.3.2).
//   - KmsKeySet — per-user SSK / RSK / PVT key material (D.3.3).
//
// With -subset137-endpoint, the app also acts as the on-board KMAC
// entity for the separate UNISIG SUBSET-137 online ETCS key protocol.
package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"flag"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	kmsmsg "github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

var (
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/provision address. Empty = disabled.")

	userUri = flag.String("kms-user-uri", "sip:onboard-1@frmcs.example.com",
		"This UE's user URI (TS 33.180 D.2.2)")
	kmsUri = flag.String("kms-uri", "sip:kms.frmcs.example.com",
		"Target KMS server URI (TS 33.180 D.2.2)")

	// Pre-resolved endpoint (optional) OR tunnel-opened peer.
	kmsEndpoint = flag.String("kms-endpoint", "",
		"Pre-resolved HTTPS base URL of the KMS server (skips the auto-open flow)")
	kmsPeer = flag.String("kms-peer", "",
		"KMS functional-alias URI — if set, opens an OB_APP session and derives the endpoint from destApplicationIPAddress")
	kmsCategory = flag.String("kms-category", "ext.kms",
		"CommunicationCategory for the KMS tunnel session")
	kmsPort = flag.Int("kms-port", 443,
		"HTTPS port on the KMS server (appended to the tunnel-derived endpoint)")
	kmsTree = flag.String("kms-tree", "/keymanagement/identity/v1",
		"URI tree under the KMS HTTPS root (TS 33.180 D.2.1)")

	kmsLocalAppIP = flag.String("kms-local-ip", "127.0.0.1",
		"Local application IPv4 address for the OB_APP session (FFFIS §9.12.1)")
	kmsAutoProvision = flag.Bool("kms-auto-provision", true,
		"Automatically run provisionOnce as soon as the tunnel is up")
)

type kmsCache struct {
	mu              sync.RWMutex
	rootCert        []byte
	keySet          []byte
	provisioned     time.Time
	resolvedEndpt   string
	tunnelSessionID obapp.SessionId
	lastErr         string
}

func (k *kmsCache) Stats() map[string]any {
	k.mu.RLock()
	defer k.mu.RUnlock()
	endpoint := *kmsEndpoint
	if k.resolvedEndpt != "" {
		endpoint = k.resolvedEndpt
	}
	return map[string]any{
		"kms_client": map[string]any{
			"user_uri":          *userUri,
			"kms_uri":           *kmsUri,
			"endpoint":          endpoint,
			"tunnel_session_id": k.tunnelSessionID,
			"have_root_cert":    len(k.rootCert) > 0,
			"have_key_set":      len(k.keySet) > 0,
			"provisioned_time":  k.provisioned.UTC().Format(time.RFC3339Nano),
			"last_error":        k.lastErr,
		},
	}
}

func (k *kmsCache) endpoint() string {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if k.resolvedEndpt != "" {
		return k.resolvedEndpt
	}
	return *kmsEndpoint
}

func main() {
	cache := &kmsCache{}
	subsetState := newSubset137EntityState()
	frmcsapp.App{
		Name:            "kms",
		Description:     "On-board KMS client (3GPP TS 33.180 §5 + Annex D; TOBA FRS §15)",
		AppCategory:     "ext.kms",
		DefaultStaticID: "kms-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			if *kmsPeer != "" {
				out, err := rt.Client.OpenSession(ctx, rt.Session.DynamicId, obapp.OBSessionOpenData{
					LocalAppIPAddress:     obapp.V4From(obapp.Ipv4Address(*kmsLocalAppIP)),
					CommunicationCategory: obapp.CommunicationCategory(*kmsCategory),
					Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(*kmsPeer)},
				})
				if err != nil {
					return fmt.Errorf("open kms tunnel: %w", err)
				}
				rt.TrackOutgoing(out.SessionId, obapp.RemoteId(*kmsPeer), obapp.CommunicationCategory(*kmsCategory))
				cache.mu.Lock()
				cache.tunnelSessionID = out.SessionId
				cache.mu.Unlock()
				rt.Log.Printf("kms: tunnel session sid=%s to=%s (awaiting Success)", out.SessionId, *kmsPeer)
			}
			if err := startSubset137Entity(ctx, rt.Log, subsetState); err != nil {
				return err
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "kms",
				Extra: func() map[string]any {
					stats := cache.Stats()
					stats["subset137"] = subsetState.snapshot()
					return stats
				},
				Routes: map[string]http.Handler{
					"/provision": provisionHandler(cache),
					"/keyset":    keysetHandler(cache),
					"/rootcert":  rootCertHandler(cache),
				},
			}.Start(ctx, rt)
		},
		OnOpenSessionFinalAnswer: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
			cache.onAnswer(ctx, rt, ev)
		},
	}.Main()
}

func (k *kmsCache) onAnswer(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
	if ev.Success == nil {
		return
	}
	k.mu.RLock()
	matches := k.tunnelSessionID == ev.Success.SessionId
	k.mu.RUnlock()
	if !matches {
		return
	}
	ip := extractIP(ev.Success.DestApplicationIPAddress)
	if ip == nil {
		rt.Log.Printf("kms: no destApplicationIPAddress for tunnel — cannot derive endpoint")
		return
	}
	resolved := fmt.Sprintf("https://%s:%d%s", ip, *kmsPort, *kmsTree)
	k.mu.Lock()
	k.resolvedEndpt = resolved
	k.mu.Unlock()
	rt.Log.Printf("kms: tunnel ready — endpoint=%s", resolved)
	if !*kmsAutoProvision {
		return
	}
	go func() {
		rootXML, keyXML, err := provisionOnce(ctx, resolved, *userUri, *kmsUri)
		k.mu.Lock()
		if err != nil {
			k.lastErr = err.Error()
			k.mu.Unlock()
			rt.Log.Printf("kms: auto-provision failed: %v", err)
			return
		}
		k.rootCert = rootXML
		k.keySet = keyXML
		k.provisioned = time.Now()
		k.lastErr = ""
		k.mu.Unlock()
		rt.Log.Printf("kms: auto-provisioned — cert=%dB keyset=%dB", len(rootXML), len(keyXML))
	}()
}

func provisionHandler(cache *kmsCache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		endpoint := cache.endpoint()
		if endpoint == "" {
			http.Error(w, "no endpoint (set -kms-endpoint or -kms-peer)", http.StatusPreconditionFailed)
			return
		}
		rootXML, keyXML, err := provisionOnce(r.Context(), endpoint, *userUri, *kmsUri)
		if err != nil {
			http.Error(w, fmt.Sprintf("provision: %v", err), http.StatusBadGateway)
			return
		}
		cache.mu.Lock()
		cache.rootCert = rootXML
		cache.keySet = keyXML
		cache.provisioned = time.Now()
		cache.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"provisioned":  true,
			"endpoint":     endpoint,
			"cert_bytes":   len(rootXML),
			"keyset_bytes": len(keyXML),
		})
	})
}

func keysetHandler(cache *kmsCache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.mu.RLock()
		defer cache.mu.RUnlock()
		if len(cache.keySet) == 0 {
			http.Error(w, "not provisioned", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write(cache.keySet)
	})
}

func rootCertHandler(cache *kmsCache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.mu.RLock()
		defer cache.mu.RUnlock()
		if len(cache.rootCert) == 0 {
			http.Error(w, "not provisioned", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write(cache.rootCert)
	})
}

// provisionOnce performs two POSTs against the KMS tree
// (TS 33.180 D.2.3 /init + D.2.4 /keyprov) and returns the KMS
// Certificate + KeySet XML bodies.
func provisionOnce(ctx context.Context, baseURL, user, kms string) (cert, keyset []byte, err error) {
	cert, err = provisionStep(ctx, baseURL+"/init", user, kms)
	if err != nil {
		return nil, nil, fmt.Errorf("init: %w", err)
	}
	keyset, err = provisionStep(ctx, baseURL+"/keyprov", user, kms)
	if err != nil {
		return nil, nil, fmt.Errorf("keyprov: %w", err)
	}
	return cert, keyset, nil
}

func provisionStep(ctx context.Context, url, user, kms string) ([]byte, error) {
	req := kmsmsg.NewKmsRequest(user, kms, url)
	body, err := xml.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Body = httpBody(body)
	httpReq.Header.Set("Content-Type", "application/xml")
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("kms %s: HTTP %d", url, resp.StatusCode)
	}
	return readAllLimited(resp.Body, 1<<20)
}

func extractIP(ip obapp.IpAddress) net.IP {
	if ip.V4 != nil {
		return net.ParseIP(string(*ip.V4))
	}
	if ip.V6 != nil {
		return net.ParseIP(string(*ip.V6))
	}
	return nil
}
