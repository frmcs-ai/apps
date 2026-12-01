// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import (
	"context"
	"net/http"
)

// Register calls POST /obapp/{apiVersion}/registrations and returns
// the dynamicId assigned by the On-Board FRMCS (FFFIS §9.10.1).
//
// On success responds 201 Created with a Location header pointing at
// /registrations/{dynamicId} and the RegisteredData body. On failure
// (400 ILL_FORMED_REQUEST / 403 UNAUTHORIZED) returns *APIError.
func (c *Client) Register(ctx context.Context, in RegisterData) (RegisteredData, error) {
	var out RegisteredData
	err := c.do(ctx, http.MethodPost, c.endpoint("registrations"), in, &out, http.StatusCreated)
	return out, err
}

// Deregister calls DELETE /obapp/{apiVersion}/registrations/{dynamicId}
// (FFFIS §9.10.2). Returns nil on 204 No Content.
func (c *Client) Deregister(ctx context.Context, dynamicId DynamicId) error {
	return c.do(ctx, http.MethodDelete,
		c.endpoint("registrations", string(dynamicId)),
		nil, nil, http.StatusNoContent)
}
