// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcdata

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// Server is the participating and controlling MCData functions of
// TS 24.282 collapsed into one for standalone SDS over the signalling
// control plane (§9.2.2.3.1 originating participating, §9.2.2.4.2
// controlling with the outgoing request of §9.2.2.4.1.1) and
// disposition-notification relay (§12.2.2). Without an IMS core it
// also plays the SIP registrar (RFC 3261 §10.3) whose bindings stand
// in for the MCData ID ↔ public identity binding of §7.3.
type Server struct {
	cfg ServerConfig
	out Transport
	now func() time.Time

	mu           sync.Mutex
	regs         map[string]*Binding
	stats        map[string]int
	recent       []map[string]any
	dispositions map[string]string // conversation|message → originator (§9.2.2.4.2 item 4)
	wg           sync.WaitGroup
}

// ServerConfig carries the configured values the procedures depend on.
type ServerConfig struct {
	// PSI is the server's public service identity (§9.2.2.4.1.1 item 7).
	PSI string
	// MaxSDSBytes is <max-data-size-sds-bytes> of the MCData service
	// configuration document (TS 24.484; §11.1 items 3 and 5).
	MaxSDSBytes int
	// DefaultExpires is the locally configured registration lifetime
	// used when a REGISTER carries none (RFC 3261 §10.3 item 7).
	DefaultExpires time.Duration
	// Groups holds affiliations for group SDS (§9.2.2.4.2 items 6j/6k).
	Groups *mcgroup.Registry
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Log receives one line per event; nil disables.
	Log func(format string, args ...any)
}

// Binding is one address-of-record ↔ contact registration.
type Binding struct {
	AoR     string
	Contact string
	Target  string // host:port of the contact
	Expires time.Time
}

// NewServer validates the configuration and builds a server.
func NewServer(cfg ServerConfig, out Transport) (*Server, error) {
	if cfg.PSI == "" {
		return nil, fmt.Errorf("mcdata: server PSI is required (TS 24.282 §9.2.2.4.1.1 item 7)")
	}
	if cfg.MaxSDSBytes <= 0 {
		return nil, fmt.Errorf("mcdata: max-data-size-sds-bytes is required (TS 24.484; TS 24.282 §11.1)")
	}
	if cfg.DefaultExpires <= 0 {
		return nil, fmt.Errorf("mcdata: registration default expiry is required (RFC 3261 §10.3 item 7)")
	}
	if cfg.Groups == nil {
		cfg.Groups = mcgroup.New()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = func(string, ...any) {}
	}
	if out == nil {
		return nil, fmt.Errorf("mcdata: server transport is required")
	}
	return &Server{cfg: cfg, out: out, now: cfg.Now, regs: map[string]*Binding{}, stats: map[string]int{}, dispositions: map[string]string{}}, nil
}

func (s *Server) count(k string) {
	s.mu.Lock()
	s.stats[k]++
	s.mu.Unlock()
}

func (s *Server) record(ev map[string]any) {
	s.mu.Lock()
	ev["at"] = s.now().UTC().Format(time.RFC3339Nano)
	s.recent = append(s.recent, ev)
	if len(s.recent) > 64 {
		s.recent = s.recent[len(s.recent)-64:]
	}
	s.mu.Unlock()
}

func (s *Server) refuse(req Request, code int, reason, warning string) Response {
	s.count("refused")
	s.record(map[string]any{"event": "refused", "method": req.Method, "from": req.From, "code": code, "warning": warning})
	s.cfg.Log("refused %s from %s: %d %s (%s)", req.Method, req.From, code, reason, warning)
	return Response{Code: code, Reason: reason, Warning: warning}
}

// Handle runs one request through the procedures.
func (s *Server) Handle(req Request) Response {
	switch req.Method {
	case "REGISTER":
		return s.handleRegister(req)
	case "MESSAGE":
		return s.handleMessage(req)
	case "OPTIONS":
		return Response{Code: 200, Reason: "OK"}
	default:
		return s.refuse(req, 405, "Method Not Allowed", "")
	}
}

// Wait blocks until every forward dispatched so far has completed.
func (s *Server) Wait() { s.wg.Wait() }

// ── registrar (RFC 3261 §10.3) ───────────────────────────────────────────

