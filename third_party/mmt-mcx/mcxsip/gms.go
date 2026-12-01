// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// gms.go — SIP glue for MC group management key distribution
// (mmt-mcx/mcgms): the group management server behind its own SIP
// listener (SUBSCRIBE in, NOTIFY out, TS 24.481 6.3.13.3.3) and the
// group management client behind its Messenger socket (SUBSCRIBE out,
// NOTIFY in, 6.3.13.2.1), both with the KMS provisioning of TS 33.180
// clause 5.3 the I_MESSAGEs need. Identical glue is carried by every
// plane that mounts the procedures.
package mcxsip

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/makemytechnology/mmt-mcx/kmsmsg"
	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mcgms"
	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/makemytechnology/mmt-mcx/sakke"
)

// KMSOptions is what an entity needs to be provisioned by its KMS
// (TS 33.180 D.2.3 / D.2.4, keys unwrapped under the TrK).
type KMSOptions struct {
	Identity         string // the MC service ID or server URI keyed
	Base             string // KMS HTTPS root including the D.2.1 tree
	URI              string // KMS URI (KmsUri of the certificate)
	TransportKeyFile string // 32-octet TrK file (D.3.4.1)
	ServerCAFile     string // PEM bundle for the KMS HTTPS certificate; "" = system roots
	Timeout          time.Duration
	ClockSkew        time.Duration // |now − I_MESSAGE timestamp| tolerance and replay window (RFC 3830 §5.4)
}

// Provisioned is the outcome of KMS provisioning.
type Provisioned struct {
	KMS  mikey.KMSParams
	Keys *kmsmsg.UserKeys
	KEM  sakke.KEM
}

func (o KMSOptions) validate() error {
	if o.Identity == "" || o.Base == "" || o.URI == "" || o.TransportKeyFile == "" {
		return errors.New("KMS provisioning needs the identity, the KMS base URL, the KMS URI and the transport key file")
	}
	if o.Timeout <= 0 {
		return errors.New("KMS timeout must be positive")
	}
	if o.ClockSkew <= 0 {
		return errors.New("clock skew tolerance must be positive (RFC 3830 §5.4)")
	}
	return nil
}

