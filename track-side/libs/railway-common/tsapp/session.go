// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import (
	"context"
	"net/http"
)

// OpenSession calls POST /tsapp/{apiVersion}/sessions/{dynamicId} and
// returns the sessionId assigned by the gateway (FFFIS §10.10.1).
// This initiates an outgoing E2E session; the final success/failure
// arrives later as an openSessionFinalAnswerNotif SSE event.
func (c *Client) OpenSession(ctx context.Context, dynamicId DynamicId, in TSSessionOpenData) (TSSessionOpenedData, error) {
	var out TSSessionOpenedData
	err := c.do(ctx, http.MethodPost,
		c.endpoint("sessions", string(dynamicId)),
		in, &out, http.StatusCreated)
	return out, err
}

// GetSessionStatus calls GET /tsapp/{apiVersion}/sessions/{dynamicId}/{sessionId}
// (FFFIS §10.10.2).
func (c *Client) GetSessionStatus(ctx context.Context, dynamicId DynamicId, sessionId SessionId) (SessionStatusData, error) {
	var out SessionStatusData
	err := c.do(ctx, http.MethodGet,
		c.endpoint("sessions", string(dynamicId), string(sessionId)),
		nil, &out, http.StatusOK)
	return out, err
}

// ListSessions calls GET /tsapp/{apiVersion}/sessions/{dynamicId}
// (FFFIS §10.10.3).
func (c *Client) ListSessions(ctx context.Context, dynamicId DynamicId) (SessionsListData, error) {
	var out SessionsListData
	err := c.do(ctx, http.MethodGet,
		c.endpoint("sessions", string(dynamicId)),
		nil, &out, http.StatusOK)
	return out, err
}

// CloseSession calls DELETE /tsapp/{apiVersion}/sessions/{dynamicId}/{sessionId}
// (FFFIS §10.10.4). On success the server returns 204 with a
// SessionClosedData body carrying sessionOriginator.
func (c *Client) CloseSession(ctx context.Context, dynamicId DynamicId, sessionId SessionId) (SessionClosedData, error) {
	var out SessionClosedData
	// Spec says 204 No Content with a SessionClosedData body; parse if present.
	err := c.do(ctx, http.MethodDelete,
		c.endpoint("sessions", string(dynamicId), string(sessionId)),
		nil, &out, http.StatusNoContent, http.StatusOK)
	return out, err
}

// RespondIncomingSession calls PUT /tsapp/{apiVersion}/sessions/{dynamicId}/{sessionId}
// with an IncomingSessionNotificationResponseData body (FFFIS §10.10.5).
// Use Accept() or Reject() from types.go to construct the body with
// the correct WITH COMPONENTS shape.
func (c *Client) RespondIncomingSession(
	ctx context.Context,
	dynamicId DynamicId,
	sessionId SessionId,
	resp IncomingSessionNotificationResponseData,
) error {
	return c.do(ctx, http.MethodPut,
		c.endpoint("sessions", string(dynamicId), string(sessionId)),
		resp, nil, http.StatusCreated, http.StatusNoContent)
}
