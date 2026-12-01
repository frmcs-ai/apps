// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import (
	"context"
	"net/http"
)

// ListAPIVersions calls GET /obapp/versions and returns the set of
// API versions the On-Board FRMCS supports (FFFIS §9.9). This is the
// only endpoint callable before local registration.
func (c *Client) ListAPIVersions(ctx context.Context) (ApiVersionsData, error) {
	var out ApiVersionsData
	err := c.do(ctx, http.MethodGet, c.versionsEndpoint(), nil, &out, http.StatusOK)
	return out, err
}