func (s *Server) handleRegister(req Request) Response {
	aor := req.To
	if aor == "" {
		return s.refuse(req, 400, "Bad Request", "REGISTER without To address-of-record (RFC 3261 §10.3 item 5)")
	}
	if len(req.Contact) == 0 {
		// A REGISTER without Contact queries the bindings (§10.3 items 6/8).
		resp := Response{Code: 200, Reason: "OK", Headers: map[string][]string{}}
		if b := s.Binding(aor); b != nil {
			resp.Headers["Contact"] = []string{fmt.Sprintf("<%s>;expires=%d", b.Contact, int(b.Expires.Sub(s.now()).Seconds()))}
		}
		return resp
	}
	if len(req.Contact) != 1 {
		return s.refuse(req, 400, "Bad Request", "one Contact per MCData client binding")
	}
	contact := ExtractURI(req.Contact[0])
	target, err := ContactHostPort(contact)
	if err != nil {
		return s.refuse(req, 400, "Bad Request", "Contact: "+err.Error())
	}
	var expires time.Duration
	switch {
	case HeaderParam(req.Contact[0], "expires") != "":
		n, err := strconv.Atoi(HeaderParam(req.Contact[0], "expires"))
		if err != nil || n < 0 {
			return s.refuse(req, 400, "Bad Request", "Contact expires parameter")
		}
		expires = time.Duration(n) * time.Second
	case req.Expires != "":
		n, err := strconv.Atoi(strings.TrimSpace(req.Expires))
		if err != nil || n < 0 {
			return s.refuse(req, 400, "Bad Request", "Expires header")
		}
		expires = time.Duration(n) * time.Second
	default:
		expires = s.cfg.DefaultExpires // §10.3 item 7: locally configured
	}
	s.mu.Lock()
	if expires == 0 {
		delete(s.regs, aor)
	} else {
		s.regs[aor] = &Binding{AoR: aor, Contact: contact, Target: target, Expires: s.now().Add(expires)}
	}
	s.mu.Unlock()
	s.count("registrations")
	s.record(map[string]any{"event": "register", "aor": aor, "contact": contact, "expires_s": int(expires.Seconds()), "source": req.Source})
	s.cfg.Log("REGISTER %s -> %s (expires %ds)", aor, contact, int(expires.Seconds()))
	resp := Response{Code: 200, Reason: "OK", Headers: map[string][]string{"Date": {s.now().UTC().Format(time.RFC1123)}}} // §10.3 item 8
	if expires > 0 {
		resp.Headers["Contact"] = []string{fmt.Sprintf("<%s>;expires=%d", contact, int(expires.Seconds()))}
	}
	return resp
}

// Binding returns the live binding of an MCData ID, or nil.
func (s *Server) Binding(id string) *Binding {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.regs[id]
	if b == nil || !b.Expires.After(s.now()) {
		return nil
	}
	cp := *b
	return &cp
}

// Expire drops bindings past their lifetime.
func (s *Server) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, b := range s.regs {
		if !b.Expires.After(s.now()) {
			delete(s.regs, k)
		}
	}
}

// ── MESSAGE: participating + controlling function ───────────────────────

// Warning texts of TS 24.282 §4.9 used by the SDS procedures.
const (
	WarnUserUnknown   = "141 user unknown to the participating function"                                            // §9.2.2.3.1 item 3, §12.2.2.1 item 3
	WarnBodiesMissing = "199 expected MIME bodies not in the request"                                               // §9.2.2.4.2 item 2
	WarnNoTarget      = "204 unable to determine targeted user for one-to-one SDS"                                  // §9.2.2.4.2 item 5b i
	WarnSizeOneToOne  = "218 user not authorised for one-to-one SDS communications due to message size"             // §9.2.2.4.2 item 5a
	WarnSizeGroup     = "217 user not authorised for SDS communications on this group identity due to message size" // item 6i iii
	WarnNotAffiliated = "120 user is not affiliated to this group"                                                  // item 6j
	WarnNoMembers     = "198 no users are affiliated to this group"                                                 // item 6k ii
	WarnMikeyAuth     = "136 authentication of the MIKEY-SAKKE I_MESSAGE failed"                                    // §9.2.2.2.2 item 3d
)

func (s *Server) handleMessage(req Request) Response {
	s.count("messages")
	// §9.2.2.3.1 items 2–3: the originating MCData ID comes from the
	// asserted identity's binding; here the registrar binding of the
	// From URI (no IMS core asserts identities on this plane).
	if s.Binding(req.From) == nil {
		return s.refuse(req, 404, "Not Found", WarnUserUnknown)
	}
	if len(req.Body) == 0 {
		return s.refuse(req, 403, "Forbidden", WarnBodiesMissing)
	}
	bodies, err := Decode(req.ContentType, req.Body)
	if err != nil {
		return s.refuse(req, 400, "Bad Request", err.Error())
	}
	if err := bodies.ValidateNotification(); err != nil {
		return s.refuse(req, 403, "Forbidden", WarnBodiesMissing)
	}
	info, err := ParseInfo(bodies.Info)
	if err != nil {
		return s.refuse(req, 400, "Bad Request", err.Error())
	}
	msgType, err := PeekType(bodies.Signalling)
	if err != nil {
		return s.refuse(req, 400, "Bad Request", err.Error())
	}
	switch msgType {
	case TypeSDSSignallingPayload:
		return s.handleSDS(req, info, bodies)
	case TypeSDSNotification:
		return s.handleNotification(req, info, bodies)
	default:
		return s.refuse(req, 403, "Forbidden", fmt.Sprintf("MCData message type %#02x is not a standalone SDS or SDS notification (TS 24.282 Table 15.2.2-1)", msgType))
	}
}