// Provision runs KMS Initialize + KeyProvision for the identity.
func Provision(ctx context.Context, o KMSOptions) (*Provisioned, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	trk, err := os.ReadFile(o.TransportKeyFile)
	if err != nil {
		return nil, fmt.Errorf("transport key file: %w", err)
	}
	if len(trk) != 32 {
		return nil, fmt.Errorf("transport key file %s holds %d octets, the TrK is 32 (TS 33.180 D.3.4.1)", o.TransportKeyFile, len(trk))
	}
	tr := &http.Transport{}
	if o.ServerCAFile != "" {
		pem, err := os.ReadFile(o.ServerCAFile)
		if err != nil {
			return nil, fmt.Errorf("KMS server CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("KMS server CA: no certificate in the PEM bundle")
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	client := &kmsmsg.Client{Base: o.Base, HTTP: &http.Client{Transport: tr, Timeout: o.Timeout}, UserURI: o.Identity, KMSURI: o.URI, MaxBody: 1 << 20}
	kms, keys, err := mikey.Provision(ctx, client, trk, time.Now())
	if err != nil {
		return nil, fmt.Errorf("KMS provisioning of %s: %w", o.Identity, err)
	}
	kem := sakke.NewNativeKEM()
	if _, err := kem.Health(ctx); err != nil {
		return nil, fmt.Errorf("SAKKE self-test: %w", err)
	}
	return &Provisioned{KMS: kms, Keys: keys, KEM: kem}, nil
}

// Sender builds a MIKEY sender for the provisioned identity.
func (p *Provisioned) Sender(identity string) *mikey.Sender {
	return &mikey.Sender{URI: identity, KMS: p.KMS, Signer: p.Keys.Signer(), KEM: p.KEM, RNG: rand.Reader, Now: time.Now}
}

// Receiver builds a MIKEY receiver for the provisioned identity that
// trusts its own KMS only.
func (p *Provisioned) Receiver(identity string, skew time.Duration) (*mikey.Receiver, error) {
	replay, err := mikey.NewReplayCache(skew)
	if err != nil {
		return nil, err
	}
	kms := p.KMS
	return &mikey.Receiver{URI: identity, KMS: kms, RSK: p.Keys.RSK, RSKPeriod: p.Keys.KeyPeriodNo, KEM: p.KEM,
		ResolveKMS: func(uri string) (mikey.KMSParams, error) {
			if uri != kms.URI {
				return mikey.KMSParams{}, fmt.Errorf("%q is not a KMS this entity trusts (only %q)", uri, kms.URI)
			}
			return kms, nil
		},
		Now: time.Now, MaxClockSkew: skew, Replay: replay}, nil
}

// GMSOptions configures the group management server mount.
type GMSOptions struct {
	ListenHost string
	Port       int
	LocalIP    string
	Config     mcgms.Config // Sender and MemberKMS are filled from KMS when nil
	KMS        KMSOptions
	Groups     []mcgms.Group
	Log        func(string, ...any)
}

// StartGMS provisions the GMS from its KMS, binds the SIP listener
// and serves subscriptions until ctx ends (expiry sweep every second).
func StartGMS(ctx context.Context, o GMSOptions) (*mcgms.Server, error) {
	if o.LocalIP == "" || o.Port <= 0 || o.ListenHost == "" {
		return nil, errors.New("mcxsip: GMS needs listen host, port and local IP")
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	o.KMS.Identity = o.Config.URI
	prov, err := Provision(ctx, o.KMS)
	if err != nil {
		return nil, err
	}
	o.Config.Sender = prov.Sender(o.Config.URI)
	if o.Config.MemberKMS == nil {
		kms := prov.KMS
		o.Config.MemberKMS = func(string) (mikey.KMSParams, error) { return kms, nil }
	}
	o.Config.Log = o.Log
	var srv *mcgms.Server
	msg, err := StartMessenger(ctx, MessengerOptions{ListenHost: o.ListenHost, LocalIP: o.LocalIP, Port: o.Port, Log: o.Log,
		Handle: func(req mcdata.Request) (mcdata.Response, bool) {
			if srv == nil {
				return mcdata.Response{Code: 503, Reason: "Service Unavailable"}, true
			}
			return srv.HandleMessage(ctx, req)
		}})
	if err != nil {
		return nil, err
	}
	srv, err = mcgms.NewServer(o.Config, msg)
	if err != nil {
		return nil, err
	}
	for _, g := range o.Groups {
		if err := srv.AddGroup(g); err != nil {
			return nil, err
		}
	}
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				srv.Expire(ctx)
			}
		}
	}()
	o.Log("GMS %s provisioned by %s for key period %d; subscriptions at %s on %s:%d", o.Config.URI, prov.KMS.URI, prov.Keys.KeyPeriodNo, o.Config.PSI, o.LocalIP, o.Port)
	return srv, nil
}

// GMCOptions configures a group management client mount.
type GMCOptions struct {
	LocalIP string
	Port    int    // UDP port of the client's SIP endpoint (its Contact)
	Server  string // host:port of the GMS SIP listener
	Config  mcgms.ClientConfig
	KMS     KMSOptions
	Groups  []string
	// Handle, when set, receives requests that are not the GMC's
	// (NOTIFYs are consumed first); nil answers them 501.
	Handle func(req mcdata.Request) (mcdata.Response, bool)
	Log    func(string, ...any)
}

// GMC is a running group management client.
type GMC struct {
	*mcgms.Client
	Provisioned *Provisioned
}

// StartGMC provisions the client from its KMS, binds its SIP endpoint,
// subscribes to the groups and keeps the subscription refreshed until
// ctx ends. The initial subscription must succeed.
func StartGMC(ctx context.Context, o GMCOptions) (*GMC, error) {
	if o.LocalIP == "" || o.Port <= 0 || o.Server == "" || len(o.Groups) == 0 {
		return nil, errors.New("mcxsip: GMC needs local IP, port, the GMS address and at least one group")
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	o.KMS.Identity = o.Config.UserID
	prov, err := Provision(ctx, o.KMS)
	if err != nil {
		return nil, err
	}
	rcv, err := prov.Receiver(o.Config.UserID, o.KMS.ClockSkew)
	if err != nil {
		return nil, err
	}
	o.Config.Receiver = rcv
	o.Config.Log = o.Log
	if o.Config.ContactURI == "" {
		o.Config.ContactURI = fmt.Sprintf("sip:%s@%s:%d", mcdata.UserPart(o.Config.UserID), o.LocalIP, o.Port)
	}
	var c *mcgms.Client
	msg, err := StartMessenger(ctx, MessengerOptions{LocalIP: o.LocalIP, Port: o.Port, Server: o.Server, Log: o.Log,
		Handle: func(req mcdata.Request) (mcdata.Response, bool) {
			if c != nil {
				if resp, ok := c.HandleMessage(ctx, req); ok {
					return resp, true
				}
			}
			if o.Handle != nil {
				return o.Handle(req)
			}
			return mcdata.Response{}, false
		}})
	if err != nil {
		return nil, err
	}
	c, err = mcgms.NewClient(o.Config, msg)
	if err != nil {
		return nil, err
	}
	if err := c.Subscribe(o.Groups); err != nil {
		return nil, err
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(c.RefreshInterval()):
				if err := c.Subscribe(o.Groups); err != nil {
					o.Log("GMC refresh: %v", err)
				}
			}
		}
	}()
	o.Log("GMC %s provisioned by %s for key period %d; subscribed to %v at %s", o.Config.UserID, prov.KMS.URI, prov.Keys.KeyPeriodNo, o.Groups, o.Server)
	return &GMC{Client: c, Provisioned: prov}, nil
}
