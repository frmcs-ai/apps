// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import (
	"encoding/json"
	"fmt"
)

// EventKind names the variants of the ObEventType CHOICE (FFFIS
// Annex A). Each value matches the JSON key used when the CHOICE is
// serialised on an SSE "data:" line.
type EventKind string

const (
	EvtOpenSessionFinalAnswer EventKind = "openSessionFinalAnswerNotif"
	EvtIncomingSession        EventKind = "incomingSessionNotif"
	EvtFtdAvl                 EventKind = "ftdAvlNotif"
	EvtFsdAvl                 EventKind = "fsdAvlNotif"
	EvtSessionClosure         EventKind = "sessionClosureNotif"
	EvtUpcomingDeregistration EventKind = "upcomingDeregistrationNotif"
	EvtLocReport              EventKind = "locReportNotif"
)

// ObEventType is the ASN.1 CHOICE carried by each SSE data frame on
// /notifications/{dynamicId}/events. Exactly one variant is set.
// FFFIS §9.11.1.8, Annex A.
//
// LocReport is delivered on the same event stream after the
// application has subscribed to the location channel via
// POST /notifications/{dynamicId}/channels/location (§9.11.3.9).
type ObEventType struct {
	OpenSessionFinalAnswer *OpenSessionFinalAnswerNotifData `json:"openSessionFinalAnswerNotif,omitempty"`
	IncomingSession        *IncomingSessionNotifData        `json:"incomingSessionNotif,omitempty"`
	FtdAvl                 *FtdAvlNotifData                 `json:"ftdAvlNotif,omitempty"`
	FsdAvl                 *FsdAvlNotifData                 `json:"fsdAvlNotif,omitempty"`
	SessionClosure         *SessionClosureNotifData         `json:"sessionClosureNotif,omitempty"`
	UpcomingDeregistration *UpcomingDeregistrationNotifData `json:"upcomingDeregistrationNotif,omitempty"`
	LocReport              *LocReportNotifData              `json:"locReportNotif,omitempty"`
}

// Kind reports which variant is set, or "" if none.
func (e ObEventType) Kind() EventKind {
	switch {
	case e.OpenSessionFinalAnswer != nil:
		return EvtOpenSessionFinalAnswer
	case e.IncomingSession != nil:
		return EvtIncomingSession
	case e.FtdAvl != nil:
		return EvtFtdAvl
	case e.FsdAvl != nil:
		return EvtFsdAvl
	case e.SessionClosure != nil:
		return EvtSessionClosure
	case e.UpcomingDeregistration != nil:
		return EvtUpcomingDeregistration
	case e.LocReport != nil:
		return EvtLocReport
	}
	return ""
}

// Validate enforces the CHOICE invariant (exactly one variant set).
func (e ObEventType) Validate() error {
	n := 0
	if e.OpenSessionFinalAnswer != nil {
		n++
	}
	if e.IncomingSession != nil {
		n++
	}
	if e.FtdAvl != nil {
		n++
	}
	if e.FsdAvl != nil {
		n++
	}
	if e.SessionClosure != nil {
		n++
	}
	if e.UpcomingDeregistration != nil {
		n++
	}
	if e.LocReport != nil {
		n++
	}
	if n != 1 {
		return fmt.Errorf("obapp: ObEventType has %d variants set, want exactly 1", n)
	}
	return nil
}

func (e ObEventType) MarshalJSON() ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	type alias ObEventType
	return json.Marshal(alias(e))
}

// ─────────────────────────────────────────────────────────────
// Notification data structures (Annex A)
// ─────────────────────────────────────────────────────────────

// OpenSessionFinalAnswerNotifData is an ASN.1 CHOICE carrying the
// final answer to a session open request — exactly one of Success,
// Declined, Failed is set. FFFIS §9.11.1.9, Annex A.
type OpenSessionFinalAnswerNotifData struct {
	Success  *OpenSessionFinalAnswerNotifSuccessData  `json:"success,omitempty"`
	Declined *OpenSessionFinalAnswerNotifDeclinedData `json:"declined,omitempty"`
	Failed   *OpenSessionFinalAnswerNotifFailedData   `json:"failed,omitempty"`
}

