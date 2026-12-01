// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Client is an OB_APP client for a single On-Board FRMCS. Concurrent
// use is safe — the underlying *http.Client is concurrent-safe.
type Client struct {
	cfg        Config
	http       *http.Client
	sseHTTP    *http.Client
	apiVersion ApiVersion
	apiRoot    string // normalised (no trailing slash)
}

// NewClient validates cfg and constructs a Client.
func NewClient(cfg Config) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	hc, err := cfg.httpClient(false)
	if err != nil {
		return nil, err
	}
	sc, err := cfg.httpClient(true)
	if err != nil {
		return nil, err
	}
	apiVer := cfg.APIVersion
	if apiVer == "" {
		apiVer = DefaultAPIVersion
	}
	return &Client{
		cfg:        cfg,
		http:       hc,
		sseHTTP:    sc,
		apiVersion: apiVer,
		apiRoot:    strings.TrimRight(cfg.APIRoot, "/"),
	}, nil
}

// APIVersion returns the API version this client sends on requests.
func (c *Client) APIVersion() ApiVersion { return c.apiVersion }

// endpoint builds a versioned OB_APP URL:
//
//	{apiRoot}/obapp/{apiVersion}/{parts...}
func (c *Client) endpoint(parts ...string) string {
	segs := make([]string, 0, len(parts)+2)
	segs = append(segs, "obapp", string(c.apiVersion))
	for _, p := range parts {
		segs = append(segs, url.PathEscape(p))
	}
	return c.apiRoot + "/" + strings.Join(segs, "/")
}

// versionsEndpoint is the un-versioned GET /obapp/versions URL
// (FFFIS §9.9.2) — the only endpoint reachable before a Local Binding.
func (c *Client) versionsEndpoint() string {
	return c.apiRoot + "/obapp/versions"
}

// do sends a JSON request and decodes a JSON response.
func (c *Client) do(ctx context.Context, method, url string, in, out any, expectStatuses ...int) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("obapp: encode request: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("obapp: %s %s: %w", method, url, err)
	}
	defer resp.Body.Close()

	if !matches(resp.StatusCode, expectStatuses) {
		return c.decodeError(resp)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent || resp.ContentLength == 0 {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("obapp: decode response: %w", err)
	}
	return nil
}

func matches(got int, want []int) bool {
	for _, s := range want {
		if got == s {
			return true
		}
	}
	return false
}

// decodeError reads an error response body into ErrorData. On parse
// failure falls back to a generic message.
func (c *Client) decodeError(resp *http.Response) error {
	const max = 4 << 10
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, max))
	var data ErrorData
	if err := json.Unmarshal(raw, &data); err == nil && data.Cause != "" {
		return &APIError{HTTPStatus: resp.StatusCode, Data: data}
	}
	return fmt.Errorf("obapp: %d %s (unparseable body: %q)", resp.StatusCode, resp.Status, raw)
}
