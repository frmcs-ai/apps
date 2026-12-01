// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Minimal oneM2M HTTP client targeting mmt-m2m. Implements just what
// the bridge needs: AE registration (ty=2), Container discovery
// (FilterCriteria type=3), Container GET (for labels), Subscription
// create (ty=23). Headers per ETSI TS-0009 §6.4 (X-M2M-Origin, RI,
// RVI, Content-Type with ty=).
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// M2MConfig carries the per-CSE settings used by NewM2MClient.
type M2MConfig struct {
	BaseURL   string
	CSEBase   string // resource ID of the CSEBase, e.g. "id-in"
	Origin    string // X-M2M-Origin (AE-ID after registration; bootstrap name before)
	Token     string // optional Bearer token
	TLSConfig *tls.Config
	Logger    *log.Logger
}

// M2MClient is the bridge's view of the oneM2M CSE.
type M2MClient struct {
	cfg    M2MConfig
	http   *http.Client
	reqSeq atomic.Uint64
}

// ContainerInfo is the trimmed view of a discovered container.
type ContainerInfo struct {
	RI     string   // resource ID
	Path   string   // hierarchical path relative to CSEBase (no leading slash)
	Labels []string // raw lbl array (oneM2M doesn't impose a schema)
}

// SubscriptionInfo identifies a created subscription resource.
type SubscriptionInfo struct {
	RI   string // resource ID
	Path string // full hierarchical path
}

// NewM2MClient constructs a client. The HTTP transport reuses
// connections; the CSE is expected to be a long-lived peer.
func NewM2MClient(cfg M2MConfig) *M2MClient {
	tr := &http.Transport{
		TLSClientConfig:     cfg.TLSConfig,
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConnsPerHost: 4,
	}
	return &M2MClient{
		cfg:  cfg,
		http: &http.Client{Transport: tr, Timeout: 20 * time.Second},
	}
}

// BaseURL exposes the CSE URL for log/status output.
func (c *M2MClient) BaseURL() string { return c.cfg.BaseURL }

// CSEBase exposes the configured CSE base resource ID.
func (c *M2MClient) CSEBase() string { return c.cfg.CSEBase }

// Origin returns the current X-M2M-Origin (callers may rebind it
// after AE registration if the CSE re-issues an AE-ID).
func (c *M2MClient) Origin() string { return c.cfg.Origin }

// SetOrigin overrides X-M2M-Origin for subsequent requests. Use after
// EnsureAE if the CSE returns a different aei.
func (c *M2MClient) SetOrigin(o string) { c.cfg.Origin = o }

// EnsureAE registers (or detects) the bridge's AE under CSEBase.
// Idempotent: if the AE already exists, it is retrieved.
func (c *M2MClient) EnsureAE(ctx context.Context, rn, api string) (string, error) {
	// Try create first.
	body := map[string]any{
		"m2m:ae": map[string]any{
			"rn":  rn,
			"api": api,
			"rr":  true,
			"srv": []string{"3"},
		},
	}
	resp, err := c.do(ctx, http.MethodPost, "/"+c.cfg.CSEBase, body, 2)
	if err == nil {
		defer resp.Body.Close()
		switch resp.StatusCode {
		case 200, 201:
			aei := extractAEI(resp)
			if aei != "" {
				c.cfg.Origin = aei
			}
			return aei, nil
		case 409:
			// Already exists — fall through to GET.
		default:
			return "", httpErr(resp)
		}
	} else {
		return "", err
	}
	// Retrieve existing.
	getResp, err := c.do(ctx, http.MethodGet, "/"+c.cfg.CSEBase+"/"+rn, nil, 0)
	if err != nil {
		return "", err
	}
	defer getResp.Body.Close()
	if getResp.StatusCode != 200 {
		return "", httpErr(getResp)
	}
	aei := extractAEI(getResp)
	if aei != "" {
		c.cfg.Origin = aei
	}
	return aei, nil
}

// DiscoverContainers returns every Container resource at or under
// parentPath (relative to CSEBase; empty = scan the whole tree).
// parentPath is appended to /<CSEBase>/. Maps the mmt-m2m discovery
// response (?fu=1&ty=3) into ContainerInfo with hierarchical paths.
func (c *M2MClient) DiscoverContainers(ctx context.Context, parentPath string) ([]ContainerInfo, error) {
	target := "/" + c.cfg.CSEBase
	if parentPath != "" {
		target += "/" + strings.Trim(parentPath, "/")
	}
	target += "?fu=1&ty=3"
	resp, err := c.do(ctx, http.MethodGet, target, nil, 0)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, httpErr(resp)
	}
	uris, err := extractURIList(resp)
	if err != nil {
		return nil, err
	}
	out := make([]ContainerInfo, 0, len(uris))
	for _, u := range uris {
		// URIs are typically /<csebase>/<...path...>; normalise to a
		// path relative to CSEBase so it lines up with rule patterns.
		rel := relToCSEBase(u, c.cfg.CSEBase)
		out = append(out, ContainerInfo{Path: rel})
	}
	return out, nil
}

