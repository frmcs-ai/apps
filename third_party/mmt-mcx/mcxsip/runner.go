// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxsip

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mcgroup"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

// ClientOptions configures one MCData client over its own SIP socket.
type ClientOptions struct {
	LocalIP   string // IPv4 for Via/Contact and the socket bind
	LocalPort int    // UDP port; also the registered Contact port
	Server    string // host:port of the MCData server's SIP listener
	MCDataID  string
	ClientID  string
	PSI       string // participating function PSI (MESSAGE Request-URI)
	// RegisterExpires (s) and MaxSDSBytes are the RFC 3261 §10.2.1.1
	// lifetime and the TS 24.484 <max-data-size-sds-bytes>.
	RegisterExpires int
	MaxSDSBytes     int
	Log             func(format string, args ...any)
}

// StartClient binds the SIP socket, builds the shared mcdata.Client,
// registers with the server and keeps the registration refreshed
// until ctx ends.
func StartClient(ctx context.Context, o ClientOptions) (*mcdata.Client, error) {
	if o.LocalIP == "" || o.LocalPort <= 0 || o.Server == "" {
		return nil, errors.New("mcxsip: local IP, local port and server address are required")
	}
	srv, err := net.ResolveUDPAddr("udp", o.Server)
	if err != nil {
		return nil, fmt.Errorf("mcxsip: server %q: %w", o.Server, err)
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	tp := newSIPTransport(o.LocalIP, o.LocalPort, srv)
	c, err := mcdata.NewClient(mcdata.ClientConfig{MCDataID: o.MCDataID, ClientID: o.ClientID, PSI: o.PSI,
		ContactURI:      fmt.Sprintf("sip:%s@%s:%d", mcdata.UserPart(o.MCDataID), o.LocalIP, o.LocalPort),
		RegisterExpires: o.RegisterExpires, MaxSDSBytes: o.MaxSDSBytes, Log: o.Log}, tp)
	if err != nil {
		return nil, err
	}
	var tr *sipstack.SipTransport
	absorb := newServerTxns()
	tr = sipstack.NewSipTransport(o.LocalIP, o.LocalPort, func(msg any, addr *net.UDPAddr) {
		switch m := msg.(type) {
		case *sipstack.SipRequest:
			done, again := absorb.begin(m)
			if !done {
				if again != nil {
					_ = tr.SendMessage(again, addr)
				}
				return
			}
			resp := toResponse(m, c.Handle(toRequest(m, addr)), o.LocalIP)
			absorb.finish(m, resp)
			if err := tr.SendMessage(resp, addr); err != nil {
				o.Log("mcdata respond %d: %v", resp.StatusCode, err)
			}
		case *sipstack.SipResponse:
			tp.OnResponse(m)
		}
	})
	if err := tr.Start(); err != nil {
		return nil, fmt.Errorf("mcxsip: transport: %w", err)
	}
	tp.tr = tr
	go func() { <-ctx.Done(); tr.Stop() }()
	go func() {
		for {
			wait := c.RefreshInterval() // RFC 3261 §10.2.4: refresh before expiry
			if err := c.Register(); err != nil {
				o.Log("mcdata register: %v", err)
				wait = 2 * time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	return c, nil
}

// ServerOptions configures the MCData server over its SIP listener.
type ServerOptions struct {
	ListenHost     string
	Port           int
	LocalIP        string // Via / Warning warn-agent
	PSI            string
	MaxSDSBytes    int
	DefaultExpires time.Duration
	Groups         *mcgroup.Registry
	Log            func(format string, args ...any)
}

// StartServer binds the SIP listener and runs the shared mcdata.Server
// behind it until ctx ends.
func StartServer(ctx context.Context, o ServerOptions) (*mcdata.Server, error) {
	if o.Port <= 0 || o.LocalIP == "" {
		return nil, errors.New("mcxsip: listen port and local IP are required")
	}
	if o.ListenHost == "" {
		return nil, errors.New("mcxsip: listen host is required")
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	tp := newSIPTransport(o.LocalIP, o.Port, nil)
	s, err := mcdata.NewServer(mcdata.ServerConfig{PSI: o.PSI, MaxSDSBytes: o.MaxSDSBytes, DefaultExpires: o.DefaultExpires, Groups: o.Groups, Log: o.Log}, tp)
	if err != nil {
		return nil, err
	}
	var tr *sipstack.SipTransport
	absorb := newServerTxns()
	tr = sipstack.NewSipTransport(o.ListenHost, o.Port, func(msg any, addr *net.UDPAddr) {
		switch m := msg.(type) {
		case *sipstack.SipRequest:
			done, again := absorb.begin(m)
			if !done {
				if again != nil {
					_ = tr.SendMessage(again, addr)
				}
				return
			}
			resp := toResponse(m, s.Handle(toRequest(m, addr)), o.LocalIP)
			absorb.finish(m, resp)
			if err := tr.SendMessage(resp, addr); err != nil {
				o.Log("mcdata respond %d to %s: %v", resp.StatusCode, addr, err)
			}
		case *sipstack.SipResponse:
			tp.OnResponse(m)
		}
	})
	if err := tr.Start(); err != nil {
		return nil, fmt.Errorf("mcxsip: transport: %w", err)
	}
	tp.tr = tr
	go func() { <-ctx.Done(); tr.Stop() }()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.Expire()
			}
		}
	}()
	return s, nil
}
