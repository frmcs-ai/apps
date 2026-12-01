// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// newTestClient builds a Client pointed at an httptest server,
// bypassing the TLS/mTLS validation required by NewClient. For tests
// only.
func newTestClient(t *testing.T, handler http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := &Client{
		http:       srv.Client(),
		sseHTTP:    srv.Client(),
		apiVersion: DefaultAPIVersion,
		apiRoot:    srv.URL,
	}
	return c, srv
}

// ─────────────────────────────────────────────────────────────
// Type / JSON round-trip tests
// ─────────────────────────────────────────────────────────────

func TestRegisterData_JSON(t *testing.T) {
	in := RegisterData{
		AppCategory: AppATO,
		StaticId:    "ato-trackside-01",
		// CouplingMode omitted → DEFAULT loose per ASN.1 default
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"appCategory":"ato","staticId":"ato-trackside-01"}`; got != want {
		t.Fatalf("RegisterData json\n got  %s\n want %s", got, want)
	}

	// CouplingMode set — must emit.
	in.CouplingMode = CouplingTight
	b, _ = json.Marshal(in)
	if got, want := string(b), `{"appCategory":"ato","staticId":"ato-trackside-01","couplingMode":"tight"}`; got != want {
		t.Fatalf("RegisterData json with coupling\n got  %s\n want %s", got, want)
	}
}

func TestIpAddress_CHOICE(t *testing.T) {
	cases := []struct {
		name string
		ip   IpAddress
		json string
		ok   bool
	}{
		{"v4", V4From("10.0.0.1"), `{"v4":"10.0.0.1"}`, true},
		{"v6", V6From("fe80::1"), `{"v6":"fe80::1"}`, true},
		{"both", IpAddress{V4: ptr(Ipv4Address("1.1.1.1")), V6: ptr(Ipv6Address("::1"))}, "", false},
		{"neither", IpAddress{}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.ok {
				b, err := json.Marshal(tc.ip)
				if err != nil {
					t.Fatal(err)
				}
				if string(b) != tc.json {
					t.Fatalf("json: got %s want %s", b, tc.json)
				}
				if err := tc.ip.Validate(); err != nil {
					t.Fatalf("valid: %v", err)
				}
			} else if err := tc.ip.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestTsEventType_CHOICE(t *testing.T) {
	var raw = `{"incomingSessionNotif":{"remoteId":"sip:a@b","communicationCategory":"voice-high","sessionId":"4210f20b-23e6-4354-bb1a-be4e0bc56f57"}}`
	var evt TsEventType
	if err := json.Unmarshal([]byte(raw), &evt); err != nil {
		t.Fatal(err)
	}
	if evt.Kind() != EvtIncomingSession {
		t.Fatalf("Kind: got %q want %q", evt.Kind(), EvtIncomingSession)
	}
	if evt.IncomingSession.SessionId != "4210f20b-23e6-4354-bb1a-be4e0bc56f57" {
		t.Fatalf("SessionId: got %q", evt.IncomingSession.SessionId)
	}

	// Two variants set → validation error
	bad := TsEventType{
		IncomingSession: &IncomingSessionNotifData{},
		FsdAvl:          &FsdAvlNotifData{},
	}
	if _, err := json.Marshal(bad); err == nil {
		t.Fatal("expected validation error on multi-variant CHOICE")
	}
}

func TestIncomingSessionResponse_WithComponents(t *testing.T) {
	accepted := Accept(V4From("10.0.0.42"))
	b, err := json.Marshal(accepted)
	if err != nil {
		t.Fatalf("accepted marshal: %v", err)
	}
	if !strings.Contains(string(b), `"localAppIPAddress":{"v4":"10.0.0.42"}`) {
		t.Fatalf("accepted must carry localAppIPAddress; got %s", b)
	}

	rejected := Reject()
	b, err = json.Marshal(rejected)
	if err != nil {
		t.Fatalf("rejected marshal: %v", err)
	}
	if strings.Contains(string(b), "localAppIPAddress") {
		t.Fatalf("rejected must NOT carry localAppIPAddress; got %s", b)
	}

	// Inconsistent: rejected + address → Marshal fails via Validate.
	bad := IncomingSessionNotificationResponseData{
		IncomingSessionAppResponse: IncomingRejected,
		LocalAppIPAddress:          ptrIP(V4From("1.2.3.4")),
	}
	if _, err := json.Marshal(bad); err == nil {
		t.Fatal("expected validation error on rejected+addr")
	}
}

// ─────────────────────────────────────────────────────────────
// URI construction
// ─────────────────────────────────────────────────────────────

func TestClient_Endpoint(t *testing.T) {
	c := &Client{apiRoot: "https://10.0.0.1", apiVersion: "v0.1"}
	cases := []struct {
		got, want string
	}{
		{c.versionsEndpoint(), "https://10.0.0.1/tsapp/versions"},
		{c.endpoint("registrations"), "https://10.0.0.1/tsapp/v0.1/registrations"},
		{c.endpoint("registrations", "abc-123"), "https://10.0.0.1/tsapp/v0.1/registrations/abc-123"},
		{c.endpoint("sessions", "d1", "s1"), "https://10.0.0.1/tsapp/v0.1/sessions/d1/s1"},
		{c.endpoint("notifications", "d1", "events"), "https://10.0.0.1/tsapp/v0.1/notifications/d1/events"},
		{c.endpoint("keepalive", "d1"), "https://10.0.0.1/tsapp/v0.1/keepalive/d1"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("endpoint:\n got  %s\n want %s", tc.got, tc.want)
		}
	}
}

// ─────────────────────────────────────────────────────────────
// HTTP flows (against httptest)
// ─────────────────────────────────────────────────────────────

func TestRegister_Success(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/tsapp/v0.1/registrations" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Fatalf("Content-Type: %q", got)
		}
		var body RegisterData
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.AppCategory != AppATO {
			t.Fatalf("appCategory: %q", body.AppCategory)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", "/tsapp/v0.1/registrations/4210f20b-23e6-4354-bb1a-be4e0bc56f57")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(RegisteredData{DynamicId: "4210f20b-23e6-4354-bb1a-be4e0bc56f57"})
	}))

	out, err := c.Register(context.Background(), RegisterData{AppCategory: AppATO, StaticId: "ato-ts"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if out.DynamicId != "4210f20b-23e6-4354-bb1a-be4e0bc56f57" {
		t.Fatalf("DynamicId: %q", out.DynamicId)
	}
}

func TestRegister_400_APIError(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(ErrorData{
			URIResource: "/tsapp/v0.1/registrations",
			Cause:       ErrorIllFormedRequest,
			Detail:      "missing staticId",
		})
	}))
	_, err := c.Register(context.Background(), RegisterData{AppCategory: AppATO})
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsAPIError(err, ErrorIllFormedRequest) {
		t.Fatalf("expected ILL_FORMED_REQUEST, got %v", err)
	}
	ae, _ := err.(*APIError)
	if ae.HTTPStatus != 400 {
		t.Fatalf("HTTPStatus: %d", ae.HTTPStatus)
	}
}

func TestListAPIVersions(t *testing.T) {
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tsapp/versions" {
			t.Fatalf("path: %q", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(ApiVersionsData{
			SupportedVersionsList: []ApiVersion{"v0.1", "v1.0"},
		})
	}))
	out, err := c.ListAPIVersions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.SupportedVersionsList, ApiVersionList{"v0.1", "v1.0"}) {
		t.Fatalf("versions: %v", out.SupportedVersionsList)
	}
}

func TestSession_OpenCloseList(t *testing.T) {
	const dyn, sid = "d-1", "s-1"
	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/tsapp/v0.1/sessions/"+dyn:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(TSSessionOpenedData{SessionId: sid})
		case r.Method == "GET" && r.URL.Path == "/tsapp/v0.1/sessions/"+dyn:
			_ = json.NewEncoder(w).Encode(SessionsListData{
				{SessionId: sid, SessionStatusData: SessionStatusData{SessionOriginator: OriginatorLocal, CommunicationCategory: "voice", RemoteId: "sip:b@x"}},
			})
		case r.Method == "DELETE" && r.URL.Path == "/tsapp/v0.1/sessions/"+dyn+"/"+sid:
			w.WriteHeader(http.StatusNoContent)
			_ = json.NewEncoder(w).Encode(SessionClosedData{SessionOriginator: OriginatorLocal})
		default:
			t.Fatalf("unexpected: %s %s", r.Method, r.URL.Path)
		}
	}))

	opened, err := c.OpenSession(context.Background(), dyn, TSSessionOpenData{
		LocalAppIPAddress:     V4From("10.0.0.5"),
		CommunicationCategory: "voice-high",
		Recipient:             Recipient{RemoteId: "sip:b@x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if opened.SessionId != sid {
		t.Fatalf("sessionId: %q", opened.SessionId)
	}

	list, err := c.ListSessions(context.Background(), dyn)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].SessionId != sid {
		t.Fatalf("list: %+v", list)
	}

	if _, err := c.CloseSession(context.Background(), dyn, sid); err != nil {
		t.Fatal(err)
	}
}

// ─────────────────────────────────────────────────────────────
// SSE parsing
// ─────────────────────────────────────────────────────────────

func TestEventStream_Parse(t *testing.T) {
	const dyn = "d-1"
	const stream = "" +
		":keepalive\n" +
		"\n" +
		`data: {"incomingSessionNotif":{"remoteId":"sip:a@b","communicationCategory":"data","sessionId":"s-1"}}` + "\n" +
		"\n" +
		`data: {"fsdAvlNotif":{"fsdAVL":true}}` + "\n" +
		"\n" +
		`data: {"upcomingDeregistrationNotif":{"timeToDeregistration":120}}` + "\n" +
		"\n"

	c, _ := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tsapp/v0.1/notifications/"+dyn+"/events" {
			t.Fatalf("path: %q", r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "text/event-stream" {
			t.Fatalf("Accept: %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.Copy(w, strings.NewReader(stream))
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	es, err := c.SubscribeEventStream(ctx, dyn)
	if err != nil {
		t.Fatal(err)
	}
	defer es.Close()

	want := []EventKind{EvtIncomingSession, EvtFsdAvl, EvtUpcomingDeregistration}
	for i, kind := range want {
		select {
		case evt, ok := <-es.Events():
			if !ok {
				t.Fatalf("event %d: channel closed early (err=%v)", i, es.Err())
			}
			if evt.Kind() != kind {
				t.Fatalf("event %d: kind %q want %q", i, evt.Kind(), kind)
			}
		case <-ctx.Done():
			t.Fatalf("event %d: timeout", i)
		}
	}
}

// ─────────────────────────────────────────────────────────────
// helpers
// ─────────────────────────────────────────────────────────────

func ptr[T any](v T) *T       { return &v }
func ptrIP(ip IpAddress) *IpAddress {
	return &ip
}

// Ensure the Session struct exposes enough for a caller to drive the
// Local Binding without reaching into unexported fields.
var _ = fmt.Sprintf // keep fmt imported if future tests need it
