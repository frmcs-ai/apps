// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package tsapp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// SubscribeEventStream opens the Server-Sent Events stream at
// GET /tsapp/{apiVersion}/notifications/{dynamicId}/events and returns
// an *EventStream whose Events channel yields decoded TsEventType
// values until the context is cancelled or the underlying connection
// closes. FFFIS §10.9.
//
// The set of events delivered is fixed by the spec (FFFIS §10.9.1.2):
// openSessionFinalAnswerNotif, incomingSessionNotif, fsdAvlNotif,
// sessionClosureNotif, upcomingDeregistrationNotif.
func (c *Client) SubscribeEventStream(ctx context.Context, dynamicId DynamicId) (*EventStream, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.endpoint("notifications", string(dynamicId), "events"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := c.sseHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tsapp: subscribe events: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, c.decodeError(resp)
	}

	es := &EventStream{
		body:   resp.Body,
		events: make(chan TsEventType, 8),
		done:   make(chan struct{}),
	}
	go es.run()
	return es, nil
}

// EventStream is a long-running subscription to the gateway's SSE
// notification channel. Call Close to tear it down; Err returns any
// fatal error after the Events channel has been closed.
type EventStream struct {
	body   io.ReadCloser
	events chan TsEventType
	done   chan struct{}
	err    error
}

// Events is the channel of decoded events. It is closed when the
// stream ends (connection close, context cancellation, or a parse
// error — inspect Err for the reason).
func (s *EventStream) Events() <-chan TsEventType { return s.events }

// Err returns the error that terminated the stream, or nil if it
// ended cleanly. Safe to call after the Events channel is closed.
func (s *EventStream) Err() error {
	<-s.done
	return s.err
}

// Close terminates the stream early. Safe to call multiple times.
func (s *EventStream) Close() error {
	return s.body.Close()
}

// run is the SSE reader loop. SSE framing per WHATWG:
//
//	field: value\n
//	\n         <-- dispatches accumulated fields as one event
//
// FFFIS §10.9.1.8 mandates that the "data:" field carries a JSON
// object of type TsEventType. Line-by-line accumulation is used so
// that data spanning multiple lines is supported (concatenated by
// newline per SSE spec).
func (s *EventStream) run() {
	defer close(s.done)
	defer close(s.events)
	defer s.body.Close()

	scanner := bufio.NewScanner(s.body)
	// SSE messages can include multi-line data; allow up to 1 MB per event.
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)

	var dataBuf strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" { // dispatch
			if dataBuf.Len() == 0 {
				continue
			}
			var evt TsEventType
			if err := json.Unmarshal([]byte(dataBuf.String()), &evt); err != nil {
				s.err = fmt.Errorf("tsapp: decode SSE event: %w", err)
				return
			}
			if err := evt.Validate(); err != nil {
				s.err = err
				return
			}
			s.events <- evt
			dataBuf.Reset()
			continue
		}
		if strings.HasPrefix(line, ":") { // comment / keep-alive
			continue
		}
		field, value, ok := strings.Cut(line, ":")
		if !ok {
			// Field with no value — ignore per SSE spec.
			continue
		}
		value = strings.TrimPrefix(value, " ")
		if field == "data" {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(value)
		}
		// event/id/retry fields are ignored: the CHOICE tag is already
		// inside the JSON body, so we do not need the SSE event name.
	}
	if err := scanner.Err(); err != nil {
		s.err = err
	}
}
