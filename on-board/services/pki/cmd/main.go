// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// pki — On-board PKI client (UIC FRMCS FIS Fig 2; TOBA FRS §15;
// SRS §15; FFFIS §6.3.2 mutual certificate authentication on OB_APP).
//
// The client owns its key pair: it generates an ECDSA P-256 key
// (TS 33.310 §6.1.1) in `-pki-key-dir`, builds a PKCS#10 certification
// request (RFC 2986) and enrols it with the trackside PKI over HTTP,
// authenticated by this identity's enrolment secret (TS 33.180 §6.1.1
// pre-shared key authentication). The issued certificate is accepted
// only after it verifies against the fetched CA certificate. The
// private key never leaves the device.
//
// Endpoints on `-status-addr`: POST /fetch-ca, POST /enroll
// {common_name?, ttl_seconds?, profile?}, GET /ca (CA PEM),
// GET /current ({common_name, cert_pem}).
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

var (
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/enroll/current/ca address. Empty = disabled.")

	pkiEndpoint = flag.String("pki-endpoint", "",
		"Pre-resolved base URL of the trackside PKI (skips the tunnel flow)")
	pkiPeer = flag.String("pki-peer", "",
		"PKI functional-alias URI — if set, opens an OB_APP session and derives the endpoint from destApplicationIPAddress")
	pkiCategory = flag.String("pki-category", "ext.pki",
		"CommunicationCategory for the PKI tunnel session")
	pkiPort       = flag.Int("pki-port", 443, "HTTPS port on the trackside PKI")
	pkiLocalAppIP = flag.String("pki-local-ip", "127.0.0.1",
		"Local application IPv4 address for the OB_APP session (FFFIS §9.12.1)")
	pkiServerCA = flag.String("pki-server-ca", "",
		"PEM CA bundle that signs the trackside PKI's HTTPS certificate (empty = system roots)")

	keyDir = flag.String("pki-key-dir", "",
		"Directory holding this device's private key and current certificate (required)")
	enrolSecretFile = flag.String("pki-enrol-secret-file", "",
		"File holding this identity's enrolment secret (TS 33.180 §6.1.1; required)")
	defaultCN = flag.String("pki-default-cn", "",
		"Default common name for /enroll (empty = must be supplied per request)")
	defaultTTL = flag.Duration("pki-default-ttl", 0,
		"Default certificate validity for /enroll (required unless every request supplies ttl_seconds)")
	defaultProfile = flag.String("pki-profile", "client",
		"Certificate profile: client (an on-board application is the TLS client of OB_APP, FFFIS §6.3.2), server, or client+server")

	pkiAutoFetchCA = flag.Bool("pki-auto-fetch-ca", true,
		"Fetch the CA certificate as soon as the endpoint is known")
	pkiAutoEnrollCN = flag.String("pki-auto-enroll-cn", "",
		"If set, enrol this CN automatically after the CA is fetched")
)

type pkiCache struct {
	mu              sync.RWMutex
	caPEM           []byte
	caCert          *x509.Certificate
	current         []byte // leaf PEM
	currentCN       string
	fetched         time.Time
	enrolled        time.Time
	resolvedEndpt   string
	tunnelSessionID obapp.SessionId
	lastErr         string
	secret          string
	http            *http.Client
}

func (c *pkiCache) endpoint() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.resolvedEndpt != "" {
		return c.resolvedEndpt
	}
	return *pkiEndpoint
}

func (c *pkiCache) Stats() map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	endpoint := *pkiEndpoint
	if c.resolvedEndpt != "" {
		endpoint = c.resolvedEndpt
	}
	return map[string]any{
		"pki_client": map[string]any{
			"endpoint":          endpoint,
			"tunnel_session_id": c.tunnelSessionID,
			"have_ca":           len(c.caPEM) > 0,
			"fetched_time":      c.fetched.UTC().Format(time.RFC3339Nano),
			"current_cn":        c.currentCN,
			"enrolled_time":     c.enrolled.UTC().Format(time.RFC3339Nano),
			"key_dir":           *keyDir,
			"last_error":        c.lastErr,
		},
	}
}

