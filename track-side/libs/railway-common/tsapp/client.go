// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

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

// Client is a TS_APP client for a single FRMCS Trackside Gateway.
// Concurrent use is safe — the underlying *http.Client is concurrent-safe.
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

// endpoint builds a versioned TS_APP URL:
//
//	{apiRoot}/tsapp/{apiVersion}/{parts...}
func (c *Client) endpoint(parts ...string) string {
	segs := make([]string, 0, len(parts)+2)
	segs = append(segs, "tsapp", string(c.apiVersion))
	for _, p := range parts {
		segs = append(segs, url.PathEscape(p))
	}
	return c.apiRoot + "/" + strings.Join(segs, "/")
}

// versionsEndpoint is the un-versioned GET /tsapp/versions URL
// (FFFIS §10.7.2) — the only endpoint reachable before a Trackside
// Application knows which apiVersion the gateway supports.
func (c *Client) versionsEndpoint() string {
	return c.apiRoot + "/tsapp/versions"
}

// do sends a JSON request and decodes a JSON response.
//
// If out is non-nil and the server returns a 2xx with a JSON body,
// the body is decoded into *out.
//
// On a 4xx/5xx, if the body parses as ErrorData it is wrapped in
// *APIError and returned. Otherwise a generic error is returned with
// the HTTP status and first KB of the body.
func (c *Client) do(ctx context.Context, method, url string, in, out any, expectStatuses ...int) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("tsapp: encode request: %w", err)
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
		return fmt.Errorf("tsapp: %s %s: %w", method, url, err)
	}
	defer resp.Body.Close()

	if !matches(resp.StatusCode, expectStatuses) {
		return c.decodeError(resp)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent || resp.ContentLength == 0 {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("tsapp: decode response: %w", err)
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

// decodeError reads an error response body into ErrorData. If parsing
// fails, falls back to a generic message.
func (c *Client) decodeError(resp *http.Response) error {
	const max = 4 << 10
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, max))
	var data ErrorData
	if err := json.Unmarshal(raw, &data); err == nil && data.Cause != "" {
		return &APIError{HTTPStatus: resp.StatusCode, Data: data}
	}
	return fmt.Errorf("tsapp: %d %s (unparseable body: %q)", resp.StatusCode, resp.Status, raw)
}
