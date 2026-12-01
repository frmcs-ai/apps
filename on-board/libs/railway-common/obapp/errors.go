// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import "fmt"

// ErrorCause is the machine-readable failure reason returned in the
// body of a 4xx/5xx HTTP response. FFFIS §9 error tables.
type ErrorCause string

const (
	ErrorIllFormedRequest               ErrorCause = "ILL_FORMED_REQUEST"
	ErrorUnauthUnknownAppCategory       ErrorCause = "UNAUTH_UNKNOWN_APP_CATEGORY"
	ErrorUnregistered                   ErrorCause = "UNREGISTERED"
	ErrorUnauthorized                   ErrorCause = "UNAUTHORIZED"
	ErrorNotFound                       ErrorCause = "NOT_FOUND"
	ErrorMCXEndpointNotReachable        ErrorCause = "MCX_ENDPOINT_NOT_REACHABLE"
	ErrorTerminatingAppEndpointNotReach ErrorCause = "TERMINATING_APPLICATION_ENDPOINT_NOT_REACHABLE"
	ErrorTerminatingAppNotAllowed       ErrorCause = "TERMINATING_APPLICATION_NOT_ALLOWED"
	ErrorUnknownSession                 ErrorCause = "UNKNOWN_SESSION"
	ErrorRemoteEndpointDeclined         ErrorCause = "REMOTE_ENDPOINT_DECLINED"
	ErrorUnknownNotifChannel            ErrorCause = "UNKNOWN_NOTIF_CHANNEL"
	ErrorUnknownSubscriptionId          ErrorCause = "UNKNOWN_SUBSCRIPTION_ID"
	ErrorDistanceBasedLocNotSupported   ErrorCause = "DISTANCE_BASED_LOC_REPORT_NOT_SUPPORTED"
)

// ErrorData is the SET { uriResource, cause, detail } returned in 4xx
// response bodies. FFFIS Annex A — aliased as RegisterErrorData,
// DeRegisterErrorData, EventStreamErrorData, OBSessionOpenErrorData,
// SessionStatusErrorData, SessionsListErrorData, SessionCloseErrorData,
// IncomingSessionNotificationResponseErrorData, KeepAliveErrorData,
// SubscriptionsListErrorData, LocNotifErrorData, UnsubChannelsErrorData,
// UnsubNotifChannelErrorData, UnsubNotificationErrorData — all
// structurally identical.
type ErrorData struct {
	URIResource Uri        `json:"uriResource"`
	Cause       ErrorCause `json:"cause"`
	Detail      string     `json:"detail"`
}

// APIError is the Go error wrapper around an ErrorData body plus the
// originating HTTP status code. Returned by every Client call on a
// non-2xx response where the server supplied an ErrorData body.
type APIError struct {
	HTTPStatus int
	Data       ErrorData
}

func (e *APIError) Error() string {
	return fmt.Sprintf("obapp: %d %s: %s (%s)", e.HTTPStatus, e.Data.Cause, e.Data.Detail, e.Data.URIResource)
}

// IsAPIError reports whether err is an *APIError with the given
// ErrorCause.
func IsAPIError(err error, cause ErrorCause) bool {
	if err == nil {
		return false
	}
	ae, ok := err.(*APIError)
	return ok && ae.Data.Cause == cause
}
