// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package mcxsip is the SIP adapter between the shared MCData procedures
// (mmt-mcx/mcdata: transport-agnostic Request/Response/Outgoing) and the
// vendored RFC 3261 stack: non-INVITE client transactions (RFC 3261
// §17.1.2, Timer E retransmission, Timer F timeout at 64*T1) over the
// UDP transport, request/response conversion, and the TS 24.282 §4.9
// Warning header rendering. Identical glue is carried by every plane
// that mounts the procedures; the procedures themselves are shared.
package mcxsip

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

// timerF is the non-INVITE transaction timeout, 64*T1 with T1 = 500 ms
// (RFC 3261 §17.1.2.2, Table 4).
const timerF = 64 * 500 * time.Millisecond

// sipTransport implements mcdata.Transport over one UDP SIP socket.
type sipTransport struct {
	tr        *sipstack.SipTransport
	localIP   string
	localPort int
	// server is where Outgoing requests without a Target go (the
	// client's participating function); nil on the server side.
	server  *net.UDPAddr
	mu      sync.Mutex
	pending map[string]chan *sipstack.SipResponse // branch → final response
}

func newSIPTransport(localIP string, localPort int, server *net.UDPAddr) *sipTransport {
	return &sipTransport{localIP: localIP, localPort: localPort, server: server, pending: map[string]chan *sipstack.SipResponse{}}
}

// Send builds the request from an Outgoing, runs one client
// transaction and blocks for its final response or Timer F.
func (p *sipTransport) Send(og mcdata.Outgoing) (int, string, error) {
	addr := p.server
	if og.Target != "" {
		a, err := net.ResolveUDPAddr("udp", og.Target)
		if err != nil {
			return 0, "", fmt.Errorf("target %q: %w", og.Target, err)
		}
		addr = a
	}
	if addr == nil {
		return 0, "", errors.New("outgoing request has no target and no server is configured")
	}
	var req *sipstack.SipRequest
	if og.Dialog != nil {
		req = newInDialogRequest(og.Method, og.RequestURI, og.From, og.To, og.Dialog, p.localIP, p.localPort)
	} else {
		req = newRequest(og.Method, og.RequestURI, og.From, og.To, p.localIP, p.localPort)
	}
	for name, vals := range og.Headers {
		for _, v := range vals {
			req.AddHeader(name, v, false)
		}
	}
	if len(og.Body) > 0 {
		req.SetHeader(sipstack.HdrContentType, og.ContentType)
		req.Body = string(og.Body)
	}
	req.SetHeader(sipstack.HdrContentLength, strconv.Itoa(len(og.Body)))
	branch := viaBranch(req.GetHeader(sipstack.HdrVia))
	ch := make(chan *sipstack.SipResponse, 1)
	p.mu.Lock()
	p.pending[branch] = ch
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pending, branch)
		p.mu.Unlock()
	}()
	txn := sipstack.NewNonInviteClientTxn(req, false, func(r *sipstack.SipRequest) {
		_ = p.tr.SendMessage(r, addr) // the transaction retransmits until Timer F
	})
	defer txn.Stop()
	txn.Fire()
	select {
	case resp := <-ch:
		txn.ReceiveResponse(resp)
		return resp.StatusCode, warningText(resp.GetHeader("Warning")), nil
	case <-time.After(timerF):
		return 0, "", fmt.Errorf("no final response within Timer F (%s) (RFC 3261 §17.1.2.2)", timerF)
	}
}

// OnResponse routes a response to its transaction by the top Via
// branch (RFC 3261 §17.1.3).
func (p *sipTransport) OnResponse(resp *sipstack.SipResponse) {
	if resp.StatusCode < 200 {
		return
	}
	branch := viaBranch(resp.GetHeader(sipstack.HdrVia))
	p.mu.Lock()
	ch := p.pending[branch]
	p.mu.Unlock()
	if ch != nil {
		select {
		case ch <- resp:
		default:
		}
	}
}

func viaBranch(via string) string {
	for _, part := range strings.Split(via, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "branch=") {
			return strings.TrimPrefix(part, "branch=")
		}
	}
	return ""
}

// warningText extracts the quoted warn-text of a Warning header
// (RFC 3261 §20.43: warn-code SP warn-agent SP quoted-string).
func warningText(h string) string {
	if i := strings.Index(h, `"`); i >= 0 {
		if j := strings.LastIndex(h, `"`); j > i {
			return h[i+1 : j]
		}
	}
	return h
}

