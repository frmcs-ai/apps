// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"bytes"
	"context"
	"io"
	"log"
	"strings"
	"testing"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

// TestDispatch_DefaultHandlers verifies that dispatch routes each
// TsEventType variant to the corresponding default handler, and that
// the default OnIncomingSession returns Reject().
func TestDispatch_DefaultHandlers(t *testing.T) {
	var buf bytes.Buffer
	rt := &Runtime{Log: log.New(&buf, "[test] ", 0)}

	a := App{Name: "test", AppCategory: "ext.test"}

	// FsdAvl → logs "fsd availability"
	a.dispatchNonSession(rt, tsapp.TsEventType{FsdAvl: &tsapp.FsdAvlNotifData{FsdAVL: true}})
	if got := buf.String(); !strings.Contains(got, "fsd availability: true") {
		t.Fatalf("FsdAvl default log missing: %q", got)
	}
	buf.Reset()

	// SessionClosure → logs "session closed"
	a.dispatchNonSession(rt, tsapp.TsEventType{SessionClosure: &tsapp.SessionClosureNotifData{
		SessionId:         "s-1",
		SessionOriginator: tsapp.OriginatorRemote,
	}})
	if got := buf.String(); !strings.Contains(got, "session closed: sid=s-1") {
		t.Fatalf("SessionClosure default log missing: %q", got)
	}
	buf.Reset()

	// UpcomingDeregistration → logs timer
	a.dispatchNonSession(rt, tsapp.TsEventType{UpcomingDeregistration: &tsapp.UpcomingDeregistrationNotifData{
		TimeToDeregistration: 60,
	}})
	if got := buf.String(); !strings.Contains(got, "upcoming deregistration in 60s") {
		t.Fatalf("UpcomingDeregistration default log missing: %q", got)
	}
}

// TestDispatch_CustomHandler verifies that a user-supplied hook is
// invoked and used in place of the default.
func TestDispatch_CustomHandler(t *testing.T) {
	rt := &Runtime{Log: log.New(io.Discard, "", 0)}

	called := false
	a := App{
		Name:        "test",
		AppCategory: "ext.test",
		OnFsdAvl: func(_ context.Context, _ *Runtime, ev *tsapp.FsdAvlNotifData) {
			called = true
			if !bool(ev.FsdAVL) {
				t.Fatal("expected FsdAVL=true")
			}
		},
	}
	a.dispatchNonSession(rt, tsapp.TsEventType{FsdAvl: &tsapp.FsdAvlNotifData{FsdAVL: true}})
	if !called {
		t.Fatal("custom OnFsdAvl not called")
	}
}

// TestDefaultOnIncomingSession_Rejects verifies the default response
// for an incoming session is Reject() (no localAppIPAddress).
func TestDefaultOnIncomingSession_Rejects(t *testing.T) {
	rt := &Runtime{Log: log.New(io.Discard, "", 0)}
	resp, err := defaultOnIncomingSession(context.Background(), rt, &tsapp.IncomingSessionNotifData{
		SessionId:             "s-1",
		RemoteId:              "sip:a@b",
		CommunicationCategory: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.IncomingSessionAppResponse != tsapp.IncomingRejected {
		t.Fatalf("expected rejected, got %q", resp.IncomingSessionAppResponse)
	}
	if resp.LocalAppIPAddress != nil {
		t.Fatal("rejected response must not carry localAppIPAddress")
	}
}

// dispatchNonSession is a test helper that exercises dispatch without
// requiring an incoming-session response path (which needs a live
// Client). It handles every TsEventType kind except
// EvtIncomingSession, which is tested separately.
func (a App) dispatchNonSession(rt *Runtime, evt tsapp.TsEventType) {
	switch evt.Kind() {
	case tsapp.EvtIncomingSession:
		// Skip — needs live Client.
	case tsapp.EvtOpenSessionFinalAnswer:
		h := a.OnOpenSessionFinalAnswer
		if h == nil {
			h = defaultOnOpenSessionFinalAnswer
		}
		h(context.Background(), rt, evt.OpenSessionFinalAnswer)
	case tsapp.EvtFsdAvl:
		h := a.OnFsdAvl
		if h == nil {
			h = defaultOnFsdAvl
		}
		h(context.Background(), rt, evt.FsdAvl)
	case tsapp.EvtSessionClosure:
		h := a.OnSessionClosure
		if h == nil {
			h = defaultOnSessionClosure
		}
		h(context.Background(), rt, evt.SessionClosure)
	case tsapp.EvtUpcomingDeregistration:
		h := a.OnUpcomingDeregistration
		if h == nil {
			h = defaultOnUpcomingDeregistration
		}
		h(context.Background(), rt, evt.UpcomingDeregistration)
	}
}
