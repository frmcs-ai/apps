// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"context"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

// Default event handlers — log the event and, for incoming sessions,
// reject with no detail. Services override these by setting the
// corresponding On* field on App.

func defaultOnIncomingSession(_ context.Context, rt *Runtime, ev *tsapp.IncomingSessionNotifData) (tsapp.IncomingSessionNotificationResponseData, error) {
	rt.Log.Printf("incoming session (default reject): sid=%s remote=%s cat=%s", ev.SessionId, ev.RemoteId, ev.CommunicationCategory)
	return tsapp.Reject(), nil
}

func defaultOnOpenSessionFinalAnswer(_ context.Context, rt *Runtime, ev *tsapp.OpenSessionFinalAnswerNotifData) {
	switch {
	case ev.Success != nil:
		rt.Log.Printf("outgoing session ok: sid=%s", ev.Success.SessionId)
	case ev.Failed != nil:
		rt.Log.Printf("outgoing session failed: sid=%s cause=%s detail=%s", ev.Failed.SessionId, ev.Failed.Cause, ev.Failed.Detail)
	case ev.Declined != nil:
		rt.Log.Printf("outgoing session declined: sid=%s cause=%s detail=%s", ev.Declined.SessionId, ev.Declined.Cause, ev.Declined.Detail)
	}
}

func defaultOnFsdAvl(_ context.Context, rt *Runtime, ev *tsapp.FsdAvlNotifData) {
	rt.Log.Printf("fsd availability: %v", ev.FsdAVL)
}

func defaultOnSessionClosure(_ context.Context, rt *Runtime, ev *tsapp.SessionClosureNotifData) {
	rt.Log.Printf("session closed: sid=%s by=%s", ev.SessionId, ev.SessionOriginator)
}

func defaultOnUpcomingDeregistration(_ context.Context, rt *Runtime, ev *tsapp.UpcomingDeregistrationNotifData) {
	rt.Log.Printf("upcoming deregistration in %ds", ev.TimeToDeregistration)
}