// OpenSessionFinalAnswerNotifSuccessData: E2E session succeeded.
// FFFIS §9.11.1.9.2, Annex A.
type OpenSessionFinalAnswerNotifSuccessData struct {
	SessionId                SessionId                `json:"sessionId"`
	NextHopIPAddress         NextHopIPAddress         `json:"nextHopIPAddress"`
	DestApplicationIPAddress DestApplicationIPAddress `json:"destApplicationIPAddress"`
}

// OpenSessionFinalAnswerNotifDeclinedData: E2E session declined.
// FFFIS §9.11.1.9.3, Table 9-6 — cause MUST be REMOTE_ENDPOINT_DECLINED.
type OpenSessionFinalAnswerNotifDeclinedData struct {
	SessionId SessionId  `json:"sessionId"`
	Cause     ErrorCause `json:"cause"`
	Detail    string     `json:"detail"`
}

// OpenSessionFinalAnswerNotifFailedData: E2E session failed.
// FFFIS §9.11.1.9.4, Table 9-6 — cause MUST be one of
// MCX_ENDPOINT_NOT_REACHABLE, TERMINATING_APPLICATION_ENDPOINT_NOT_REACHABLE,
// TERMINATING_APPLICATION_NOT_ALLOWED.
type OpenSessionFinalAnswerNotifFailedData struct {
	SessionId SessionId  `json:"sessionId"`
	Cause     ErrorCause `json:"cause"`
	Detail    string     `json:"detail"`
}

// IncomingSessionNotifData notifies the application of an incoming
// (on-board terminated) session request. FFFIS §9.11.1.10.
type IncomingSessionNotifData struct {
	RemoteId              RemoteId              `json:"remoteId"`
	CommunicationCategory CommunicationCategory `json:"communicationCategory"`
	SessionId             SessionId             `json:"sessionId"`
}

// FtdAvlNotifData reports the availability of the FRMCS Transport
// Domain. FFFIS §9.11.1.11 — on-board only. NwTransition distinguishes
// handover/network-transition-induced changes from service failures
// (§9.4.1 row 27).
type FtdAvlNotifData struct {
	FtdAVL       FtdAVL       `json:"ftdAVL"`
	NwTransition NwTransition `json:"nwTransition"`
	// FrmcsDomain is the target PLMN "mcc-mnc" when NwTransition is
	// true. FFFIS §9.4.1 row 29.
	FrmcsDomain string `json:"frmcsDomain,omitempty"`
}

// FsdAvlNotifData reports the availability of the FRMCS Service
// Domain. FFFIS §9.11.1.12.
type FsdAvlNotifData struct {
	FsdAVL       FsdAVL       `json:"fsdAVL"`
	NwTransition NwTransition `json:"nwTransition"`
	FrmcsDomain  string       `json:"frmcsDomain,omitempty"`
}

// SessionClosureNotifData notifies the application that a session has
// been closed. FFFIS §9.11.1.13.
type SessionClosureNotifData struct {
	SessionId         SessionId         `json:"sessionId"`
	SessionOriginator SessionOriginator `json:"sessionOriginator"`
}

// UpcomingDeregistrationNotifData warns of an imminent On-Board FRMCS
// deregistration (e.g. train turnoff). FFFIS §9.11.1.14.
type UpcomingDeregistrationNotifData struct {
	TimeToDeregistration TimerValue `json:"timeToDeregistration"`
}

// LocReportNotifData is the payload delivered on locReport
// subscriptions (§9.11.3.9). Carries GNSS coordinates, timestamp,
// serving cell, and PLMN.
type LocReportNotifData struct {
	SubscriptionId SubscriptionId  `json:"subscriptionId"`
	LocReportType  LocReportType   `json:"locReportType"`
	TimeStamp      string          `json:"timeStamp"`
	FrmcsDomain    string          `json:"frmcsDomain,omitempty"`
	ServingCellId  string          `json:"servingCellId,omitempty"`
	Gnss           GnssInformation `json:"gnssInformation"`
}
