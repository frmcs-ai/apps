// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcgms

import (
	"bytes"
	"context"
	"crypto/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-mcx/eccsi"
	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mikey"
	"github.com/makemytechnology/mmt-mcx/sakke"
)

// domain is one KMS domain with keyed users (TS 33.180 5.3).
type domain struct {
	kms    mikey.KMSParams
	sakke  *sakke.NativeProvider
	eccsi  *eccsi.KMSKey
	now    time.Time
	period uint64
}

type user struct {
	uri    string
	signer *eccsi.UserKeyPair
	rsk    []byte
}

func newDomain(t *testing.T) *domain {
	t.Helper()
	secret, err := sakke.GenerateMasterSecret()
	if err != nil {
		t.Fatal(err)
	}
	sp, err := sakke.NewNativeProvider(secret)
	if err != nil {
		t.Fatal(err)
	}
	z, err := sp.PublicKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ek, err := eccsi.GenerateKMSKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)
	d := &domain{kms: mikey.KMSParams{URI: "kms.example.org", KPAK: ek.KPAK, Z: z, KeyPeriod: 2592000, KeyOffset: 0}, sakke: sp, eccsi: ek, now: now}
	d.period, err = mikey.KeyPeriodNo(d.kms.KeyPeriod, d.kms.KeyOffset, mikey.NTPSeconds(now))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *domain) provision(t *testing.T, uri string) user {
	t.Helper()
	uid, err := d.kms.UIDAt(uri, mikey.NTPSeconds(d.now))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := eccsi.IssueUserKey(d.eccsi, uid[:], rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsk, err := d.sakke.IssueRSK(context.Background(), uid[:])
	if err != nil {
		t.Fatal(err)
	}
	return user{uri: uri, signer: signer, rsk: rsk}
}

func (d *domain) sender(u user) *mikey.Sender {
	return &mikey.Sender{URI: u.uri, KMS: d.kms, Signer: u.signer, KEM: d.sakke, RNG: rand.Reader, Now: func() time.Time { return d.now }}
}

func (d *domain) receiver(t *testing.T, u user) *mikey.Receiver {
	t.Helper()
	rc, err := mikey.NewReplayCache(10 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return &mikey.Receiver{URI: u.uri, KMS: d.kms, RSK: u.rsk, RSKPeriod: d.period, KEM: d.sakke,
		ResolveKMS: func(string) (mikey.KMSParams, error) { return d.kms, nil },
		Now:        func() time.Time { return d.now }, MaxClockSkew: 10 * time.Minute, Replay: rc}
}

// loop is an in-memory SIP "network": each endpoint has a handler,
// Outgoing requests become Requests at the target with the dialog
// fields the adapter would fill, and the response goes straight back.
type loop struct {
	mu        sync.Mutex
	endpoints map[string]func(mcdata.Request) mcdata.Response // host:port → handler
	wire      []mcdata.Request
	tags      map[string]string // Call-ID → UAS tag learned from responses
}

func newLoop() *loop { return &loop{endpoints: map[string]func(mcdata.Request) mcdata.Response{}, tags: map[string]string{}} }

type endpoint struct {
	l      *loop
	server string // default target
}

func (e endpoint) Send(og mcdata.Outgoing) (int, string, error) {
	target := og.Target
	if target == "" {
		target = e.server
	}
	e.l.mu.Lock()
	h := e.l.endpoints[target]
	e.l.mu.Unlock()
	if h == nil {
		return 0, "", errNoRoute
	}
	req := mcdata.Request{Method: og.Method, RequestURI: og.RequestURI, From: og.From, To: og.To, ContentType: og.ContentType, Body: og.Body, Headers: map[string][]string{}, Source: "127.0.0.1:1"}
	for k, v := range og.Headers {
		req.Headers[k] = v
		switch strings.ToLower(k) {
		case "contact":
			req.Contact = v
		case "expires":
			req.Expires = v[0]
		case "p-asserted-identity":
			req.PAssertedIdentity = mcdata.ExtractURI(v[0])
		}
	}
	if og.Dialog != nil {
		req.CallID, req.FromTag, req.ToTag, req.CSeq = og.Dialog.CallID, og.Dialog.LocalTag, og.Dialog.RemoteTag, og.Dialog.CSeq
	} else {
		req.CallID, req.FromTag, req.CSeq = "cid-"+og.Method, "ftag", 1
	}
	e.l.mu.Lock()
	e.l.wire = append(e.l.wire, req)
	e.l.mu.Unlock()
	resp := h(req)
	if resp.ToTag != "" {
		e.l.mu.Lock()
		e.l.tags[req.CallID] = resp.ToTag
		e.l.mu.Unlock()
	}
	return resp.Code, resp.Warning, nil
}

type routeErr struct{}

func (routeErr) Error() string { return "no route" }

var errNoRoute = routeErr{}

func TestGMS_GMC_Distribution(t *testing.T) {
	d := newDomain(t)
	const gmsURI = "http://xcap.example.org/org.openmobilealliance.groups/"
	const psi = "sip:gms@mcptt.example.org"
	const root = "http://xcap.example.org/"
	const north = "sip:rec-north@mcptt.example.org"
	const cctv = "sip:cctv@mcptt.example.org"
	gms := d.provision(t, gmsURI)
	bob := d.provision(t, "sip:bob@mcptt.example.org")
	carol := d.provision(t, "sip:carol@mcptt.example.org")
	mallory := d.provision(t, "sip:mallory@mcptt.example.org")

	net := newLoop()
	srvOut := endpoint{l: net}
	srv, err := NewServer(Config{URI: gmsURI, PSI: psi, XCAPRoot: root, Sender: d.sender(gms),
		MemberKMS:   func(string) (mikey.KMSParams, error) { return d.kms, nil },
		AccessToken: TokenNotDeployed, MaxExpires: time.Hour, Now: func() time.Time { return d.now }}, srvOut)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.AddGroup(Group{ID: north, Members: []string{bob.uri, carol.uri}, ProtectMedia: true, Text: "REC north"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.AddGroup(Group{ID: cctv, Members: []string{bob.uri}, ProtectMedia: true, Text: "CCTV"}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	net.endpoints["127.0.0.1:5060"] = func(r mcdata.Request) mcdata.Response { resp, _ := srv.HandleMessage(ctx, r); return resp }

	newClient := func(u user, contact string) *Client {
		c, err := NewClient(ClientConfig{UserID: u.uri, ContactURI: "sip:" + mcdata.UserPart(u.uri) + "@" + contact, PSI: psi, XCAPRoot: root, GMSURI: gmsURI,
			Receiver: d.receiver(t, u), Expires: 30 * time.Minute, Now: func() time.Time { return d.now }}, endpoint{l: net, server: "127.0.0.1:5060"})
		if err != nil {
			t.Fatal(err)
		}
		net.endpoints[contact] = func(r mcdata.Request) mcdata.Response { resp, _ := c.HandleMessage(ctx, r); return resp }
		return c
	}
	bobC := newClient(bob, "127.0.0.1:5070")
	carolC := newClient(carol, "127.0.0.1:5071")

	if err := bobC.Subscribe([]string{north, cctv}); err != nil {
		t.Fatal(err)
	}
	if err := carolC.Subscribe([]string{north}); err != nil {
		t.Fatal(err)
	}
	// The NOTIFY is sent asynchronously after the 200; wait for it.
	waitKeys := func(c *Client, group string) *GroupKey {
		t.Helper()
		for i := 0; i < 200; i++ {
			if k, ok := c.Current(group); ok {
				return k
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s never received a GMK for %s: %v", c.cfg.UserID, group, c.Snapshot())
		return nil
	}
	kb := waitKeys(bobC, north)
	kc := waitKeys(carolC, north)
	kcctv := waitKeys(bobC, cctv)
	if !bytes.Equal(kb.Key, kc.Key) || kb.ID != kc.ID || !bytes.Equal(kb.RAND, kc.RAND) {
		t.Fatal("both members must hold the same GMK / GMK-ID / RAND (E.2.1)")
	}
	if kcctv.ID == kb.ID {
		t.Fatal("distinct groups have distinct GMKs")
	}
	if kb.Text != "REC north" {
		t.Fatalf("key text %q", kb.Text)
	}
	// Wire shape (6.3.13.2.1): SUBSCRIBE with Event xcap-diff, the
	// resource list of GKTPs selectors and the mcptt-info body; NOTIFY
	// in the subscription dialog with an xcap-diff body.
	var sub, notify mcdata.Request
	for _, r := range net.wire {
		if r.Method == "SUBSCRIBE" && sub.Method == "" {
			sub = r
		}
		if r.Method == "NOTIFY" && r.To == bob.uri && notify.Method == "" {
			notify = r
		}
	}
	if sub.Headers["Event"][0] != "xcap-diff" || sub.RequestURI != psi || !strings.Contains(sub.ContentType, "multipart/mixed") {
		t.Fatalf("SUBSCRIBE headers %+v", sub.Headers)
	}
	parts, err := decodeBodies(sub.ContentType, sub.Body)
	if err != nil {
		t.Fatal(err)
	}
	rl, _ := findPart(parts, MIMEResourceLists)
	entries, err := ParseResourceList(rl)
	if err != nil || len(entries) != 2 || entries[0] != GKTPsSelector(north) {
		t.Fatalf("resource list %v %v", entries, err)
	}
	if notify.Headers["Subscription-State"][0][:6] != "active" || notify.CallID != sub.CallID || notify.ToTag != sub.FromTag || notify.FromTag != net.tags[sub.CallID] {
		t.Fatalf("NOTIFY dialog: call %s/%s tags %s/%s vs %s/%s", notify.CallID, sub.CallID, notify.FromTag, notify.ToTag, net.tags[sub.CallID], sub.FromTag)
	}
	_, els, err := ParseXCAPDiff(notify.Body)
	if err != nil || len(els) != 2 {
		t.Fatalf("xcap-diff body: %d elements, %v", len(els), err)
	}
	seen := map[string]bool{}
	for _, e := range els {
		seen[e.Sel] = e.Exists && len(e.Content) > 0
	}
	if !seen[GKTPsSelector(north)] || !seen[GKTPsSelector(cctv)] {
		t.Fatalf("xcap-diff elements %v", seen)
	}

	// Media (7.4.2): Bob's transmit context is recoverable by Carol from
	// the MKI alone.
	tx, _, err := bobC.Transmit(north, 4)
	if err != nil {
		t.Fatal(err)
	}
	rx, err := carolC.Receive(north, 4, tx.MKI)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(tx.MasterKey, rx.MasterKey) {
		t.Fatal("receiver derivation differs from transmitter")
	}
	if _, err := carolC.Receive(cctv, 5, tx.MKI); err == nil {
		t.Fatal("Carol holds no CCTV GMK")
	}

	// Rekey: a second GMK with a later activation becomes current on
	// both members; the old one is still held for the transition.
	d.now = d.now.Add(time.Minute)
	newID, err := srv.Rekey(ctx, north)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if k, _ := bobC.Current(north); k != nil && k.ID == newID {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if k, _ := bobC.Current(north); k.ID != newID {
		t.Fatalf("bob's current GMK %08x, want the rekeyed %08x", uint32(k.ID), uint32(newID))
	}
	if _, ok := bobC.ByID(north, kb.ID); !ok {
		t.Fatal("previous GMK must remain until retired (5.7.1 transition)")
	}
	oldTx, _ := mikey.DeriveGroup(kb.Key, kb.ID.Bytes(), kb.RAND, 4, bob.uri)
	if _, err := carolC.Receive(north, 4, oldTx.MKI); err != nil {
		t.Fatal("old GMK still decrypts during the transition")
	}
	if n, _ := srv.Retire(ctx, north); n != 1 {
		t.Fatalf("retired %d keys, want 1", n)
	}

	// Revocation (5.7.2): the member deletes the GMK.
	if err := srv.Revoke(ctx, north); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, ok := bobC.Current(north); !ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := bobC.Current(north); ok {
		t.Fatal("revoked GMK must be deleted (5.2.4, 5.7.2)")
	}
	if _, ok := bobC.Current(cctv); !ok {
		t.Fatal("the CCTV GMK is untouched")
	}

	// Authorization (6.3.13.3.3 a.2): a non-member is refused with 403.
	malC := newClient(mallory, "127.0.0.1:5072")
	if err := malC.Subscribe([]string{north}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("non-member subscription: %v", err)
	}
	// A NOTIFY forged outside the dialog is refused with 481.
	resp, ok := bobC.HandleMessage(ctx, mcdata.Request{Method: "NOTIFY", CallID: "other", ToTag: "x", Headers: map[string][]string{"Event": {"xcap-diff"}}})
	if !ok || resp.Code != 481 {
		t.Fatalf("forged NOTIFY answered %d", resp.Code)
	}
	// A GKTP signed by another entity is refused (5.7.2 step 2).
	forgedSender := d.sender(mallory)
	kk, _ := bobC.Current(cctv)
	params := &mikey.KeyParameters{KeyType: mikey.KeyTypeGMK, ActivationTime: d.now, GroupIDs: []string{cctv}}
	forged, _, _, err := forgedSender.BuildGroup(ctx, bob.uri, d.kms, kk.Key, kk.ID, kk.RAND, params, false)
	if err != nil {
		t.Fatal(err)
	}
	doc := &Document{GroupID: cctv, GMK: []GKTP{{ID: "f1", Payload: forged}}}
	content, _ := doc.MarshalGKTPs()
	body, _ := MarshalXCAPDiff(root, []DiffElement{{Sel: GKTPsSelector(cctv), Content: content, Exists: true}})
	resp, _ = bobC.HandleMessage(ctx, mcdata.Request{Method: "NOTIFY", CallID: bobC.callID, ToTag: bobC.localTag, FromTag: bobC.remoteTag,
		Headers: map[string][]string{"Event": {"xcap-diff"}, "Subscription-State": {"active;expires=100"}}, ContentType: MIMEXCAPDiff, Body: body})
	if resp.Code != 403 || !strings.Contains(resp.Warning, "server URI") {
		t.Fatalf("forged GKTP answered %d %s", resp.Code, resp.Warning)
	}
	// Unsubscribe / expiry: a terminated subscription is reported.
	snap := srv.Snapshot()
	if snap["notified"].(int) < 4 {
		t.Fatalf("server stats %v", snap)
	}
}

func TestGKTPDocument_Codec(t *testing.T) {
	act := time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)
	doc := &Document{GroupID: "sip:g@x", GMK: []GKTP{{ID: "1", ActivationTime: act, Payload: []byte{1, 2, 3}}, {ID: "2", Payload: []byte{4}}}}
	b, err := doc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `xmlns="urn:oma:xml:poc:list-service"`) || !strings.Contains(string(b), `010203`) || !strings.Contains(string(b), `activationtime="2026-09-03T12:00:00Z"`) {
		t.Fatalf("document %s", b)
	}
	got, err := ParseDocument(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.GroupID != "sip:g@x" || len(got.GMK) != 2 || !got.GMK[0].ActivationTime.Equal(act) || !bytes.Equal(got.GMK[1].Payload, []byte{4}) {
		t.Fatalf("parsed %+v", got)
	}
	if _, err := (&Document{GroupID: "sip:g@x", GMK: []GKTP{{ID: "1", Payload: []byte{1}}, {ID: "1", Payload: []byte{2}}}}).Marshal(); err == nil {
		t.Fatal("duplicate GKTP ids must be refused (7.7.8)")
	}
	mu := strings.Replace(string(b), "<GMK-GKTPs", `<x:foo xmlns:x="urn:x" must-understand="true"/><GMK-GKTPs`, 1)
	if _, err := ParseDocument([]byte(mu)); err == nil {
		t.Fatal("must-understand element must cause the document to be ignored (7.7.8)")
	}
	sel := GKTPsSelector("sip:rec-north@mcptt.example.org")
	if g, err := GroupOfSelector(sel); err != nil || g != "sip:rec-north@mcptt.example.org" {
		t.Fatalf("selector round trip %q %v", g, err)
	}
	if !strings.HasPrefix(sel, "org.3gpp.MCPTT-GKTP/global/byGroupID/sip:rec-north@mcptt.example.org/~~/group/list-service/mgktp:GKTPs?xmlns(") {
		t.Fatalf("selector %s", sel)
	}
	if _, err := GroupOfSelector("org.openmobilealliance.groups/global/byGroupID/x"); err == nil {
		t.Fatal("other AUIDs are not GKTP selectors")
	}
}
