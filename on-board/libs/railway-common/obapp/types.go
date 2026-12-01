// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import (
	"encoding/json"
	"fmt"
)

// ─────────────────────────────────────────────────────────────
// A.1 / Table 9-2 Basic Data Types
// ─────────────────────────────────────────────────────────────

// Uuid is a UUID v4 as defined in IETF RFC 4122. FFFIS Table 9-2.
type Uuid string

// ApiVersion is "v{MAJOR}.{MINOR}" per FFFIS §9.6.
type ApiVersion string

// Uri is an RFC 3986 URI, 3..256 bytes. FFFIS Table 9-2.
type Uri string

// Ipv4Address is a dotted-decimal IPv4 per RFC 1166. FFFIS Table 9-2.
type Ipv4Address string

// Ipv6Address is an RFC 5952 (clause 4) IPv6. FFFIS Table 9-2.
type Ipv6Address string

// IpAddress is an ASN.1 CHOICE { v4, v6 } — exactly one field set.
// FFFIS Annex A.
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
		return fmt.Errorf("obapp: IpAddress has both v4 and v6 set")
	case ip.V4 == nil && ip.V6 == nil:
		return fmt.Errorf("obapp: IpAddress has neither v4 nor v6 set")
	}
	return nil
}

// ─────────────────────────────────────────────────────────────
// A.2 / Table 9-1 OBAPP parameters
// ─────────────────────────────────────────────────────────────

// AppCategory is the category of an on-board application. FFFIS §9.4,
// Annex A. Pattern: "etcs|ato|vas|tcms|ext\..*". Non-standardised
// categories MUST be prefixed "ext." (§9.4.6).
type AppCategory string

const (
	AppETCS AppCategory = "etcs"
	AppATO  AppCategory = "ato"
	AppVAS  AppCategory = "vas"
	AppTCMS AppCategory = "tcms"
)

// StaticId uniquely identifies an on-board application within the
// scope of the On-Board FRMCS (§9.4.7).
type StaticId string

// DynamicId is the dynamic UUIDv4 identifier assigned to an
// application instance at registration. FFFIS §9.4.4.
type DynamicId = Uuid

// SubscriptionId is allocated by On-Board FRMCS and uniquely
// identifies a notification subscription per dynamicId. FFFIS §9.4.4.
type SubscriptionId = Uuid

// TimerValue is a duration 0..300 seconds. FFFIS Annex A.
type TimerValue int

// ApiVersionList is a set of ApiVersion. FFFIS Annex A.
type ApiVersionList []ApiVersion

// CouplingMode selects tight- vs loose-coupled access mode.
// FFFIS §1.4 / §5.6–§5.7, Annex A.
type CouplingMode string

const (
	CouplingTight CouplingMode = "tight"
	CouplingLoose CouplingMode = "loose"
)

// SessionStatus is the outcome of an E2E session setup. FFFIS Annex A.
type SessionStatus string

const (
	SessionSucceeded SessionStatus = "succeeded"
	SessionFailed    SessionStatus = "failed"
	SessionDeclined  SessionStatus = "declined"
)

// SessionId identifies a session within the scope of the On-Board
// FRMCS per dynamicId (UUIDv4). FFFIS §9.4.4.
type SessionId = Uuid

// RemoteId is the address of the remote application party.
// FFFIS §9.4.8.
type RemoteId = Uri

// NextHopIPAddress is the On-Board FRMCS local next-hop IP.
type NextHopIPAddress = IpAddress

// DestApplicationIPAddress is the destination application endpoint IP.
type DestApplicationIPAddress = IpAddress

// CommunicationCategory selects the QoS / communication profile.
// FFFIS §9.4.1 row 17.
type CommunicationCategory string

// LocalAppIPAddress is the local application IP used for U-plane.
type LocalAppIPAddress = IpAddress

// SessionOriginator records who initiated a session.
type SessionOriginator string

const (
	OriginatorLocal  SessionOriginator = "localApplication"
	OriginatorRemote SessionOriginator = "remoteApplication"
)

// FtdAVL — FRMCS Transport Domain availability. FFFIS §9.4.1 row 25.
// On-board only — trackside does not advertise FTD.
type FtdAVL bool

// FsdAVL — FRMCS Service Domain availability. FFFIS §9.4.1 row 26.
type FsdAVL bool

// NwTransition is TRUE when the ftdAvl/fsdAvl event is due to a
// network transition (handover/reselection), FALSE otherwise.
// FFFIS §9.4.1 row 27.
type NwTransition bool

// Recipient wraps the remote address of a session request.
type Recipient struct {
	RemoteId RemoteId `json:"remoteId"`
}

// IncomingSessionAppResponse is the app's answer to an incoming
// session notification. FFFIS Annex A.
type IncomingSessionAppResponse string

const (
	IncomingAccepted IncomingSessionAppResponse = "accepted"
	IncomingRejected IncomingSessionAppResponse = "rejected"
)

// ─────────────────────────────────────────────────────────────
// Location reporting types (OB_APP only — §9.11.3, §9.4.1)
// ─────────────────────────────────────────────────────────────

// NotifChannel names a notification channel exposed by On-Board FRMCS.
// FFFIS Annex A. Currently only "location" is defined.
type NotifChannel string

const (
	ChannelLocation NotifChannel = "location"
)

// LocReportType is the kind of location report subscribed. FFFIS
// §9.4.1 row 24.
type LocReportType string

const (
	LocPeriodic         LocReportType = "periodic"
	LocDistanceTravelled LocReportType = "distanceTravelled"
	LocCellChange       LocReportType = "cellChange"
)

