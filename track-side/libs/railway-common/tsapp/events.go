// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import (
	"encoding/json"
	"fmt"
)

// EventKind names the variants of the TsEventType CHOICE
// (FFFIS Annex B.2). Each value matches the JSON key used when the
// CHOICE is serialised.
type EventKind string

const (
	EvtOpenSessionFinalAnswer EventKind = "openSessionFinalAnswerNotif"
	EvtIncomingSession        EventKind = "incomingSessionNotif"
	EvtFsdAvl                 EventKind = "fsdAvlNotif"
	EvtSessionClosure         EventKind = "sessionClosureNotif"
	EvtUpcomingDeregistration EventKind = "upcomingDeregistrationNotif"
)

// TsEventType is the ASN.1 CHOICE carried by each SSE data frame on
// /notifications/{dynamicId}/events. Exactly one variant is set.
// FFFIS §10.9.1.8, Annex B.2.
type TsEventType struct {
	OpenSessionFinalAnswer *OpenSessionFinalAnswerNotifData `json:"openSessionFinalAnswerNotif,omitempty"`
	IncomingSession        *IncomingSessionNotifData        `json:"incomingSessionNotif,omitempty"`
	FsdAvl                 *FsdAvlNotifData                 `json:"fsdAvlNotif,omitempty"`
	SessionClosure         *SessionClosureNotifData         `json:"sessionClosureNotif,omitempty"`
	UpcomingDeregistration *UpcomingDeregistrationNotifData `json:"upcomingDeregistrationNotif,omitempty"`
}

// Kind reports which variant is set, or "" if none.
func (e TsEventType) Kind() EventKind {
	switch {
	case e.OpenSessionFinalAnswer != nil:
		return EvtOpenSessionFinalAnswer
	case e.IncomingSession != nil:
		return EvtIncomingSession
	case e.FsdAvl != nil:
		return EvtFsdAvl
	case e.SessionClosure != nil:
		return EvtSessionClosure
	case e.UpcomingDeregistration != nil:
		return EvtUpcomingDeregistration
	}
	return ""
}

// Validate enforces the CHOICE invariant (exactly one variant set).
func (e TsEventType) Validate() error {
	n := 0
	if e.OpenSessionFinalAnswer != nil {
		n++
	}
	if e.IncomingSession != nil {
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
	if n != 1 {
		return fmt.Errorf("tsapp: TsEventType has %d variants set, want exactly 1", n)
	}
	return nil
}

// ─────────────────────────────────────────────────────────────
// Notification data structures (Annex B.3)
// ─────────────────────────────────────────────────────────────

// OpenSessionFinalAnswerNotifData is an ASN.1 CHOICE carrying the
// final answer to a session open request — exactly one of Success,
// Declined, Failed is set. FFFIS §10.9.1.9, Annex B.3.
type OpenSessionFinalAnswerNotifData struct {
	Success  *OpenSessionFinalAnswerNotifSuccessData  `json:"success,omitempty"`
	Declined *OpenSessionFinalAnswerNotifDeclinedData `json:"declined,omitempty"`
	Failed   *OpenSessionFinalAnswerNotifFailedData   `json:"failed,omitempty"`
}

// OpenSessionFinalAnswerNotifSuccessData: E2E session succeeded.
// FFFIS §10.9.1.9.2, Annex B.3.
type OpenSessionFinalAnswerNotifSuccessData struct {
	SessionId                SessionId                `json:"sessionId"`
	NextHopIPAddress         NextHopIPAddress         `json:"nextHopIPAddress"`
	DestApplicationIPAddress DestApplicationIPAddress `json:"destApplicationIPAddress"`
}

// OpenSessionFinalAnswerNotifDeclinedData: E2E session declined.
// FFFIS §10.9.1.9.3, Table 10-6 — cause MUST be REMOTE_ENDPOINT_DECLINED.
type OpenSessionFinalAnswerNotifDeclinedData struct {
	SessionId SessionId  `json:"sessionId"`
	Cause     ErrorCause `json:"cause"`
	Detail    string     `json:"detail"`
}

// OpenSessionFinalAnswerNotifFailedData: E2E session failed.
// FFFIS §10.9.1.9.4, Table 10-6 — cause MUST be one of
// MCX_ENDPOINT_NOT_REACHABLE, TERMINATING_APPLICATION_ENDPOINT_NOT_REACHABLE,
// TERMINATING_APPLICATION_NOT_ALLOWED.
type OpenSessionFinalAnswerNotifFailedData struct {
	SessionId SessionId  `json:"sessionId"`
	Cause     ErrorCause `json:"cause"`
	Detail    string     `json:"detail"`
}

// IncomingSessionNotifData notifies the application of an incoming
// (trackside-terminated) session request. FFFIS §10.9.1.10.
type IncomingSessionNotifData struct {
	RemoteId              RemoteId              `json:"remoteId"`
	CommunicationCategory CommunicationCategory `json:"communicationCategory"`
	SessionId             SessionId             `json:"sessionId"`
}

// FsdAvlNotifData reports the availability of the FRMCS Service
// Domain. FFFIS §10.9.1.12.
type FsdAvlNotifData struct {
	FsdAVL FsdAVL `json:"fsdAVL"`
}

// SessionClosureNotifData notifies the application that a session has
// been closed. FFFIS §10.9.1.13.
type SessionClosureNotifData struct {
	SessionId         SessionId         `json:"sessionId"`
	SessionOriginator SessionOriginator `json:"sessionOriginator"`
}

// UpcomingDeregistrationNotifData warns of an imminent gateway
// deregistration (e.g. train turnoff). FFFIS §10.9.1.14.
type UpcomingDeregistrationNotifData struct {
	TimeToDeregistration TimerValue `json:"timeToDeregistration"`
}

// MarshalJSON on TsEventType enforces the CHOICE invariant at encode
// time so malformed values don't get shipped.
func (e TsEventType) MarshalJSON() ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	type alias TsEventType
	return json.Marshal(alias(e))
}
