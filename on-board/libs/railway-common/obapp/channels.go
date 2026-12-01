// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

import (
	"context"
	"fmt"
	"net/http"
)

// ListSubscriptions calls GET /obapp/{apiVersion}/notifications/{dynamicId}/channels
// (FFFIS §9.11.2). Returns the set of active notification channel
// subscriptions for this dynamicId.
func (c *Client) ListSubscriptions(ctx context.Context, dynamicId DynamicId) (SubscriptionsListData, error) {
	var out SubscriptionsListData
	err := c.do(ctx, http.MethodGet,
		c.endpoint("notifications", string(dynamicId), "channels"),
		nil, &out, http.StatusOK)
	return out, err
}

// SubscribeLocation calls POST /obapp/{apiVersion}/notifications/{dynamicId}/channels/location
// (FFFIS §9.11.3). Location reports are then delivered on the shared
// SSE event stream as LocReport events.
//
// Validate enforces that at least one of Period / Distance is set for
// the corresponding LocReportType, per §9.11.3:
//
//   - periodic         → Period required.
//   - distanceTravelled → Distance required.
//   - cellChange       → neither required.
func (c *Client) SubscribeLocation(ctx context.Context, dynamicId DynamicId, in LocNotifReqData) (LocNotifResData, error) {
	if err := in.Validate(); err != nil {
		return LocNotifResData{}, err
	}
	var out LocNotifResData
	err := c.do(ctx, http.MethodPost,
		c.endpoint("notifications", string(dynamicId), "channels", "location"),
		in, &out, http.StatusOK)
	return out, err
}

// Validate on LocNotifReqData — FFFIS §9.11.3, §9.4.1 rows 21/22.
func (r LocNotifReqData) Validate() error {
	switch r.LocReportType {
	case LocPeriodic:
		if r.Period == nil {
			return fmt.Errorf("obapp: periodic location subscription requires period")
		}
		if *r.Period <= 0 || *r.Period > 300 {
			return fmt.Errorf("obapp: period %d out of 1..300 seconds (FFFIS row 21)", *r.Period)
		}
	case LocDistanceTravelled:
		if r.Distance == nil {
			return fmt.Errorf("obapp: distance-travelled subscription requires distance")
		}
		if *r.Distance <= 0 {
			return fmt.Errorf("obapp: distance must be a strictly positive integer (FFFIS row 22)")
		}
	case LocCellChange:
		// neither required
	default:
		return fmt.Errorf("obapp: unknown locReportType %q", r.LocReportType)
	}
	return nil
}

// UnsubscribeAllChannels calls DELETE /obapp/{apiVersion}/notifications/{dynamicId}/channels
// (FFFIS §9.11.4). Removes all channel subscriptions; the default
// event set on the SSE stream is unaffected.
func (c *Client) UnsubscribeAllChannels(ctx context.Context, dynamicId DynamicId) error {
	return c.do(ctx, http.MethodDelete,
		c.endpoint("notifications", string(dynamicId), "channels"),
		nil, nil, http.StatusNoContent)
}

// UnsubscribeChannel calls DELETE /obapp/{apiVersion}/notifications/{dynamicId}/channels/{channel}
// (FFFIS §9.11.5). Removes subscriptions for a specific channel
// (e.g. "location") regardless of subscriptionId.
func (c *Client) UnsubscribeChannel(ctx context.Context, dynamicId DynamicId, channel NotifChannel) error {
	return c.do(ctx, http.MethodDelete,
		c.endpoint("notifications", string(dynamicId), "channels", string(channel)),
		nil, nil, http.StatusNoContent)
}

// UnsubscribeNotification calls DELETE /obapp/{apiVersion}/notifications/{dynamicId}/channels/{subscriptionId}
// (FFFIS §9.11.6). Removes a single subscription by its subscriptionId.
func (c *Client) UnsubscribeNotification(ctx context.Context, dynamicId DynamicId, sub SubscriptionId) error {
	return c.do(ctx, http.MethodDelete,
		c.endpoint("notifications", string(dynamicId), "channels", string(sub)),
		nil, nil, http.StatusNoContent)
}
