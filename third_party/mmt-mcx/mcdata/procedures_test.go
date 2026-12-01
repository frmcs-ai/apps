// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcdata

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

type fakeTransport struct {
	mu   sync.Mutex
	sent []Outgoing
	code int
}

func (f *fakeTransport) Send(og Outgoing) (int, string, error) {
	f.mu.Lock()
	f.sent = append(f.sent, og)
	f.mu.Unlock()
	return f.code, "", nil
}

func (f *fakeTransport) requests() []Outgoing {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Outgoing(nil), f.sent...)
}

const (
	unit     = "sip:unit-42@police.example.org"
	dispatch = "sip:dispatch-01@police.example.org"
	other    = "sip:unit-43@police.example.org"
	group    = "sip:group.ops@police.example.org"
	psi      = "sip:mcdata@police.example.org"
)

func testServer(t *testing.T, out Transport) *Server {
	t.Helper()
	g := mcgroup.New()
	g.Affiliate(mcxid.MCServiceID(unit), mcxid.MCServiceGroupID(group))
	g.Affiliate(mcxid.MCServiceID(dispatch), mcxid.MCServiceGroupID(group))
	s, err := NewServer(ServerConfig{PSI: psi, MaxSDSBytes: 1000, DefaultExpires: 300 * time.Second, Groups: g}, out)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func register(s *Server, aor, contact, expires string) Response {
	return s.Handle(Request{Method: "REGISTER", RequestURI: psi, From: aor, To: aor, Contact: []string{"<" + contact + ">"}, Expires: expires, Source: "127.0.0.1:5090"})
}

// clientMessage builds what a Client would send for one SDS.
func clientMessage(t *testing.T, from, reqType, target, text string, disp *DispositionRequest, prio *uint) Request {
	t.Helper()
	conv, _ := NewID(nil)
	mid, _ := NewID(nil)
	sig, err := (&SDSSignalling{DateTime: time.Now(), ConversationID: conv, MessageID: mid, DispositionRequest: disp}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	pl, err := (&DataPayload{Payloads: []Payload{{ContentType: ContentText, Data: []byte(text)}}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	params := &Params{RequestType: reqType}
	if prio != nil {
		params.AnyExt = &AnyExt{UserRequestedPriority: prio}
	}
	b := Bodies{Signalling: sig, Payload: pl}
	if reqType == RequestGroupSDS {
		params.RequestURI = URIContent(target)
	} else {
		b.ResourceList, _ = MarshalResourceList(target)
	}
	b.Info, _ = (&Info{Params: params}).Marshal()
	ct, body, err := b.Encode("")
	if err != nil {
		t.Fatal(err)
	}
	return Request{Method: "MESSAGE", RequestURI: psi, From: from, To: psi, ContentType: ct, Body: body}
}

// TestServer_Registrar — RFC 3261 §10.3: bindings with Expires header,
// removal with Expires 0, the locally configured default, and refusal
// of non-IP contacts.
func TestServer_Registrar(t *testing.T) {
	s := testServer(t, &fakeTransport{code: 200})
	resp := register(s, unit, "sip:unit-42@127.0.0.1:5090", "600")
	if resp.Code != 200 || !strings.Contains(resp.Headers["Contact"][0], "expires=600") || len(resp.Headers["Date"]) != 1 {
		t.Fatalf("register: %+v", resp)
	}
	if b := s.Binding(unit); b == nil || b.Target != "127.0.0.1:5090" {
		t.Fatalf("binding: %+v", b)
	}
	resp = register(s, dispatch, "sip:d@127.0.0.1:5091", "")
	if !strings.Contains(resp.Headers["Contact"][0], "expires=300") {
		t.Fatalf("default expires not applied: %+v", resp)
	}
	if resp = register(s, unit, "sip:unit-42@127.0.0.1:5090", "0"); resp.Code != 200 || s.Binding(unit) != nil {
		t.Fatal("Expires 0 must remove the binding")
	}
	if resp = register(s, unit, "sip:unit-42@host.invalid", "60"); resp.Code != 400 {
		t.Fatalf("non-IP contact must be refused: %+v", resp)
	}
	if _, err := NewServer(ServerConfig{PSI: psi, MaxSDSBytes: 1}, &fakeTransport{}); err == nil {
		t.Fatal("missing default expiry must be refused")
	}
}

// TestServer_OneToOneRelay — 202 Accepted to the originator (§9.2.2.4.2
// item 7) and one outgoing MESSAGE to the target's contact carrying the
// §9.2.2.4.1.1 headers and the rewritten mcdata-info.
func TestServer_OneToOneRelay(t *testing.T) {
	out := &fakeTransport{code: 200}
	s := testServer(t, out)
	register(s, unit, "sip:unit-42@127.0.0.1:5090", "600")
	register(s, dispatch, "sip:d@127.0.0.1:5091", "600")
	disp := DispositionDelivery
	prio := uint(4)
	resp := s.Handle(clientMessage(t, unit, RequestOneToOneSDS, dispatch, "Unit 42 on scene", &disp, &prio))
	if resp.Code != 202 {
		t.Fatalf("response %s", resp)
	}
	s.Wait()
	reqs := out.requests()
	if len(reqs) != 1 {
		t.Fatalf("forwarded %d requests", len(reqs))
	}
	fwd := reqs[0]
	if fwd.Method != "MESSAGE" || fwd.RequestURI != "sip:d@127.0.0.1:5091" || fwd.Target != "127.0.0.1:5091" || fwd.From != psi || fwd.To != dispatch ||
		fwd.Headers["P-Asserted-Service"][0] != ICSISDS || !strings.Contains(fwd.Headers["P-Asserted-Identity"][0], psi) || len(fwd.Headers["Accept-Contact"]) != 2 {
		t.Fatalf("forward: %+v", fwd)
	}
	bodies, err := Decode(fwd.ContentType, fwd.Body)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := ParseInfo(bodies.Info)
	if info.Params.RequestURI.URI != dispatch || info.Params.CallingUserID.URI != unit ||
		info.Params.AnyExt.UsedPriority == nil || *info.Params.AnyExt.UsedPriority != 4 || info.Params.AnyExt.UserRequestedPriority != nil {
		t.Fatalf("forward mcdata-info: %+v %+v", info.Params, info.Params.AnyExt)
	}
	if len(bodies.ResourceList) != 0 {
		t.Fatal("resource list must not be copied to the terminating side (item 4)")
	}
	dp, _ := DecodeDataPayload(bodies.Payload)
	if string(dp.Payloads[0].Data) != "Unit 42 on scene" {
		t.Fatal("payload not copied verbatim")
	}
	if s.Snapshot()["pending_dispositions"].(int) != 1 {
		t.Fatal("disposition correlation not stored (item 4)")
	}
}

// TestServer_Refusals — the TS 24.282 refusal ladder with its Warning
// texts.
func TestServer_Refusals(t *testing.T) {
	out := &fakeTransport{code: 200}
	s := testServer(t, out)
	register(s, unit, "sip:unit-42@127.0.0.1:5090", "600")
	register(s, dispatch, "sip:d@127.0.0.1:5091", "600")
	big := strings.Repeat("x", 1000)
	cases := []struct {
		name string
		req  Request
		code int
		warn string
	}{
		{"unknown sender", clientMessage(t, other, RequestOneToOneSDS, dispatch, "hi", nil, nil), 404, "141"},
		{"unknown target", clientMessage(t, unit, RequestOneToOneSDS, other, "hi", nil, nil), 404, "141"},
		{"too big one-to-one", clientMessage(t, unit, RequestOneToOneSDS, dispatch, big, nil, nil), 403, "218"},
		{"too big group", clientMessage(t, unit, RequestGroupSDS, group, big, nil, nil), 403, "217"},
	}
	for _, c := range cases {
		resp := s.Handle(c.req)
		if resp.Code != c.code || !strings.Contains(resp.Warning, c.warn) {
			t.Fatalf("%s: %s, want %d containing %q", c.name, resp, c.code, c.warn)
		}
	}
	register(s, other, "sip:o@127.0.0.1:5092", "600")
	if resp := s.Handle(clientMessage(t, other, RequestGroupSDS, group, "hi", nil, nil)); resp.Code != 403 || !strings.Contains(resp.Warning, "120") {
		t.Fatalf("not affiliated: %s", resp)
	}
	info, _ := (&Info{Params: &Params{RequestType: RequestOneToOneSDS}}).Marshal()
	if resp := s.Handle(Request{Method: "MESSAGE", RequestURI: psi, From: unit, To: psi, ContentType: MIMEInfo, Body: info}); resp.Code != 403 || !strings.Contains(resp.Warning, "199") {
		t.Fatalf("missing bodies: %s", resp)
	}
	if resp := s.Handle(Request{Method: "MESSAGE", RequestURI: psi, From: unit, To: psi}); resp.Code != 403 || !strings.Contains(resp.Warning, "199") {
		t.Fatalf("no body: %s", resp)
	}
	s.Wait()
	if len(out.requests()) != 0 {
		t.Fatal("refusals must not forward")
	}
}

// TestServer_GroupFanOut — affiliated members other than the sender each
// get a MESSAGE with mcdata-calling-group-id (§9.2.2.4.1.1 item 5b).
func TestServer_GroupFanOut(t *testing.T) {
	out := &fakeTransport{code: 200}
	s := testServer(t, out)
	register(s, unit, "sip:unit-42@127.0.0.1:5090", "600")
	register(s, dispatch, "sip:d@127.0.0.1:5091", "600")
	if resp := s.Handle(clientMessage(t, unit, RequestGroupSDS, group, "all units", nil, nil)); resp.Code != 202 {
		t.Fatalf("response %s", resp)
	}
	s.Wait()
	reqs := out.requests()
	if len(reqs) != 1 {
		t.Fatalf("fan-out sent %d", len(reqs))
	}
	bodies, _ := Decode(reqs[0].ContentType, reqs[0].Body)
	info, _ := ParseInfo(bodies.Info)
	if info.Params.CallingGroupID == nil || info.Params.CallingGroupID.URI != group || info.Params.RequestURI.URI != dispatch {
		t.Fatalf("group forward info: %+v", info.Params)
	}
}

// TestClientServer_EndToEnd wires two clients through the server with
// in-memory transports: one-to-one SDS with DELIVERY AND READ, the
// DELIVERED and READ notifications arriving at the originator, and the
// group path.
func TestClientServer_EndToEnd(t *testing.T) {
	var s *Server
	clients := map[string]*Client{}
	var mu sync.Mutex
	// serverTransport delivers server forwards to the client bound at Target.
	contacts := map[string]string{"127.0.0.1:5090": unit, "127.0.0.1:5091": dispatch}
	serverTx := transportFunc(func(og Outgoing) (int, string, error) {
		mu.Lock()
		c := clients[contacts[og.Target]]
		mu.Unlock()
		resp := c.Handle(Request{Method: og.Method, RequestURI: og.RequestURI, From: og.From, To: og.To, ContentType: og.ContentType, Body: og.Body})
		return resp.Code, resp.Warning, nil
	})
	clientTx := transportFunc(func(og Outgoing) (int, string, error) {
		resp := s.Handle(Request{Method: og.Method, RequestURI: og.RequestURI, From: og.From, To: og.To, Contact: og.Headers["Contact"], Expires: first(og.Headers["Expires"]), ContentType: og.ContentType, Body: og.Body})
		return resp.Code, resp.Warning, nil
	})
	s = testServer(t, serverTx)
	for id, port := range map[string]string{unit: "5090", dispatch: "5091"} {
		c, err := NewClient(ClientConfig{MCDataID: id, ClientID: "urn:uuid:" + UserPart(id), PSI: psi, ContactURI: "sip:" + UserPart(id) + "@127.0.0.1:" + port, RegisterExpires: 60, MaxSDSBytes: 1000}, clientTx)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Register(); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		clients[id] = c
		mu.Unlock()
	}
	prio := uint(3)
	rec, err := clients[unit].Send(SendRequest{To: dispatch, Text: "Unit 42 on scene", Disposition: "delivery-and-read", Priority: &prio})
	if err != nil || rec.Code != 202 {
		t.Fatalf("send: %v %+v", err, rec)
	}
	s.Wait()
	inbox := waitFor(t, func() bool { return len(clients[dispatch].Inbox()) == 1 && clients[dispatch].Inbox()[0].DeliveredSent }, clients[dispatch].Inbox)
	m := inbox[0]
	if m.From != unit || m.Text != "Unit 42 on scene" || m.Disposition != "DELIVERY AND READ" || m.UsedPriority == nil || *m.UsedPriority != 3 || m.MessageID != rec.MessageID {
		t.Fatalf("inbox: %+v", m)
	}
	s.Wait()
	if got := clients[unit].Sent()[0].Notification; got != "DELIVERED" {
		t.Fatalf("originator notification %q", got)
	}
	if err := clients[dispatch].MarkRead(m.MessageID); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	if got := clients[unit].Sent()[0].Notification; got != "READ" {
		t.Fatalf("originator notification %q", got)
	}
	if _, err := clients[dispatch].Send(SendRequest{To: group, Group: true, Text: "hold perimeter"}); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	if in := clients[unit].Inbox(); len(in) != 1 || in[0].Group != group {
		t.Fatalf("group delivery: %+v", in)
	}
	if _, err := clients[unit].Send(SendRequest{To: "sip:nobody@police.example.org", Text: "x"}); err == nil || !strings.Contains(err.Error(), "141") {
		t.Fatalf("unknown target: %v", err)
	}
	if _, err := clients[unit].Send(SendRequest{To: dispatch, Text: strings.Repeat("x", 1000)}); err == nil || !strings.Contains(err.Error(), "max-data-size-sds-bytes") {
		t.Fatalf("client size gate: %v", err)
	}
	st := s.Snapshot()["stats"].(map[string]int)
	if st["sds_relayed"] != 2 || st["notifications_relayed"] != 2 || st["forward_200"] != 4 {
		t.Fatalf("server stats: %v", st)
	}
}

type transportFunc func(Outgoing) (int, string, error)

func (f transportFunc) Send(og Outgoing) (int, string, error) { return f(og) }

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func waitFor(t *testing.T, cond func() bool, get func() []InboxMessage) []InboxMessage {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !cond() {
		t.Fatalf("condition not met: %+v", get())
	}
	return get()
}