func main() {
	cache := &pkiCache{}
	frmcsapp.App{
		Name:            "pki",
		Description:     "On-board PKI client (UIC FRMCS FIS Fig 2; TOBA FRS §15; SRS §15; FFFIS §6.3.2)",
		AppCategory:     "ext.pki",
		DefaultStaticID: "pki-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			if *keyDir == "" || *enrolSecretFile == "" {
				return errors.New("pki: -pki-key-dir and -pki-enrol-secret-file are required")
			}
			if err := os.MkdirAll(*keyDir, 0o700); err != nil {
				return fmt.Errorf("pki: key directory: %w", err)
			}
			secret, err := os.ReadFile(*enrolSecretFile)
			if err != nil {
				return fmt.Errorf("pki: enrolment secret: %w", err)
			}
			cache.secret = strings.TrimSpace(string(secret))
			if len(cache.secret) < 16 {
				return errors.New("pki: enrolment secret must be at least 16 characters")
			}
			if cache.http, err = httpClient(*pkiServerCA); err != nil {
				return err
			}
			if *pkiPeer != "" {
				out, err := rt.Client.OpenSession(ctx, rt.Session.DynamicId, obapp.OBSessionOpenData{
					LocalAppIPAddress:     obapp.V4From(obapp.Ipv4Address(*pkiLocalAppIP)),
					CommunicationCategory: obapp.CommunicationCategory(*pkiCategory),
					Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(*pkiPeer)},
				})
				if err != nil {
					return fmt.Errorf("open pki tunnel: %w", err)
				}
				rt.TrackOutgoing(out.SessionId, obapp.RemoteId(*pkiPeer), obapp.CommunicationCategory(*pkiCategory))
				cache.mu.Lock()
				cache.tunnelSessionID = out.SessionId
				cache.mu.Unlock()
				rt.Log.Printf("pki: tunnel session sid=%s to=%s (awaiting Success)", out.SessionId, *pkiPeer)
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "pki",
				Extra:   cache.Stats,
				Routes: map[string]http.Handler{
					"/fetch-ca": fetchCAHandler(cache),
					"/enroll":   enrollHandler(cache),
					"/ca":       caHandler(cache),
					"/current":  currentHandler(cache),
				},
			}.Start(ctx, rt)
		},
		OnOpenSessionFinalAnswer: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
			cache.onAnswer(ctx, rt, ev)
		},
	}.Main()
}

func (c *pkiCache) onAnswer(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
	if ev.Success == nil {
		return
	}
	c.mu.RLock()
	matches := c.tunnelSessionID == ev.Success.SessionId
	c.mu.RUnlock()
	if !matches {
		return
	}
	ip := extractIP(ev.Success.DestApplicationIPAddress)
	if ip == nil {
		rt.Log.Printf("pki: no destApplicationIPAddress for tunnel — cannot derive endpoint")
		return
	}
	resolved := fmt.Sprintf("https://%s:%d", ip, *pkiPort)
	c.mu.Lock()
	c.resolvedEndpt = resolved
	c.mu.Unlock()
	rt.Log.Printf("pki: tunnel ready — endpoint=%s", resolved)
	if *pkiAutoFetchCA {
		go func() {
			if err := c.fetchCA(ctx, resolved); err != nil {
				rt.Log.Printf("pki: auto-fetch-ca failed: %v", err)
				return
			}
			rt.Log.Printf("pki: CA fetched")
			if *pkiAutoEnrollCN != "" {
				if *defaultTTL <= 0 {
					rt.Log.Printf("pki: auto-enroll needs -pki-default-ttl")
					return
				}
				if err := c.enrol(ctx, resolved, *pkiAutoEnrollCN, *defaultProfile, *defaultTTL); err != nil {
					rt.Log.Printf("pki: auto-enroll failed: %v", err)
					return
				}
				rt.Log.Printf("pki: auto-enrolled cn=%s", *pkiAutoEnrollCN)
			}
		}()
	}
}

// fetchCA retrieves and parses the CA certificate.
func (c *pkiCache) fetchCA(ctx context.Context, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/ca.pem", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return c.fail(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return c.fail(fmt.Errorf("fetch CA: HTTP %d", resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return c.fail(err)
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return c.fail(errors.New("fetch CA: response is not a PEM certificate"))
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return c.fail(fmt.Errorf("fetch CA: %w", err))
	}
	if !cert.IsCA {
		return c.fail(errors.New("fetch CA: certificate is not a CA (basicConstraints)"))
	}
	c.mu.Lock()
	c.caPEM, c.caCert, c.fetched, c.lastErr = raw, cert, time.Now(), ""
	c.mu.Unlock()
	return nil
}

