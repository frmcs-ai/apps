// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import (
	"encoding/json"
	"testing"
)

func TestIpAddressChoice(t *testing.T) {
	v4 := V4From(Ipv4Address("10.0.0.1"))
	if err := v4.Validate(); err != nil {
		t.Fatalf("v4 validate: %v", err)
	}
	v6 := V6From(Ipv6Address("2001:db8::1"))
	if err := v6.Validate(); err != nil {
		t.Fatalf("v6 validate: %v", err)
	}
	both := IpAddress{V4: v4.V4, V6: v6.V6}
	if err := both.Validate(); err == nil {
		t.Fatalf("IpAddress with both variants should be invalid")
	}
	if err := (IpAddress{}).Validate(); err == nil {
		t.Fatalf("empty IpAddress should be invalid")
	}
}

func TestIncomingSessionResponseShape(t *testing.T) {
	lai := V4From(Ipv4Address("10.0.0.5"))
	acc := Accept(lai)
	b, err := json.Marshal(acc)
	if err != nil {
		t.Fatalf("marshal accept: %v", err)
	}
	if want := `{"incomingSessionAppResponse":"accepted","localAppIPAddress":{"v4":"10.0.0.5"}}`; string(b) != want {
		t.Fatalf("accept JSON %s ≠ %s", b, want)
	}
	rej := Reject()
	b, err = json.Marshal(rej)
	if err != nil {
		t.Fatalf("marshal reject: %v", err)
	}
	if want := `{"incomingSessionAppResponse":"rejected"}`; string(b) != want {
		t.Fatalf("reject JSON %s ≠ %s", b, want)
	}

	// Hand-crafted malformed values must be rejected by MarshalJSON.
	bad := IncomingSessionNotificationResponseData{IncomingSessionAppResponse: IncomingAccepted}
	if _, err := json.Marshal(bad); err == nil {
		t.Fatalf("accepted without local IP should fail")
	}
	bad = IncomingSessionNotificationResponseData{IncomingSessionAppResponse: IncomingRejected, LocalAppIPAddress: &lai}
	if _, err := json.Marshal(bad); err == nil {
		t.Fatalf("rejected with local IP should fail")
	}
}

func TestObEventTypeChoice(t *testing.T) {
	cases := []struct {
		name  string
		event ObEventType
		kind  EventKind
	}{
		{
			name: "openFinal success",
			event: ObEventType{OpenSessionFinalAnswer: &OpenSessionFinalAnswerNotifData{
				Success: &OpenSessionFinalAnswerNotifSuccessData{
					SessionId:                SessionId("sid-1"),
					NextHopIPAddress:         V4From(Ipv4Address("10.0.0.1")),
					DestApplicationIPAddress: V4From(Ipv4Address("10.0.0.2")),
				},
			}},
			kind: EvtOpenSessionFinalAnswer,
		},
		{
			name: "ftdAvl",
			event: ObEventType{FtdAvl: &FtdAvlNotifData{
				FtdAVL: true, NwTransition: false,
			}},
			kind: EvtFtdAvl,
		},
		{
			name: "locReport",
			event: ObEventType{LocReport: &LocReportNotifData{
				SubscriptionId: SubscriptionId("sub-1"),
				LocReportType:  LocPeriodic,
				TimeStamp:      "2026-04-21T12:00:00Z",
				Gnss:           GnssInformation{Longitude: 2.35, Latitude: 48.85, Speed: 30, Direction: 90},
			}},
			kind: EvtLocReport,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.event.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}
			if c.event.Kind() != c.kind {
				t.Fatalf("Kind %s ≠ %s", c.event.Kind(), c.kind)
			}
			b, err := json.Marshal(c.event)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var round ObEventType
			if err := json.Unmarshal(b, &round); err != nil {
				t.Fatalf("round-trip decode: %v", err)
			}
			if round.Kind() != c.kind {
				t.Fatalf("round-trip Kind %s ≠ %s", round.Kind(), c.kind)
			}
		})
	}

	empty := ObEventType{}
	if err := empty.Validate(); err == nil {
		t.Fatalf("empty event should be invalid")
	}
}

func TestLocNotifReqDataValidate(t *testing.T) {
	p := TimerValue(10)
	d := 500

	cases := []struct {
		name string
		req  LocNotifReqData
		ok   bool
	}{
		{"periodic ok", LocNotifReqData{LocReportType: LocPeriodic, Period: &p}, true},
		{"periodic missing period", LocNotifReqData{LocReportType: LocPeriodic}, false},
		{"distance ok", LocNotifReqData{LocReportType: LocDistanceTravelled, Distance: &d}, true},
		{"distance missing", LocNotifReqData{LocReportType: LocDistanceTravelled}, false},
		{"cellChange ok", LocNotifReqData{LocReportType: LocCellChange}, true},
		{"unknown type", LocNotifReqData{LocReportType: "oops"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.req.Validate()
			if (got == nil) != c.ok {
				t.Fatalf("validate ok=%v err=%v", c.ok, got)
			}
		})
	}
}

func TestConfigValidate(t *testing.T) {
	// Missing everything — should fail.
	var c Config
	if err := c.Validate(); err == nil {
		t.Fatalf("empty config should fail")
	}
	// HTTPS required.
	c = Config{APIRoot: "http://10.0.0.1"}
	if err := c.Validate(); err == nil {
		t.Fatalf("non-https should fail")
	}
}

func TestAPIErrorIs(t *testing.T) {
	err := &APIError{HTTPStatus: 401, Data: ErrorData{Cause: ErrorUnregistered}}
	if !IsAPIError(err, ErrorUnregistered) {
		t.Fatalf("expected match for UNREGISTERED")
	}
	if IsAPIError(err, ErrorNotFound) {
		t.Fatalf("unexpected match for NOT_FOUND")
	}
	if IsAPIError(nil, ErrorUnregistered) {
		t.Fatalf("nil should not match")
	}
}
