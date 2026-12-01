// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// fakeCSE is a stand-in mmt-m2m server that records every request and
// answers with mmt-m2m-shaped responses. Enough surface to drive
// EnsureAE, DiscoverContainers, CreateSubscription, and the full
// Bridge bootstrap path.
type fakeCSE struct {
	t   *testing.T
	mu  sync.Mutex
	req []recordedReq
	// state
	aeExists           bool
	aeOnSecondCreate   bool // when true, first POST 201, second POST 409
	containers         []string
	subscriptionsByCNT map[string][]string
	containerLabels    map[string][]string
}

type recordedReq struct {
	Method string
	Path   string
	Query  string
	Type   int // ty=N from Content-Type
	Body   map[string]any
}

func newFakeCSE(t *testing.T) *fakeCSE {
	return &fakeCSE{
		t:                  t,
		subscriptionsByCNT: map[string][]string{},
		containerLabels:    map[string][]string{},
	}
}

func (f *fakeCSE) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Body != nil {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			_ = json.Unmarshal(b, &body)
		}
		ty := parseTy(r.Header.Get("Content-Type"))
		f.mu.Lock()
		f.req = append(f.req, recordedReq{
			Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Type: ty, Body: body,
		})
		f.mu.Unlock()

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/id-in" && ty == 2:
			f.handleAECreate(w, body)
		case r.Method == http.MethodGet && r.URL.Path == "/id-in/frmcs-bridge":
			f.handleAEGet(w)
		case r.Method == http.MethodGet && strings.Contains(r.URL.RawQuery, "fu=1") && strings.Contains(r.URL.RawQuery, "ty=3"):
			f.handleDiscover(w)
		case r.Method == http.MethodPost && ty == 23:
			f.handleSubCreate(w, r.URL.Path, body)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/id-in/"):
			f.handleContainerGet(w, r.URL.Path)
		default:
			http.Error(w, "fake CSE: no route for "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	})
}

func (f *fakeCSE) handleAECreate(w http.ResponseWriter, body map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.aeExists && f.aeOnSecondCreate {
		http.Error(w, "exists", http.StatusConflict)
		return
	}
	f.aeExists = true
	w.Header().Set("X-M2M-Origin", "Cae-frmcs-bridge")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"m2m:ae": map[string]any{
			"rn":  body["m2m:ae"].(map[string]any)["rn"],
			"aei": "Cae-frmcs-bridge",
			"ri":  "ri-ae-frmcs-bridge",
		},
	})
}

func (f *fakeCSE) handleAEGet(w http.ResponseWriter) {
	w.Header().Set("X-M2M-Origin", "Cae-frmcs-bridge")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"m2m:ae": map[string]any{"rn": "frmcs-bridge", "aei": "Cae-frmcs-bridge", "ri": "ri-ae-frmcs-bridge"},
	})
}

func (f *fakeCSE) handleDiscover(w http.ResponseWriter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	uris := make([]any, 0, len(f.containers))
	for _, c := range f.containers {
		uris = append(uris, "/id-in/"+c)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"m2m:uril": uris})
}

func (f *fakeCSE) handleContainerGet(w http.ResponseWriter, path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rel := strings.TrimPrefix(path, "/id-in/")
	labels, ok := f.containerLabels[rel]
	if !ok {
		labels = []string{}
	}
	lbl := make([]any, len(labels))
	for i, l := range labels {
		lbl[i] = l
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"m2m:cnt": map[string]any{"rn": lastSegment(rel), "ri": "ri-" + rel, "lbl": lbl},
	})
}

func (f *fakeCSE) handleSubCreate(w http.ResponseWriter, path string, body map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parent := strings.TrimPrefix(path, "/id-in/")
	sub := body["m2m:sub"].(map[string]any)
	rn := sub["rn"].(string)
	for _, existing := range f.subscriptionsByCNT[parent] {
		if existing == rn {
			http.Error(w, "exists", http.StatusConflict)
			return
		}
	}
	f.subscriptionsByCNT[parent] = append(f.subscriptionsByCNT[parent], rn)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"m2m:sub": map[string]any{"rn": rn, "ri": "ri-sub-" + rn, "pi": "ri-" + parent},
	})
}

func parseTy(ct string) int {
	for _, part := range strings.Split(ct, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "ty=") {
			var n int
			_, _ = fmtSscanf(part, "ty=%d", &n)
			return n
		}
	}
	return 0
}

