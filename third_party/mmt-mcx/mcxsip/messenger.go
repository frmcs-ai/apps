// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxsip

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

// Messenger is a plain SIP MESSAGE endpoint over one UDP socket: it
// runs client transactions for outgoing requests (mcdata.Transport)
// and hands incoming requests to a handler — the endpoint the location
// management procedures (TS 24.379 clause 13) and any other
// MESSAGE-based MC procedure share.
type Messenger struct {
	tp *sipTransport
	tr *sipstack.SipTransport
}

// MessengerOptions configures the endpoint.
type MessengerOptions struct {
	ListenHost string // bind host; empty binds LocalIP
	LocalIP    string // Via / Contact / warn-agent address
	Port       int
	// Server is where Outgoing requests without a Target go (""
	// when every Outgoing names its target).
	Server string
	// Handle answers an incoming request; ok=false means "not mine",
	// answered 501 Not Implemented (RFC 3261 §8.2.1).
	Handle func(req mcdata.Request) (resp mcdata.Response, ok bool)
	Log    func(format string, args ...any)
}

// StartMessenger binds the socket and serves until ctx ends.
func StartMessenger(ctx context.Context, o MessengerOptions) (*Messenger, error) {
	if o.LocalIP == "" || o.Port <= 0 || o.Handle == nil {
		return nil, errors.New("mcxsip: messenger needs local IP, port and a handler")
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	var server *net.UDPAddr
	if o.Server != "" {
		a, err := net.ResolveUDPAddr("udp", o.Server)
		if err != nil {
			return nil, fmt.Errorf("mcxsip: server %q: %w", o.Server, err)
		}
		server = a
	}
	host := o.ListenHost
	if host == "" {
		host = o.LocalIP
	}
	tp := newSIPTransport(o.LocalIP, o.Port, server)
	m := &Messenger{tp: tp}
	absorb := newServerTxns()
	m.tr = sipstack.NewSipTransport(host, o.Port, func(msg any, addr *net.UDPAddr) {
		switch x := msg.(type) {
		case *sipstack.SipRequest:
			// Non-INVITE server transaction (RFC 3261 §17.2.2): a
			// retransmission of a request still being processed is
			// absorbed; one whose final response was already sent gets
			// that response again, never a second pass through the
			// procedure (which would refuse a GKTP as replayed).
			done, again := absorb.begin(x)
			if !done {
				return
			}
			if again != nil {
				_ = m.tr.SendMessage(again, addr)
				return
			}
			resp, ok := o.Handle(toRequest(x, addr))
			if !ok {
				resp = mcdata.Response{Code: 501, Reason: "Not Implemented"}
			}
			wire := toResponse(x, resp, o.LocalIP)
			absorb.finish(x, wire)
			if err := m.tr.SendMessage(wire, addr); err != nil {
				o.Log("messenger respond %d: %v", resp.Code, err)
			}
		case *sipstack.SipResponse:
			tp.OnResponse(x)
		}
	})
	if err := m.tr.Start(); err != nil {
		return nil, fmt.Errorf("mcxsip: messenger transport: %w", err)
	}
	tp.tr = m.tr
	go func() { <-ctx.Done(); m.tr.Stop() }()
	return m, nil
}

// Send runs one client transaction (mcdata.Transport).
func (m *Messenger) Send(og mcdata.Outgoing) (int, string, error) { return m.tp.Send(og) }

// PAssertedIdentity extracts the bare URI of a request's
// P-Asserted-Identity header (RFC 3325), "" when absent.
func PAssertedIdentity(req *sipstack.SipRequest) string {
	return mcdata.ExtractURI(req.GetHeader("P-Asserted-Identity"))
}

// serverTxns is the non-INVITE server transaction table (RFC 3261
// §17.2.2, keyed by the top Via branch + CSeq, kept for Timer J = 64*T1):
// a retransmitted request never re-enters the procedure.
type serverTxns struct {
	mu   sync.Mutex
	txns map[string]*serverTxn
}

type serverTxn struct {
	final   *sipstack.SipResponse // nil while the request is being processed
	started time.Time
}

const timerJ = 64 * 500 * time.Millisecond

func newServerTxns() *serverTxns { return &serverTxns{txns: map[string]*serverTxn{}} }

func txnKey(req *sipstack.SipRequest) string {
	return viaBranch(req.GetHeader(sipstack.HdrVia)) + "|" + req.GetHeader(sipstack.HdrCSeq)
}

// begin reports whether the request is new (process it) or, for a
// retransmission, the final response to repeat (nil while the first
// copy is still being processed: absorb it).
func (t *serverTxns) begin(req *sipstack.SipRequest) (process bool, again *sipstack.SipResponse) {
	key := txnKey(req)
	if key == "|" {
		return true, nil
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, x := range t.txns {
		if now.Sub(x.started) > timerJ {
			delete(t.txns, k)
		}
	}
	if x := t.txns[key]; x != nil {
		if x.final == nil {
			return false, nil
		}
		return false, x.final
	}
	t.txns[key] = &serverTxn{started: now}
	return true, nil
}

// finish records the final response of a transaction begin admitted.
func (t *serverTxns) finish(req *sipstack.SipRequest, resp *sipstack.SipResponse) {
	key := txnKey(req)
	t.mu.Lock()
	if x := t.txns[key]; x != nil {
		x.final = resp
	}
	t.mu.Unlock()
}