// Latitude / Longitude per 3GPP TS 23.032 §6.1. Fixed-point integers
// are typical but the ASN.1 in Annex A uses plain INTEGERs; we keep
// float64 here for gnss payload convenience.
type Latitude float64
type Longitude float64

// HorizontalAccuracy per 3GPP TS 23.032 §6.2b.
type HorizontalAccuracy int

// Speed per 3GPP TS 23.032 §8.7 — 0..65535.
type Speed int

// SpeedAccuracy per 3GPP TS 23.032 §8.11 — 0..255.
type SpeedAccuracy int

// Direction per 3GPP TS 23.032 §8.8 — 0..359 degrees.
type Direction int

// GnssInformation groups lat/long/accuracy/speed/bearing.
// FFFIS §9.4.1 row 34.
type GnssInformation struct {
	Longitude          Longitude          `json:"longitude"`
	Latitude           Latitude           `json:"latitude"`
	HorizontalAccuracy HorizontalAccuracy `json:"horizontalAccuracy"`
	Speed              Speed              `json:"speed"`
	SpeedAccuracy      SpeedAccuracy      `json:"speedAccuracy"`
	Direction          Direction          `json:"direction"`
}

// ─────────────────────────────────────────────────────────────
// A.3 Message body data structures
// ─────────────────────────────────────────────────────────────

// ApiVersionsData is the body of the GET /versions response (§9.9.3).
type ApiVersionsData struct {
	SupportedVersionsList ApiVersionList `json:"supportedVersionsList"`
}

// RegisterData is the body of POST /registrations (§9.10.1.3).
type RegisterData struct {
	AppCategory  AppCategory  `json:"appCategory"`
	StaticId     StaticId     `json:"staticId"`
	CouplingMode CouplingMode `json:"couplingMode,omitempty"`
}

// RegisteredData is the 201 response to POST /registrations (§9.10.1.5).
type RegisteredData struct {
	DynamicId DynamicId `json:"dynamicId"`
}

// OBSessionOpenData is the body of POST /sessions/{dynamicId}
// (§9.12.1.3) — the on-board session open request. Differs from the
// trackside TSSessionOpenData only in its spec name.
type OBSessionOpenData struct {
	LocalAppIPAddress     LocalAppIPAddress     `json:"localAppIPAddress"`
	CommunicationCategory CommunicationCategory `json:"communicationCategory"`
	Recipient             Recipient             `json:"recipient"`
}

// OBSessionOpenedData is the 201 response to POST /sessions/{dynamicId}
// (§9.12.1.5).
type OBSessionOpenedData struct {
	SessionId SessionId `json:"sessionId"`
}

// SessionStatusData is the GET /sessions/{dynamicId}/{sessionId}
// response body (§9.12.2.2, Annex A).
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
type StatusPerSessionId struct {
	SessionId         SessionId         `json:"sessionId"`
	SessionStatusData SessionStatusData `json:"sessionStatusData"`
}

// SessionsListData is the GET /sessions/{dynamicId} response
// (§9.12.3.2, SET OF StatusPerSessionId).
type SessionsListData []StatusPerSessionId

// SessionClosedData is the 204 response to DELETE
// /sessions/{dynamicId}/{sessionId} (§9.12.4.2).
type SessionClosedData struct {
	SessionOriginator SessionOriginator `json:"sessionOriginator"`
}

// IncomingSessionNotificationResponseData is the PUT body for
// /sessions/{dynamicId}/{sessionId} (§9.12.5.1).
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
			return fmt.Errorf("obapp: accepted response requires localAppIPAddress")
		}
	case IncomingRejected:
		if r.LocalAppIPAddress != nil {
			return fmt.Errorf("obapp: rejected response must not include localAppIPAddress")
		}
	default:
		return fmt.Errorf("obapp: invalid IncomingSessionAppResponse %q", r.IncomingSessionAppResponse)
	}
	return nil
}

func (r IncomingSessionNotificationResponseData) MarshalJSON() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	type alias IncomingSessionNotificationResponseData
	return json.Marshal(alias(r))
}

// ─────────────────────────────────────────────────────────────
// Notification channel subscriptions (§9.11.2–§9.11.6)
// ─────────────────────────────────────────────────────────────

// SubscriptionEntry is a single entry in SubscriptionsListData.
type SubscriptionEntry struct {
	SubscriptionId SubscriptionId `json:"subscriptionId"`
	Channel        NotifChannel   `json:"channel"`
	// LocReportType is present for ChannelLocation subscriptions.
	LocReportType LocReportType `json:"locReportType,omitempty"`
}

// SubscriptionsListData is the GET /notifications/{dynamicId}/channels
// response (§9.11.2.2).
type SubscriptionsListData []SubscriptionEntry

// LocNotifReqData is the POST body for
// /notifications/{dynamicId}/channels/location (§9.11.3.2).
//
// Per FFFIS §9.4.1 rows 21–22: Period is in seconds (for periodic),
// Distance is in metres (for distanceTravelled). Both default to
// infinity when absent. Exactly-one-of is enforced by LocReportType.
type LocNotifReqData struct {
	LocReportType LocReportType `json:"locReportType"`
	Period        *TimerValue   `json:"period,omitempty"`
	Distance      *int          `json:"distance,omitempty"`
}

// LocNotifResData is the 200 response to POST
// /notifications/{dynamicId}/channels/location (§9.11.3.4).
type LocNotifResData struct {
	SubscriptionId SubscriptionId `json:"subscriptionId"`
}
