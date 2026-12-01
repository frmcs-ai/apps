// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcqos

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Client invokes and releases mission-critical QoS app sessions on the
// 5G core AF northbound. It is stateless — the caller keeps the
// returned session id and passes it to Release — so it suits any
// FRMCS app (voice, video, data). Safe for concurrent use.
type Client struct {
	base string
	hc   *http.Client
}

// NewClient targets the AF base URL (e.g. "http://af:8080"). A zero
// timeout defaults to 5s.
func NewClient(base string, timeout time.Duration) *Client {
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	return &Client{base: strings.TrimRight(base, "/"), hc: &http.Client{Timeout: timeout}}
}

// Invoke creates the MC QoS app session and returns its AF session id.
// The PCF derives the MC 5QI + pre-emption ARP from the request's
// service profile (TS 23.501 Table 5.7.4-1).
func (c *Client) Invoke(ctx context.Context, r Request) (sessionID string, err error) {
	body, err := r.Body()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.base+"/naf-session/v1/sessions", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("mcqos: AF rejected invocation: %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	return loc[strings.LastIndex(loc, "/")+1:], nil
}

// Release tears the app session down so the PCF removes the MC PCC
// rule and the SMF releases the dedicated flow. Idempotent-friendly:
// an empty id is a no-op.
func (c *Client) Release(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("%s/naf-session/v1/sessions/%s/delete", c.base, sessionID), nil)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