// PayloadSize is the size the §11.1 message-size checks compare against
// <max-data-size-sds-bytes>: the octets of every Payload IE's contents.
func PayloadSize(dp *DataPayload) int {
	n := 0
	for _, p := range dp.Payloads {
		n += 1 + len(p.Data)
	}
	for _, p := range dp.ProtectedPayloads {
		n += len(p)
	}
	return n
}

func (s *Server) handleSDS(req Request, info *Info, bodies *Bodies) Response {
	if err := bodies.Validate(); err != nil {
		return s.refuse(req, 403, "Forbidden", WarnBodiesMissing)
	}
	sig, err := DecodeSDSSignalling(bodies.Signalling)
	if err != nil {
		return s.refuse(req, 400, "Bad Request", err.Error())
	}
	dp, err := DecodeDataPayload(bodies.Payload)
	if err != nil {
		return s.refuse(req, 400, "Bad Request", err.Error())
	}
	sender := req.From
	if sig.DispositionRequest != nil {
		// Item 4: keep Conversation ID + Message ID for correlation.
		s.mu.Lock()
		s.dispositions[sig.ConversationID.String()+"|"+sig.MessageID.String()] = sender
		s.mu.Unlock()
	}
	size := PayloadSize(dp)
	var targets []string
	var group string
	switch info.Params.RequestType {
	case RequestOneToOneSDS:
		if size > s.cfg.MaxSDSBytes { // §11.1 item 3
			return s.refuse(req, 403, "Forbidden", WarnSizeOneToOne)
		}
		uris, err := ParseResourceList(bodies.ResourceList)
		if err != nil || len(uris) != 1 {
			return s.refuse(req, 403, "Forbidden", WarnNoTarget)
		}
		targets = uris
	case RequestGroupSDS:
		if info.Params.RequestURI == nil || info.Params.RequestURI.URI == "" {
			return s.refuse(req, 403, "Forbidden", "mcdata-request-uri must carry the MCData group identity (TS 24.282 §9.2.2.3.1 item 4a ii)")
		}
		group = info.Params.RequestURI.URI
		gid := mcxid.MCServiceGroupID(group)
		if !s.cfg.Groups.IsAffiliated(mcxid.MCServiceID(sender), gid) { // item 6j
			return s.refuse(req, 403, "Forbidden", WarnNotAffiliated)
		}
		if size > s.cfg.MaxSDSBytes { // §11.1 item 5 via item 6i iii
			return s.refuse(req, 403, "Forbidden", WarnSizeGroup)
		}
		for _, m := range s.cfg.Groups.Members(gid) { // item 6k i, §6.3.4
			if string(m) != sender {
				targets = append(targets, string(m))
			}
		}
		if len(targets) == 0 { // item 6k ii
			return s.refuse(req, 403, "Forbidden", WarnNoMembers)
		}
	default:
		return s.refuse(req, 403, "Forbidden", fmt.Sprintf("request-type %q is not one-to-one-sds or group-sds", info.Params.RequestType))
	}
	fwd := forwardInfo(info, sender, group)
	dispatched := 0
	for _, t := range targets {
		b := s.Binding(t)
		if b == nil {
			if info.Params.RequestType == RequestOneToOneSDS {
				return s.refuse(req, 404, "Not Found", WarnUserUnknown)
			}
			s.cfg.Log("group %s member %s has no binding; skipped", group, t)
			s.count("skipped_unbound")
			continue
		}
		s.dispatch(b, t, fwd, bodies)
		dispatched++
	}
	s.count("sds_relayed")
	s.record(map[string]any{"event": "sds", "from": sender, "type": info.Params.RequestType, "group": group, "targets": targets, "dispatched": dispatched,
		"conversation_id": sig.ConversationID.String(), "message_id": sig.MessageID.String(), "payload_bytes": size, "disposition": dispositionName(sig.DispositionRequest)})
	s.cfg.Log("SDS %s from %s -> %v (%d bytes)", info.Params.RequestType, sender, targets, size)
	// Items 7–8: 202 Accepted toward the originating side.
	return Response{Code: 202, Reason: "Accepted"}
}

