// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import "context"

// LocalBind executes the three-step Local Binding procedure mandated
// by FFFIS §10.1.11: (i) TLS mutual auth — already done by the
// underlying HTTP client; (ii) POST /registrations to obtain a
// dynamicId; (iii) GET /notifications/{dynamicId}/events to subscribe
// to the notification event stream.
//
// On success the returned Session carries the dynamicId and the open
// EventStream; per FFFIS §10.1.12, the application must hold a
// completed Local Binding before invoking any non-version/registration/
// event-stream API service.
func (c *Client) LocalBind(ctx context.Context, in RegisterData) (*Session, error) {
	reg, err := c.Register(ctx, in)
	if err != nil {
		return nil, err
	}
	stream, err := c.SubscribeEventStream(ctx, reg.DynamicId)
	if err != nil {
		// Roll back the registration so the gateway doesn't hold a
		// zombie entry. Best-effort — ignore secondary errors.
		_ = c.Deregister(context.Background(), reg.DynamicId)
		return nil, err
	}
	return &Session{
		client:    c,
		DynamicId: reg.DynamicId,
		Events:    stream,
	}, nil
}

// Session is the result of a successful LocalBind: a registered
// application with an open notification event stream.
type Session struct {
	client    *Client
	DynamicId DynamicId
	Events    *EventStream
}

// Close tears down the local binding: closes the event stream and
// DELETEs the registration. Errors from either step are reported; the
// deregister is attempted regardless.
func (s *Session) Close(ctx context.Context) error {
	streamErr := s.Events.Close()
	dereg := s.client.Deregister(ctx, s.DynamicId)
	if dereg != nil {
		return dereg
	}
	return streamErr
}