// GetContainerLabels fetches a container's lbl array. Best-effort: an
// empty list is returned if the container has no labels or the GET
// fails (callers tolerate missing labels).
func (c *M2MClient) GetContainerLabels(ctx context.Context, path string) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/"+c.cfg.CSEBase+"/"+strings.Trim(path, "/"), nil, 0)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, httpErr(resp)
	}
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	// MMT-IoT historically returned the resource attributes as a flat
	// object, while canonical oneM2M responses wrap them as m2m:cnt.
	// Accept both forms so labels used by Railway bridge rules survive
	// either representation.
	if lbl, ok := raw["lbl"].([]any); ok {
		return asStrings(lbl), nil
	}
	// Find the single inner object — m2m:cnt or similar.
	for _, v := range raw {
		obj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if lbl, ok := obj["lbl"].([]any); ok {
			out := make([]string, 0, len(lbl))
			for _, l := range lbl {
				if s, ok := l.(string); ok {
					out = append(out, s)
				}
			}
			return out, nil
		}
	}
	return nil, nil
}

// CreateSubscription creates a <subscription> child under containerPath
// with nu = [notifyURL]. Idempotent on the resource name — if rn
// already exists, the existing subscription's path is returned.
func (c *M2MClient) CreateSubscription(ctx context.Context, containerPath, rn, notifyURL string) (*SubscriptionInfo, error) {
	body := map[string]any{
		"m2m:sub": map[string]any{
			"rn":  rn,
			"nu":  []string{notifyURL},
			"nct": 2, // notificationContentType: modified attributes
		},
	}
	parent := "/" + c.cfg.CSEBase + "/" + strings.Trim(containerPath, "/")
	resp, err := c.do(ctx, http.MethodPost, parent, body, 23)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200, 201:
		ri := extractRI(resp)
		return &SubscriptionInfo{RI: ri, Path: parent + "/" + rn}, nil
	case 409:
		// Already exists — synthesise a SubscriptionInfo from the known path.
		return &SubscriptionInfo{Path: parent + "/" + rn}, nil
	default:
		return nil, httpErr(resp)
	}
}

// --- internals -------------------------------------------------------

func (c *M2MClient) do(ctx context.Context, method, target string, body any, ty int) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+target, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		ct := "application/json"
		if ty > 0 {
			ct = fmt.Sprintf("application/json; ty=%d", ty)
		}
		req.Header.Set("Content-Type", ct)
	}
	req.Header.Set("X-M2M-Origin", c.cfg.Origin)
	req.Header.Set("X-M2M-RI", c.nextRI())
	req.Header.Set("X-M2M-RVI", "3")
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}
	return c.http.Do(req)
}

func (c *M2MClient) nextRI() string {
	n := c.reqSeq.Add(1)
	return fmt.Sprintf("frmcs-%d-%d", time.Now().UnixNano(), n)
}

func httpErr(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return fmt.Errorf("CSE %s %s -> %s: %s", resp.Request.Method, resp.Request.URL.Path, resp.Status, strings.TrimSpace(string(b)))
}

// extractAEI pulls the assigned AE-ID from a CREATE/GET response.
// Looks at X-M2M-Origin echo, then the body's m2m:ae.aei field.
func extractAEI(resp *http.Response) string {
	if h := resp.Header.Get("X-M2M-Origin"); h != "" {
		return h
	}
	var raw map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil {
		return ""
	}
	// The integrated MMT-IoT CSE supports canonical request wrappers but
	// keeps its legacy flat response for existing gateways.
	if aei, ok := raw["aei"].(string); ok {
		return aei
	}
	for _, v := range raw {
		obj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if aei, ok := obj["aei"].(string); ok {
			return aei
		}
	}
	return ""
}

// extractRI pulls the resourceID from a CREATE response. Looks at the
// X-M2M-RI echo first (TS-0009 §6.4.2 returns the request id, not the
// resource id, so this is a fallback) and then the body's ri field.
func extractRI(resp *http.Response) string {
	var raw map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil {
		return ""
	}
	for _, v := range raw {
		obj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if ri, ok := obj["ri"].(string); ok {
			return ri
		}
	}
	return ""
}

// extractURIList accepts either a flat ["uri", "uri"] response or the
// canonical { "m2m:uril": ["uri", ...] } shape.
func extractURIList(resp *http.Response) ([]string, error) {
	var raw any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return nil, err
	}
	switch x := raw.(type) {
	case []any:
		return asStrings(x), nil
	case map[string]any:
		if list, ok := x["m2m:uril"].([]any); ok {
			return asStrings(list), nil
		}
		if list, ok := x["uril"].([]any); ok {
			return asStrings(list), nil
		}
	}
	return nil, nil
}

func asStrings(in []any) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// relToCSEBase strips a leading /<csebase>/ from u and returns the
// remainder. Inputs without that prefix are returned trimmed.
func relToCSEBase(u, cseBase string) string {
	u = strings.TrimPrefix(u, "/")
	prefix := cseBase + "/"
	if strings.HasPrefix(u, prefix) {
		u = strings.TrimPrefix(u, prefix)
	}
	return strings.Trim(u, "/")
}

// buildTLSConfig wires an optional CA bundle + insecure-skip-verify
// flag into a TLS config. Returns nil when both inputs are zero (the
// HTTP client uses the OS default).
func buildTLSConfig(caFile string, insecureSkipVerify bool) (*tls.Config, error) {
	if caFile == "" && !insecureSkipVerify {
		return nil, nil
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecureSkipVerify}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", caFile, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%s: no PEM certs found", caFile)
		}
		cfg.RootCAs = pool
	}
	return cfg, nil
}