func dispositionName(d *DispositionRequest) string {
	if d == nil {
		return ""
	}
	return d.String()
}

// handleNotification relays an SDS NOTIFICATION to the MCData user named
// in the resource list (§12.2.1.1 item 3; §12.2.2.1).
func (s *Server) handleNotification(req Request, info *Info, bodies *Bodies) Response {
	n, err := DecodeSDSNotification(bodies.Signalling)
	if err != nil {
		return s.refuse(req, 400, "Bad Request", err.Error())
	}
	uris, err := ParseResourceList(bodies.ResourceList)
	if err != nil || len(uris) != 1 {
		return s.refuse(req, 403, "Forbidden", WarnNoTarget)
	}
	b := s.Binding(uris[0])
	if b == nil {
		return s.refuse(req, 404, "Not Found", WarnUserUnknown)
	}
	group := ""
	if info.Params.CallingGroupID != nil {
		group = info.Params.CallingGroupID.URI
	}
	s.dispatch(b, uris[0], forwardInfo(info, req.From, group), bodies)
	s.count("notifications_relayed")
	s.record(map[string]any{"event": "notification", "from": req.From, "to": uris[0], "type": n.Type.String(), "message_id": n.MessageID.String()})
	s.cfg.Log("SDS NOTIFICATION %s from %s -> %s", n.Type, req.From, uris[0])
	// RFC 3428 §7: 202 Accepted = accepted for processing, delivery pending.
	return Response{Code: 202, Reason: "Accepted"}
}

// forwardInfo derives the mcdata-info of the outgoing request
// (§9.2.2.3.1: add mcdata-calling-user-id; §9.2.2.4.1.1 item 5:
// mcdata-calling-group-id for group SDS, used-priority replaces
// user-requested-priority).
func forwardInfo(in *Info, sender, group string) *Info {
	p := *in.Params
	p.CallingUserID = URIContent(sender)
	if group != "" {
		p.CallingGroupID = URIContent(group)
	}
	if p.AnyExt != nil && p.AnyExt.UserRequestedPriority != nil {
		ext := *p.AnyExt
		ext.UsedPriority = ext.UserRequestedPriority
		ext.UserRequestedPriority = nil
		p.AnyExt = &ext
	}
	return &Info{Params: &p}
}

// dispatch sends the outgoing MESSAGE of §9.2.2.4.1.1 to one terminating
// client and records its final response.
func (s *Server) dispatch(b *Binding, target string, info *Info, in *Bodies) {
	p := *info.Params
	p.RequestURI = URIContent(target) // item 5a
	infoXML, err := (&Info{Params: &p}).Marshal()
	if err != nil {
		s.cfg.Log("dispatch to %s: %v", target, err)
		return
	}
	out := Bodies{Info: infoXML, Signalling: in.Signalling, Payload: in.Payload, Mikey: in.Mikey} // item 4
	ct, body, err := out.Encode("")
	if err != nil {
		s.cfg.Log("dispatch to %s: %v", target, err)
		return
	}
	og := Outgoing{Method: "MESSAGE", RequestURI: b.Contact, From: s.cfg.PSI, To: target, Target: b.Target, // items 6, 7
		Headers: ServerHeaders(s.cfg.PSI), ContentType: ct, Body: body} // items 2, 3, 7, 8
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		code, warning, err := s.out.Send(og)
		if err != nil {
			s.count("forward_timeouts")
			s.record(map[string]any{"event": "forward-timeout", "to": target, "error": err.Error()})
			s.cfg.Log("forward to %s: %v", target, err)
			return
		}
		s.count(fmt.Sprintf("forward_%d", code))
		s.record(map[string]any{"event": "forwarded", "to": target, "code": code, "warning": warning})
	}()
}

// Snapshot is the operator view of the server.
func (s *Server) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	regs := map[string]any{}
	for k, b := range s.regs {
		regs[k] = map[string]any{"contact": b.Contact, "expires": b.Expires.UTC().Format(time.RFC3339)}
	}
	stats := map[string]int{}
	for k, v := range s.stats {
		stats[k] = v
	}
	return map[string]any{"psi": s.cfg.PSI, "bindings": regs, "stats": stats, "recent": append([]map[string]any(nil), s.recent...),
		"max_data_size_sds_bytes": s.cfg.MaxSDSBytes, "pending_dispositions": len(s.dispositions)}
}
