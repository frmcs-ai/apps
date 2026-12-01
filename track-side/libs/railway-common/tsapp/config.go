// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"
)

// DefaultAPIVersion is the TS_APP API version mandated by FFFIS v2.1.0
// §10.2.3i: "For a TS_APP API implemented according to the present
// FFFIS, the API version shall be set to v0.1."
const DefaultAPIVersion ApiVersion = "v0.1"

// DefaultHTTPTimeout is applied to non-streaming requests when Config
// does not set HTTPTimeout.
const DefaultHTTPTimeout = 30 * time.Second

// Config configures a TS_APP Client.
//
// TLS is mandatory: FFFIS §6.6 requires mutual certificate
// authentication between the Trackside Application (client) and the
// FRMCS Trackside Gateway (server), with TLS 1.3 per §6.6.3.
type Config struct {
	// APIRoot is the scheme+authority of the gateway, e.g.
	// "https://192.168.1.254". FFFIS §10.3.1 — must be https. No
	// trailing slash; no path component.
	APIRoot string

	// APIVersion, e.g. "v0.1". Defaults to DefaultAPIVersion.
	APIVersion ApiVersion

	// ClientCert is the application's X.509 client certificate +
	// private key used for mTLS. FFFIS §6.6.1.
	ClientCert tls.Certificate

	// ServerCAs trusts the Trackside Gateway's server certificate.
	// Required — no public CA chain applies in trackside deployments.
	ServerCAs *x509.CertPool

	// ServerName is the expected SAN on the gateway certificate. If
	// empty it is derived from APIRoot's host.
	ServerName string

	// HTTPTimeout bounds non-streaming API calls (the SSE event-stream
	// GET is exempt and runs without a per-request deadline). Zero
	// uses DefaultHTTPTimeout.
	HTTPTimeout time.Duration
}

// Validate returns an error if Config is missing required fields.
func (c *Config) Validate() error {
	if c.APIRoot == "" {
		return fmt.Errorf("tsapp: APIRoot is required")
	}
	u, err := url.Parse(c.APIRoot)
	if err != nil {
		return fmt.Errorf("tsapp: invalid APIRoot %q: %w", c.APIRoot, err)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("tsapp: APIRoot must use https (FFFIS §10.3.1): got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("tsapp: APIRoot %q has no host", c.APIRoot)
	}
	if u.Path != "" && u.Path != "/" {
		return fmt.Errorf("tsapp: APIRoot must not contain a path: got %q", u.Path)
	}
	if len(c.ClientCert.Certificate) == 0 {
		return fmt.Errorf("tsapp: ClientCert is required (mTLS mandatory per FFFIS §6.6.1)")
	}
	if c.ServerCAs == nil {
		return fmt.Errorf("tsapp: ServerCAs is required to verify the Trackside Gateway certificate")
	}
	return nil
}

// tlsConfig builds a *tls.Config satisfying FFFIS §6.6–6.7: mutual
// certificate authentication, TLS 1.3 minimum.
func (c *Config) tlsConfig() (*tls.Config, error) {
	serverName := c.ServerName
	if serverName == "" {
		u, err := url.Parse(c.APIRoot)
		if err != nil {
			return nil, err
		}
		serverName = u.Hostname()
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{c.ClientCert},
		RootCAs:      c.ServerCAs,
		ServerName:   serverName,
	}, nil
}

// httpClient builds the net/http client used by the Client. HTTP/2 is
// mandatory (FFFIS §10.5.1, RFC 9113).
func (c *Config) httpClient(streaming bool) (*http.Client, error) {
	tlsCfg, err := c.tlsConfig()
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		TLSClientConfig:   tlsCfg,
		ForceAttemptHTTP2: true,
	}
	// HTTP/2 negotiation happens transparently via ALPN over TLS — the
	// stdlib registers the h2 protocol when TLSClientConfig is set and
	// ForceAttemptHTTP2 is true. FFFIS §10.5.1 mandates HTTP/2.
	timeout := c.HTTPTimeout
	if timeout == 0 {
		timeout = DefaultHTTPTimeout
	}
	if streaming {
		timeout = 0 // SSE — no per-request deadline
	}
	return &http.Client{Transport: tr, Timeout: timeout}, nil
}

// LoadClientCert reads a PEM-encoded X.509 certificate + private key
// pair from disk. Intended as a convenience for service main()s.
func LoadClientCert(certPath, keyPath string) (tls.Certificate, error) {
	return tls.LoadX509KeyPair(certPath, keyPath)
}

// LoadServerCAs reads a PEM-encoded CA bundle from disk into a new
// x509.CertPool. Returns an error if no certificates parsed.
func LoadServerCAs(caPath string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("tsapp: read server CA %q: %w", caPath, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("tsapp: server CA %q contained no valid PEM certificates", caPath)
	}
	return pool, nil
}
