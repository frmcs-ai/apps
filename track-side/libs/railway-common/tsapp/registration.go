// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import (
	"context"
	"net/http"
)

// Register calls POST /tsapp/{apiVersion}/registrations and returns
// the dynamicId assigned by the gateway (FFFIS §10.8.1).
//
// On success the gateway responds 201 Created with a Location header
// pointing at /registrations/{dynamicId} and the RegisteredData body.
// On failure (400 ILL_FORMED_REQUEST / 403 UNAUTHORIZED) the body is
// a RegisterErrorData which is returned as an *APIError.
func (c *Client) Register(ctx context.Context, in RegisterData) (RegisteredData, error) {
	var out RegisteredData
	err := c.do(ctx, http.MethodPost, c.endpoint("registrations"), in, &out, http.StatusCreated)
	return out, err
}

// Deregister calls DELETE /tsapp/{apiVersion}/registrations/{dynamicId}
// (FFFIS §10.8.2). Returns nil on 204 No Content. On 401 UNREGISTERED
// or 404 NOT_FOUND the body parses as DeRegisterErrorData and is
// returned as an *APIError.
func (c *Client) Deregister(ctx context.Context, dynamicId DynamicId) error {
	return c.do(ctx, http.MethodDelete,
		c.endpoint("registrations", string(dynamicId)),
		nil, nil, http.StatusNoContent)
}
