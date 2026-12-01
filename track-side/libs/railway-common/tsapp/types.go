// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import (
	"encoding/json"
	"fmt"
)

// ─────────────────────────────────────────────────────────────
// B.1 Basic Data Types
// ─────────────────────────────────────────────────────────────

// Uuid is a UUID v4 as defined in IETF RFC 4122. FFFIS Annex B.1.
type Uuid string

// ApiVersion is "v{MAJOR}.{MINOR}" per FFFIS §10.4.
type ApiVersion string

// Uri is an RFC 3986 URI, 3..256 bytes. FFFIS Annex B.1.
type Uri string

// Ipv4Address is a dotted-decimal IPv4 per RFC 1166. FFFIS Annex B.1.
type Ipv4Address string

// Ipv6Address is an RFC 5952 (clause 4) IPv6. FFFIS Annex B.1.
type Ipv6Address string

// IpAddress is an ASN.1 CHOICE { v4, v6 } — exactly one field set.
// FFFIS Annex B.1.
type IpAddress struct {
	V4 *Ipv4Address `json:"v4,omitempty"`
	V6 *Ipv6Address `json:"v6,omitempty"`
}

// V4From / V6From are constructors for the CHOICE variants.
func V4From(addr Ipv4Address) IpAddress { return IpAddress{V4: &addr} }
func V6From(addr Ipv6Address) IpAddress { return IpAddress{V6: &addr} }

// Validate enforces the CHOICE invariant (exactly one variant set).
func (ip IpAddress) Validate() error {
	switch {
	case ip.V4 != nil && ip.V6 != nil:
		return fmt.Errorf("tsapp: IpAddress has both v4 and v6 set")
	case ip.V4 == nil && ip.V6 == nil:
		return fmt.Errorf("tsapp: IpAddress has neither v4 nor v6 set")
	}
	return nil
}

// ─────────────────────────────────────────────────────────────
// B.2 TSapp parameters
// ─────────────────────────────────────────────────────────────

// AppCategory is the category of a trackside application.
// FFFIS §10.2.1, Annex B.2. Pattern: "etcs|ato|vas|tcms|ext\..*".
// Non-standardised categories must be prefixed "ext.".
type AppCategory string

const (
	AppETCS AppCategory = "etcs"
	AppATO  AppCategory = "ato"
	AppVAS  AppCategory = "vas"
	AppTCMS AppCategory = "tcms"
)

// StaticId uniquely identifies a trackside application within the
// scope of an FRMCS Trackside Gateway. FFFIS §10.2.1.
type StaticId string

// DynamicId is the dynamic UUIDv4 identifier assigned to an
// application instance at registration. FFFIS §10.2.1.
type DynamicId = Uuid

// TimerValue is a duration 0..300 seconds. FFFIS Annex B.2.
type TimerValue int

// ApiVersionList is a set of ApiVersion. FFFIS Annex B.2.
type ApiVersionList []ApiVersion

// CouplingMode selects tight- vs loose-coupled access mode.
// FFFIS §1.4; Annex B.2.
type CouplingMode string

const (
	CouplingTight CouplingMode = "tight"
	CouplingLoose CouplingMode = "loose"
)

// SessionStatus is the outcome of an E2E session setup.
// FFFIS Annex B.2.
type SessionStatus string

const (
	SessionSucceeded SessionStatus = "succeeded"
	SessionFailed    SessionStatus = "failed"
	SessionDeclined  SessionStatus = "declined"
)

// SessionId identifies a session within the scope of the Trackside
// Gateway per dynamicId. FFFIS §10.2.1 (UUIDv4).
type SessionId = Uuid

// RemoteId is the address of the remote application party.
// FFFIS Annex B.2.
type RemoteId = Uri

// NextHopIPAddress is the Trackside Gateway's local next-hop IP.
// FFFIS Annex B.2.
type NextHopIPAddress = IpAddress

// DestApplicationIPAddress is the destination application endpoint IP.
// FFFIS Annex B.2.
type DestApplicationIPAddress = IpAddress

// CommunicationCategory selects the QoS / communication profile.
// FFFIS §10.2.1.
type CommunicationCategory string

// LocalAppIPAddress is the local application IP used for U-plane.
// FFFIS Annex B.2.
type LocalAppIPAddress = IpAddress

// SessionOriginator records who initiated a session. FFFIS Annex B.2.
type SessionOriginator string

const (
	OriginatorLocal  SessionOriginator = "localApplication"
	OriginatorRemote SessionOriginator = "remoteApplication"
)

// FsdAVL — FRMCS Service Domain availability. FFFIS Annex B.2.
type FsdAVL bool

// Recipient wraps the remote address of a session request.
// FFFIS Annex B.2.
type Recipient struct {
	RemoteId RemoteId `json:"remoteId"`
}

// IncomingSessionAppResponse is the app's answer to an incoming
// session notification. FFFIS Annex B.2.
type IncomingSessionAppResponse string

const (
	IncomingAccepted IncomingSessionAppResponse = "accepted"
	IncomingRejected IncomingSessionAppResponse = "rejected"
)

// ─────────────────────────────────────────────────────────────
// B.3 Message body data structures
// ─────────────────────────────────────────────────────────────

// ApiVersionsData is the body of the GET /versions response
// (FFFIS §10.7.3).
type ApiVersionsData struct {
	SupportedVersionsList ApiVersionList `json:"supportedVersionsList"`
}

