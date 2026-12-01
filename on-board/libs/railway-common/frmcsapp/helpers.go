// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"context"
	"time"

	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

// timeNow is a seam for tests that need to stub the clock.
var timeNow = func() time.Time { return time.Now().UTC() }

// routerIncomingHandler is the default OnIncomingSession used by
// dispatch when no service-specific hook is set. It consults the
// Runtime's Router (populated by the service's OnReady) to decide
// accept vs reject per CommunicationCategory.
func routerIncomingHandler(_ context.Context, rt *Runtime, ev *obapp.IncomingSessionNotifData) (obapp.IncomingSessionNotificationResponseData, error) {
	if rt.Router == nil {
		rt.Log.Printf("incoming session rejected (no Router configured): sid=%s cat=%s", ev.SessionId, ev.CommunicationCategory)
		return obapp.Reject(), nil
	}
	if rt.Router.Decide(ev.CommunicationCategory) != PolicyAccept {
		rt.Log.Printf("incoming session rejected (category not accepted): sid=%s cat=%s", ev.SessionId, ev.CommunicationCategory)
		return obapp.Reject(), nil
	}
	rt.Log.Printf("incoming session accepted: sid=%s remote=%s cat=%s", ev.SessionId, ev.RemoteId, ev.CommunicationCategory)
	return obapp.Accept(rt.Router.LocalAppIP), nil
}

// trackOpenFinalAnswer updates the registry state of a pending
// outgoing session in response to its final answer notification.
func trackOpenFinalAnswer(rt *Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
	switch {
	case ev.Success != nil:
		rt.Registry.Update(ev.Success.SessionId, func(e *SessionEntry) {
			e.State = SessionActive
			nh := ev.Success.NextHopIPAddress
			da := ev.Success.DestApplicationIPAddress
			e.NextHopIPAddress = &nh
			e.DestAppIPAddress = &da
		})
	case ev.Failed != nil:
		rt.Registry.Update(ev.Failed.SessionId, func(e *SessionEntry) {
			e.State = SessionFailed
			e.Cause = ev.Failed.Cause
			e.Detail = ev.Failed.Detail
			e.ClosedAt = timeNow()
		})
	case ev.Declined != nil:
		rt.Registry.Update(ev.Declined.SessionId, func(e *SessionEntry) {
			e.State = SessionFailed
			e.Cause = ev.Declined.Cause
			e.Detail = ev.Declined.Detail
			e.ClosedAt = timeNow()
		})
	}
}

// TrackOutgoing adds a newly-opened outgoing session to the registry.
// Services call this right after a successful obapp.Client.OpenSession.
func (rt *Runtime) TrackOutgoing(sessionId obapp.SessionId, remoteId obapp.RemoteId, category obapp.CommunicationCategory) {
	if rt.Registry == nil {
		return
	}
	rt.Registry.Add(SessionEntry{
		SessionId:             sessionId,
		Direction:             SessionOutgoing,
		State:                 SessionPending,
		RemoteId:              remoteId,
		CommunicationCategory: category,
	})
}
