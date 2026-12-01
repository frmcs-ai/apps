// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kmsmsg

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Client is the MC client side of the KMS provisioning interface
// (TS 33.180 D.2): it performs the KMS Initialize (D.2.3) and KMS
// KeyProvision (D.2.4) requests over HTTP-1 and returns the KMS
// Certificate and the user's Key Set.
//
// The transport (TLS, HTTP-1 authorisation with the access token of
// TS 33.180 §5.1) is the caller's HTTP client. Base is the HTTPS
// root including the URI tree of D.2.1
// (e.g. https://kms.example.org/keymanagement/identity/v1).
type Client struct {
	Base    string
	HTTP    *http.Client
	UserURI string
	KMSURI  string
	// MaxBody bounds a response body (octets); required.
	MaxBody int64
}

func (c *Client) validate() error {
	if c.Base == "" {
		return errors.New("kmsmsg: client base URL is empty")
	}
	if c.HTTP == nil {
		return errors.New("kmsmsg: client has no HTTP client")
	}
	if c.UserURI == "" || c.KMSURI == "" {
		return errors.New("kmsmsg: client user URI and KMS URI are required (TS 33.180 D.2.2)")
	}
	if c.MaxBody <= 0 {
		return errors.New("kmsmsg: client response bound must be positive")
	}
	return nil
}

// Init performs KMS Initialize (TS 33.180 D.2.3): POST /init with a
// KmsRequest, returning the KmsCertificate of the KmsInit response.
func (c *Client) Init(ctx context.Context) (*KmsCertificate, *KmsResponse, error) {
	resp, err := c.post(ctx, "/init")
	if err != nil {
		return nil, nil, err
	}
	if resp.Message == nil || resp.Message.Init == nil {
		return nil, resp, errors.New("kmsmsg: KMS Initialize response carries no KmsInit (TS 33.180 D.3.1)")
	}
	init := resp.Message.Init
	switch {
	case init.Certificate != nil:
		return init.Certificate, resp, nil
	case init.SignedCertificate != nil:
		return &init.SignedCertificate.Certificate, resp, nil
	}
	return nil, resp, errors.New("kmsmsg: KmsInit carries no certificate (TS 33.180 D.3.2)")
}

// KeyProv performs KMS KeyProvision (TS 33.180 D.2.4): POST /keyprov
// with a KmsRequest, returning the KmsKeySets of the KmsKeyProv
// response.
func (c *Client) KeyProv(ctx context.Context) ([]KmsKeySet, *KmsResponse, error) {
	resp, err := c.post(ctx, "/keyprov")
	if err != nil {
		return nil, nil, err
	}
	if resp.Message == nil || resp.Message.KeyProv == nil {
		return nil, resp, errors.New("kmsmsg: KMS KeyProvision response carries no KmsKeyProv (TS 33.180 D.3.1)")
	}
	if len(resp.Message.KeyProv.KeySets) == 0 {
		return nil, resp, errors.New("kmsmsg: KmsKeyProv carries no KmsKeySet (TS 33.180 D.3.3)")
	}
	return resp.Message.KeyProv.KeySets, resp, nil
}

func (c *Client) post(ctx context.Context, path string) (*KmsResponse, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	url := strings.TrimRight(c.Base, "/") + path
	req := NewKmsRequest(c.UserURI, c.KMSURI, url)
	body, err := xml.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("kmsmsg: marshal KmsRequest: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/xml")
	httpResp, err := c.HTTP.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(httpResp.Body, c.MaxBody+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > c.MaxBody {
		return nil, fmt.Errorf("kmsmsg: KMS response exceeds %d octets", c.MaxBody)
	}
	if httpResp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("kmsmsg: KMS %s: HTTP %d", path, httpResp.StatusCode)
	}
	resp, err := parseResponse(raw)
	if err != nil {
		return nil, err
	}
	if resp.KmsError != nil {
		return resp, fmt.Errorf("kmsmsg: KMS error %s", resp.KmsError.ErrorMsg)
	}
	return resp, nil
}

// parseResponse accepts either a bare KmsResponse or a
// SignedKmsResponse envelope (TS 33.180 D.3.1). Signature checking of
// the envelope is the caller's responsibility (VerifyResponse).
func parseResponse(raw []byte) (*KmsResponse, error) {
	var signed SignedKmsResponse
	if err := xml.Unmarshal(raw, &signed); err == nil && signed.Response.KmsUri != "" {
		return &signed.Response, nil
	}
	var resp KmsResponse
	if err := xml.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("kmsmsg: decode KMS response: %w", err)
	}
	if resp.KmsUri == "" {
		return nil, errors.New("kmsmsg: KMS response is neither a KmsResponse nor a SignedKmsResponse")
	}
	return &resp, nil
}
