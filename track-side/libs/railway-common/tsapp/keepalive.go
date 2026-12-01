// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import (
	"context"
	"net/http"
)

// KeepAlive calls GET /tsapp/{apiVersion}/keepalive/{dynamicId}
// (FFFIS §10.6.2 table, §10.11) to request a life signal from the
// Trackside Gateway. Returns nil on any 2xx response.
func (c *Client) KeepAlive(ctx context.Context, dynamicId DynamicId) error {
	return c.do(ctx, http.MethodGet,
		c.endpoint("keepalive", string(dynamicId)),
		nil, nil, http.StatusOK, http.StatusNoContent)
}
