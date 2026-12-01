// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"context"

	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

func defaultOnOpenSessionFinalAnswer(_ context.Context, rt *Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
	switch {
	case ev.Success != nil:
		rt.Log.Printf("outgoing session ok: sid=%s", ev.Success.SessionId)
	case ev.Failed != nil:
		rt.Log.Printf("outgoing session failed: sid=%s cause=%s detail=%s", ev.Failed.SessionId, ev.Failed.Cause, ev.Failed.Detail)
	case ev.Declined != nil:
		rt.Log.Printf("outgoing session declined: sid=%s cause=%s detail=%s", ev.Declined.SessionId, ev.Declined.Cause, ev.Declined.Detail)
	}
}

func defaultOnFtdAvl(_ context.Context, rt *Runtime, ev *obapp.FtdAvlNotifData) {
	rt.Log.Printf("ftd availability: %v (nwTransition=%v domain=%q)", ev.FtdAVL, ev.NwTransition, ev.FrmcsDomain)
}

func defaultOnFsdAvl(_ context.Context, rt *Runtime, ev *obapp.FsdAvlNotifData) {
	rt.Log.Printf("fsd availability: %v (nwTransition=%v domain=%q)", ev.FsdAVL, ev.NwTransition, ev.FrmcsDomain)
}

func defaultOnSessionClosure(_ context.Context, rt *Runtime, ev *obapp.SessionClosureNotifData) {
	rt.Log.Printf("session closed: sid=%s by=%s", ev.SessionId, ev.SessionOriginator)
}

func defaultOnUpcomingDeregistration(_ context.Context, rt *Runtime, ev *obapp.UpcomingDeregistrationNotifData) {
	rt.Log.Printf("upcoming deregistration in %ds", ev.TimeToDeregistration)
}

func defaultOnLocReport(_ context.Context, rt *Runtime, ev *obapp.LocReportNotifData) {
	rt.Log.Printf("location: sub=%s type=%s lat=%.5f lon=%.5f speed=%d cell=%s",
		ev.SubscriptionId, ev.LocReportType, ev.Gnss.Latitude, ev.Gnss.Longitude, ev.Gnss.Speed, ev.ServingCellId)
}
