// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import (
	"context"
	"net/http"
)

// KeepAlive calls GET /obapp/{apiVersion}/keepalive/{dynamicId}
// (FFFIS §9.13) to request a life signal from the On-Board FRMCS.
// Returns nil on any 2xx response.
func (c *Client) KeepAlive(ctx context.Context, dynamicId DynamicId) error {
	return c.do(ctx, http.MethodGet,
		c.endpoint("keepalive", string(dynamicId)),
		nil, nil, http.StatusOK, http.StatusNoContent)
}