// toRequest maps an inbound SIP request onto the procedures' view.
func toRequest(req *sipstack.SipRequest, addr *net.UDPAddr) mcdata.Request {
	out := mcdata.Request{Method: req.Method, RequestURI: req.RequestURI, From: mcdata.ExtractURI(req.GetHeader(sipstack.HdrFrom)), To: mcdata.ExtractURI(req.GetHeader(sipstack.HdrTo)),
		Contact: req.GetHeaderValues(sipstack.HdrContact), Expires: req.GetHeader(sipstack.HdrExpires), ContentType: req.GetHeader(sipstack.HdrContentType), Body: []byte(req.Body),
		PAssertedIdentity: mcdata.ExtractURI(req.GetHeader("P-Asserted-Identity")),
		CallID:            req.GetHeader(sipstack.HdrCallID),
		FromTag:           mcdata.HeaderParam(req.GetHeader(sipstack.HdrFrom), "tag"),
		ToTag:             mcdata.HeaderParam(req.GetHeader(sipstack.HdrTo), "tag"),
		CSeq:              cseqNumber(req.GetHeader(sipstack.HdrCSeq)),
		Headers:           map[string][]string{}}
	for name, vals := range req.Headers {
		out.Headers[name] = append([]string(nil), vals...)
	}
	if addr != nil {
		out.Source = addr.String()
	}
	return out
}

// cseqNumber is the sequence number of a CSeq header ("1 MESSAGE").
func cseqNumber(h string) uint32 {
	f := strings.Fields(h)
	if len(f) == 0 {
		return 0
	}
	n, err := strconv.ParseUint(f[0], 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

// toResponse builds the SIP response: mandatory headers echoed
// (RFC 3261 §8.2.6.2), extra headers, and Warning 399 with this node as
// warn-agent (TS 24.282 §4.9; RFC 3261 §20.43).
func toResponse(req *sipstack.SipRequest, r mcdata.Response, warnAgent string) *sipstack.SipResponse {
	resp := &sipstack.SipResponse{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, StatusCode: r.Code, Reason: r.Reason}
	for _, h := range []string{sipstack.HdrVia, sipstack.HdrFrom, sipstack.HdrTo, sipstack.HdrCallID, sipstack.HdrCSeq} {
		for _, v := range req.GetHeaderValues(h) {
			if h == sipstack.HdrTo && r.ToTag != "" && mcdata.HeaderParam(v, "tag") == "" {
				v += ";tag=" + r.ToTag // RFC 3261 §12.1.1: the UAS adds its tag
			}
			resp.AddHeader(h, v, false)
		}
	}
	for name, vals := range r.Headers {
		for _, v := range vals {
			resp.AddHeader(name, v, false)
		}
	}
	if r.Warning != "" {
		resp.SetHeader("Warning", fmt.Sprintf("399 %s %q", warnAgent, r.Warning))
	}
	if len(r.Body) > 0 {
		resp.SetHeader(sipstack.HdrContentType, r.ContentType)
		resp.Body = string(r.Body)
	}
	resp.SetHeader(sipstack.HdrContentLength, strconv.Itoa(len(r.Body)))
	return resp
}

// newRequest builds an out-of-dialog request skeleton (RFC 3261 §8.1.1):
// Request-URI, Via with a branch, From with a tag, To, Call-ID, CSeq and
// Max-Forwards 70 (§8.1.1.6).
func newRequest(method, requestURI, fromURI, toURI, localIP string, localPort int) *sipstack.SipRequest {
	req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: method, RequestURI: requestURI}
	req.SetHeader(sipstack.HdrVia, sipstack.BuildVia("UDP", localIP, localPort, sipstack.GenerateBranch()))
	req.SetHeader(sipstack.HdrFrom, sipstack.BuildFrom("", fromURI, sipstack.GenerateTag()))
	req.SetHeader(sipstack.HdrTo, sipstack.BuildTo("", toURI, ""))
	req.SetHeader(sipstack.HdrCallID, sipstack.GenerateCallID())
	req.SetHeader(sipstack.HdrCSeq, "1 "+method)
	req.SetHeader(sipstack.HdrMaxForwards, "70")
	return req
}

// newInDialogRequest builds a request within an existing dialog
// (RFC 3261 §12.2.1.1): the dialog's Call-ID, the local tag in From,
// the remote tag in To, the next local CSeq, a fresh Via branch.
func newInDialogRequest(method, requestURI, fromURI, toURI string, d *mcdata.Dialog, localIP string, localPort int) *sipstack.SipRequest {
	req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: method, RequestURI: requestURI}
	req.SetHeader(sipstack.HdrVia, sipstack.BuildVia("UDP", localIP, localPort, sipstack.GenerateBranch()))
	req.SetHeader(sipstack.HdrFrom, sipstack.BuildFrom("", fromURI, d.LocalTag))
	req.SetHeader(sipstack.HdrTo, sipstack.BuildTo("", toURI, d.RemoteTag))
	req.SetHeader(sipstack.HdrCallID, d.CallID)
	req.SetHeader(sipstack.HdrCSeq, strconv.FormatUint(uint64(d.CSeq), 10)+" "+method)
	req.SetHeader(sipstack.HdrMaxForwards, "70")
	return req
}