// RegisterData is the body of POST /registrations (FFFIS §10.8.1.3).
// CouplingMode is optional with DEFAULT loose per the ASN.1 default.
type RegisterData struct {
	AppCategory  AppCategory  `json:"appCategory"`
	StaticId     StaticId     `json:"staticId"`
	CouplingMode CouplingMode `json:"couplingMode,omitempty"`
}

// RegisteredData is the 201 response to POST /registrations
// (FFFIS §10.8.1.5).
type RegisteredData struct {
	DynamicId DynamicId `json:"dynamicId"`
}

// TSSessionOpenData is the body of POST /sessions/{dynamicId}
// (FFFIS §10.10.1.3).
type TSSessionOpenData struct {
	LocalAppIPAddress     LocalAppIPAddress     `json:"localAppIPAddress"`
	CommunicationCategory CommunicationCategory `json:"communicationCategory"`
	Recipient             Recipient             `json:"recipient"`
}

// TSSessionOpenedData is the 201 response to POST /sessions/{dynamicId}
// (FFFIS §10.10.1.5).
type TSSessionOpenedData struct {
	SessionId SessionId `json:"sessionId"`
}

// SessionStatusData is the GET /sessions/{dynamicId}/{sessionId}
// response body (FFFIS §10.10.2.2, Annex B.3).
//
// The FFFIS WITH COMPONENTS constraint means: when SessionOriginator
// is localApplication, NextHopIPAddress + DestApplicationIPAddress
// are PRESENT and LocalAppIPAddress is ABSENT. When remoteApplication,
// the reverse.
type SessionStatusData struct {
	SessionOriginator        SessionOriginator         `json:"sessionOriginator"`
	CommunicationCategory    CommunicationCategory     `json:"communicationCategory"`
	RemoteId                 RemoteId                  `json:"remoteId"`
	NextHopIPAddress         *NextHopIPAddress         `json:"nextHopIPAddress,omitempty"`
	DestApplicationIPAddress *DestApplicationIPAddress `json:"destApplicationIPAddress,omitempty"`
	LocalAppIPAddress        *LocalAppIPAddress        `json:"localAppIPAddress,omitempty"`
}

// StatusPerSessionId is an entry in SessionsListData.
// FFFIS Annex B.3.
type StatusPerSessionId struct {
	SessionId         SessionId         `json:"sessionId"`
	SessionStatusData SessionStatusData `json:"sessionStatusData"`
}

// SessionsListData is the GET /sessions/{dynamicId} response
// (FFFIS §10.10.3.2, Annex B.3 — SET OF StatusPerSessionId).
type SessionsListData []StatusPerSessionId

// SessionClosedData is the 204 response to DELETE
// /sessions/{dynamicId}/{sessionId} (FFFIS §10.10.4.2).
type SessionClosedData struct {
	SessionOriginator SessionOriginator `json:"sessionOriginator"`
}

// IncomingSessionNotificationResponseData is the PUT body for
// /sessions/{dynamicId}/{sessionId} (FFFIS §10.10.5.1, Annex B.3).
//
// Per the FFFIS WITH COMPONENTS constraint: LocalAppIPAddress MUST be
// PRESENT when accepted and MUST be ABSENT when rejected. Use the
// Accept / Reject constructors to build the correctly-shaped value.
type IncomingSessionNotificationResponseData struct {
	IncomingSessionAppResponse IncomingSessionAppResponse `json:"incomingSessionAppResponse"`
	LocalAppIPAddress          *LocalAppIPAddress         `json:"localAppIPAddress,omitempty"`
}

// Accept builds an IncomingSessionNotificationResponseData for the
// "accepted" branch with a required LocalAppIPAddress.
func Accept(localAppIP LocalAppIPAddress) IncomingSessionNotificationResponseData {
	return IncomingSessionNotificationResponseData{
		IncomingSessionAppResponse: IncomingAccepted,
		LocalAppIPAddress:          &localAppIP,
	}
}

// Reject builds an IncomingSessionNotificationResponseData for the
// "rejected" branch. LocalAppIPAddress is absent by construction.
func Reject() IncomingSessionNotificationResponseData {
	return IncomingSessionNotificationResponseData{
		IncomingSessionAppResponse: IncomingRejected,
	}
}

// Validate enforces the FFFIS WITH COMPONENTS constraint.
func (r IncomingSessionNotificationResponseData) Validate() error {
	switch r.IncomingSessionAppResponse {
	case IncomingAccepted:
		if r.LocalAppIPAddress == nil {
			return fmt.Errorf("tsapp: accepted response requires localAppIPAddress")
		}
	case IncomingRejected:
		if r.LocalAppIPAddress != nil {
			return fmt.Errorf("tsapp: rejected response must not include localAppIPAddress")
		}
	default:
		return fmt.Errorf("tsapp: invalid IncomingSessionAppResponse %q", r.IncomingSessionAppResponse)
	}
	return nil
}

// Force JSON to omit empty LocalAppIPAddress when rejecting — the
// default ",omitempty" on the pointer already covers it, but the
// MarshalJSON hook also runs Validate so malformed values never ship.
func (r IncomingSessionNotificationResponseData) MarshalJSON() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	type alias IncomingSessionNotificationResponseData
	return json.Marshal(alias(r))
}