// enrol generates (or reuses) the device key, submits a PKCS#10
// request for cn and installs the certificate once it verifies
// against the fetched CA.
func (c *pkiCache) enrol(ctx context.Context, base, cn, profile string, ttl time.Duration) error {
	c.mu.RLock()
	caCert := c.caCert
	c.mu.RUnlock()
	if caCert == nil {
		return c.fail(errors.New("enrol: CA certificate not fetched"))
	}
	key, err := loadOrCreateKey(filepath.Join(*keyDir, "key.pem"))
	if err != nil {
		return c.fail(err)
	}
	tmpl := &x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}}
	if profile == "server" || profile == "client+server" {
		tmpl.DNSNames = []string{cn}
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		return c.fail(fmt.Errorf("enrol: certification request: %w", err))
	}
	body := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})
	url := fmt.Sprintf("%s/enroll?profile=%s&validity=%s", base, profile, ttl.String())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-pem-file")
	req.Header.Set("Authorization", "Bearer "+c.secret)
	resp, err := c.http.Do(req)
	if err != nil {
		return c.fail(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusCreated {
		return c.fail(fmt.Errorf("enrol: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))))
	}
	leafBlock, _ := pem.Decode(raw)
	if leafBlock == nil || leafBlock.Type != "CERTIFICATE" {
		return c.fail(errors.New("enrol: response carries no certificate"))
	}
	leaf, err := x509.ParseCertificate(leafBlock.Bytes)
	if err != nil {
		return c.fail(fmt.Errorf("enrol: %w", err))
	}
	if !key.PublicKey.Equal(leaf.PublicKey) {
		return c.fail(errors.New("enrol: issued certificate is not for this device's key"))
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
		return c.fail(fmt.Errorf("enrol: issued certificate does not chain to the fetched CA: %w", err))
	}
	leafPEM := pem.EncodeToMemory(leafBlock)
	if err := os.WriteFile(filepath.Join(*keyDir, "cert.pem"), leafPEM, 0o600); err != nil {
		return c.fail(err)
	}
	c.mu.Lock()
	c.current, c.currentCN, c.enrolled, c.lastErr = leafPEM, cn, time.Now(), ""
	c.mu.Unlock()
	return nil
}

func (c *pkiCache) fail(err error) error {
	c.mu.Lock()
	c.lastErr = err.Error()
	c.mu.Unlock()
	return err
}

// loadOrCreateKey returns the device's ECDSA P-256 key (TS 33.310
// §6.1.1), creating it with mode 0600 when absent.
func loadOrCreateKey(path string) (*ecdsa.PrivateKey, error) {
	if b, err := os.ReadFile(path); err == nil {
		block, _ := pem.Decode(b)
		if block == nil || block.Type != "EC PRIVATE KEY" {
			return nil, fmt.Errorf("pki: %s holds no EC private key", path)
		}
		return x509.ParseECPrivateKey(block.Bytes)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func httpClient(caFile string) (*http.Client, error) {
	tr := &http.Transport{}
	if caFile != "" {
		pemBytes, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("pki: server CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemBytes) {
			return nil, fmt.Errorf("pki: server CA %s holds no certificate", caFile)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: tr, Timeout: 15 * time.Second}, nil
}

func fetchCAHandler(cache *pkiCache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		endpoint := cache.endpoint()
		if endpoint == "" {
			http.Error(w, "no endpoint (set -pki-endpoint or -pki-peer)", http.StatusPreconditionFailed)
			return
		}
		if err := cache.fetchCA(r.Context(), endpoint); err != nil {
			http.Error(w, fmt.Sprintf("fetch CA: %v", err), http.StatusBadGateway)
			return
		}
		cache.mu.RLock()
		n := len(cache.caPEM)
		cache.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"bytes": n})
	})
}

func enrollHandler(cache *pkiCache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		endpoint := cache.endpoint()
		if endpoint == "" {
			http.Error(w, "no endpoint (set -pki-endpoint or -pki-peer)", http.StatusPreconditionFailed)
			return
		}
		var body struct {
			CommonName string `json:"common_name,omitempty"`
			TTLSeconds int    `json:"ttl_seconds,omitempty"`
			Profile    string `json:"profile,omitempty"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		cn := body.CommonName
		if cn == "" {
			cn = *defaultCN
		}
		if cn == "" {
			http.Error(w, "common_name required", http.StatusBadRequest)
			return
		}
		ttl := time.Duration(body.TTLSeconds) * time.Second
		if ttl <= 0 {
			ttl = *defaultTTL
		}
		if ttl <= 0 {
			http.Error(w, "ttl_seconds required (no -pki-default-ttl configured)", http.StatusBadRequest)
			return
		}
		profile := body.Profile
		if profile == "" {
			profile = *defaultProfile
		}
		if err := cache.enrol(r.Context(), endpoint, cn, profile, ttl); err != nil {
			http.Error(w, fmt.Sprintf("enroll: %v", err), http.StatusBadGateway)
			return
		}
		cache.mu.RLock()
		leaf := cache.current
		cache.mu.RUnlock()
		w.Header().Set("Content-Type", "application/x-pem-file")
		_, _ = w.Write(leaf)
	})
}

func caHandler(cache *pkiCache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.mu.RLock()
		defer cache.mu.RUnlock()
		if len(cache.caPEM) == 0 {
			http.Error(w, "CA not fetched", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		_, _ = w.Write(cache.caPEM)
	})
}

func currentHandler(cache *pkiCache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cache.mu.RLock()
		defer cache.mu.RUnlock()
		if len(cache.current) == 0 {
			http.Error(w, "no current cert — call /enroll first", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"common_name": cache.currentCN, "cert_pem": string(cache.current)})
	})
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