func lastSegment(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// fmtSscanf is a one-liner stand-in so we don't add fmt to import list.
func fmtSscanf(s, format string, n *int) (int, error) {
	// We only ever call this for "ty=%d".
	if !strings.HasPrefix(s, "ty=") {
		return 0, nil
	}
	v := s[len("ty="):]
	parsed := 0
	for _, r := range v {
		if r < '0' || r > '9' {
			break
		}
		parsed = parsed*10 + int(r-'0')
	}
	*n = parsed
	return 1, nil
}

// --- tests -----------------------------------------------------------

func TestEnsureAE_Create(t *testing.T) {
	cse := newFakeCSE(t)
	ts := httptest.NewServer(cse.handler())
	defer ts.Close()
	c := NewM2MClient(M2MConfig{
		BaseURL: ts.URL, CSEBase: "id-in", Origin: "frmcs-bridge", Logger: testLog(),
	})
	aei, err := c.EnsureAE(context.Background(), "frmcs-bridge", "N.mmt.frmcs-bridge")
	if err != nil {
		t.Fatal(err)
	}
	if aei != "Cae-frmcs-bridge" {
		t.Fatalf("aei = %q", aei)
	}
	if c.Origin() != "Cae-frmcs-bridge" {
		t.Fatalf("origin not rebound to AEI: %q", c.Origin())
	}
}

func TestEnsureAE_AlreadyExists(t *testing.T) {
	cse := newFakeCSE(t)
	cse.aeExists = true
	cse.aeOnSecondCreate = true
	ts := httptest.NewServer(cse.handler())
	defer ts.Close()
	c := NewM2MClient(M2MConfig{BaseURL: ts.URL, CSEBase: "id-in", Origin: "frmcs-bridge", Logger: testLog()})
	if _, err := c.EnsureAE(context.Background(), "frmcs-bridge", "N.mmt.frmcs-bridge"); err != nil {
		t.Fatal(err)
	}
	// Second call must succeed via GET fallback after 409.
	if _, err := c.EnsureAE(context.Background(), "frmcs-bridge", "N.mmt.frmcs-bridge"); err != nil {
		t.Fatalf("idempotent EnsureAE: %v", err)
	}
}

func TestExtractAEIFlatResponse(t *testing.T) {
	resp := &http.Response{
		Header: http.Header{},
		Body:   io.NopCloser(strings.NewReader(`{"rn":"frmcs-bridge","aei":"CAE_flat"}`)),
	}
	if got := extractAEI(resp); got != "CAE_flat" {
		t.Fatalf("flat response aei = %q", got)
	}
}

func TestGetContainerLabelsFlatResponse(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"rn":"status","ty":3,"lbl":["section=S12","depot=south"]}`)
	}))
	defer ts.Close()
	c := NewM2MClient(M2MConfig{BaseURL: ts.URL, CSEBase: "id-in", Origin: "frmcs-bridge", Logger: testLog()})
	got, err := c.GetContainerLabels(context.Background(), "wayside/points/P42/status")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "section=S12" || got[1] != "depot=south" {
		t.Fatalf("flat response labels = %#v", got)
	}
}

func TestDiscoverContainers(t *testing.T) {
	cse := newFakeCSE(t)
	cse.containers = []string{
		"wayside/hotbox/site-1/temp",
		"wayside/hotbox/site-2/temp",
		"wayside/hotbox/site-1/humidity",
	}
	ts := httptest.NewServer(cse.handler())
	defer ts.Close()
	c := NewM2MClient(M2MConfig{BaseURL: ts.URL, CSEBase: "id-in", Origin: "frmcs-bridge", Logger: testLog()})

	got, err := c.DiscoverContainers(context.Background(), "wayside/hotbox")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d containers, want 3: %+v", len(got), got)
	}
}

func TestCreateSubscription(t *testing.T) {
	cse := newFakeCSE(t)
	ts := httptest.NewServer(cse.handler())
	defer ts.Close()
	c := NewM2MClient(M2MConfig{BaseURL: ts.URL, CSEBase: "id-in", Origin: "frmcs-bridge", Logger: testLog()})

	sub, err := c.CreateSubscription(context.Background(), "wayside/hotbox/site-1/temp", "sub-1", "http://localhost:9090/notify")
	if err != nil {
		t.Fatal(err)
	}
	if sub == nil || sub.Path == "" {
		t.Fatalf("missing sub path: %+v", sub)
	}
	if sub.RI == "" {
		t.Errorf("missing sub ri")
	}
	// Idempotent: second call 409, returns synthesised path.
	sub2, err := c.CreateSubscription(context.Background(), "wayside/hotbox/site-1/temp", "sub-1", "http://localhost:9090/notify")
	if err != nil {
		t.Fatal(err)
	}
	if sub2.Path != sub.Path {
		t.Fatalf("idempotent path mismatch: %q vs %q", sub2.Path, sub.Path)
	}
}

func TestParseNotification(t *testing.T) {
	raw := map[string]any{
		"m2m:sgn": map[string]any{
			"sur": "/id-in/wayside/hotbox/site-42/temp/sub-1",
			"nev": map[string]any{
				"net": 3.0,
				"rep": map[string]any{
					"m2m:cin": map[string]any{
						"ri":  "CI-001",
						"con": map[string]any{"celsius": 118.0},
					},
				},
			},
		},
	}
	ev, ok := parseNotification(raw)
	if !ok {
		t.Fatal("expected ok")
	}
	if ev.SubscriptionRef != "/id-in/wayside/hotbox/site-42/temp/sub-1" {
		t.Errorf("sur = %q", ev.SubscriptionRef)
	}
	if ev.NetCode != 3 {
		t.Errorf("net = %d", ev.NetCode)
	}
	if ev.ResourceType != "m2m:cin" {
		t.Errorf("rt = %q", ev.ResourceType)
	}
}

// End-to-end test: bring up a fake CSE, bring up a fake downstream
// "advisory-messaging", run Bridge.Run(initial pass), POST a fake
// notification at the bridge's notify endpoint, assert the downstream
// received the rendered body.
func TestBridgeEndToEnd(t *testing.T) {
	cse := newFakeCSE(t)
	cse.containers = []string{"wayside/hotbox/site-42/temp"}
	cse.containerLabels["wayside/hotbox/site-42/temp"] = []string{"section=S12", "depot=south"}
	cseSrv := httptest.NewServer(cse.handler())
	defer cseSrv.Close()

	type downstreamCall struct {
		Body map[string]any
		Path string
	}
	downstreamCh := make(chan downstreamCall, 1)
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		downstreamCh <- downstreamCall{Path: r.URL.Path, Body: body}
		w.WriteHeader(http.StatusOK)
	}))
	defer downstream.Close()

	rules := &RuleSet{Rules: []Rule{{
		Name: "hot-box-critical",
		Source: Source{
			ContainerPattern: "wayside/hotbox/+site/temp",
			AllOf:            []Condition{{Path: "con.celsius", Op: "gt", Value: 110.0}},
		},
		Action: Action{
			Service:  "advisory-messaging",
			Endpoint: "/advisory",
			Body: map[string]any{
				"kind":    "critical",
				"text":    "Hot axle at {{.match.site}} ({{.con.celsius}} C)",
				"targets": []any{"fa:section-{{.labels.section}}"},
			},
		},
	}}}
	for i := range rules.Rules {
		_ = rules.Rules[i].normalise()
	}

	logger := testLog()
	m2m := NewM2MClient(M2MConfig{BaseURL: cseSrv.URL, CSEBase: "id-in", Origin: "frmcs-bridge", Logger: logger})
	fanout := NewFanout(map[string]string{"advisory-messaging": downstream.URL}, logger)

	br := NewBridge(BridgeConfig{
		Rules:              rules,
		M2M:                m2m,
		Fanout:             fanout,
		AEResourceName:     "frmcs-bridge",
		AEAppID:            "N.mmt.frmcs-bridge",
		NotifyPublicURL:    "http://localhost:0/notify",
		SubscriptionPrefix: "frmcs",
		RediscoverInterval: 0,
		Logger:             logger,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Bootstrap + initial discovery only (RediscoverInterval=0 keeps Run blocking until ctx done).
	if err := br.bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	if err := br.discoverAndSubscribe(ctx); err != nil {
		t.Fatal(err)
	}
	if br.subscriptionCount() != 1 {
		t.Fatalf("expected 1 subscription, got %d", br.subscriptionCount())
	}

	// Resolve the recorded subscription path to use as sur.
	br.mu.RLock()
	var subPath string
	for k := range br.subs {
		subPath = k
		break
	}
	br.mu.RUnlock()

	notif := NotificationEvent{
		SubscriptionRef: subPath,
		NetCode:         3,
		Resource: map[string]any{
			"ri":  "CI-001",
			"con": map[string]any{"celsius": 118.0},
		},
		ResourceType: "m2m:cin",
	}
	if err := br.OnNotification(ctx, notif); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-downstreamCh:
		if got.Path != "/advisory" {
			t.Errorf("downstream path = %q", got.Path)
		}
		if got.Body["kind"] != "critical" {
			t.Errorf("body.kind = %v", got.Body["kind"])
		}
		if got.Body["text"] != "Hot axle at site-42 (118 C)" {
			t.Errorf("body.text = %q", got.Body["text"])
		}
		targets, _ := got.Body["targets"].([]any)
		if len(targets) != 1 || targets[0] != "fa:section-S12" {
			t.Errorf("body.targets = %v", targets)
		}
	case <-ctx.Done():
		t.Fatal("downstream did not receive call")
	}

	snap := br.Snapshot(true)
	if snap.Notifications != 1 || snap.Matched != 1 || snap.DispatchOK != 1 {
		t.Errorf("snapshot counters off: %+v", snap)
	}
}

func testLog() *log.Logger {
	if testing.Verbose() {
		return log.New(os.Stderr, "[test] ", log.LstdFlags)
	}
	return log.New(io.Discard, "", 0)
}
