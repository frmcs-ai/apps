// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package obapp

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
// GET /obapp/{apiVersion}/notifications/{dynamicId}/events and returns
// an *EventStream whose Events channel yields decoded ObEventType
// values until the context is cancelled or the underlying connection
// closes. FFFIS §9.11.1.
//
// The default event set is fixed by the spec (§9.11.1.2):
// openSessionFinalAnswerNotif, incomingSessionNotif, ftdAvlNotif,
// fsdAvlNotif, sessionClosureNotif, upcomingDeregistrationNotif.
// Subscribing to the location channel via SubscribeLocation adds
// locReportNotif events to the same stream.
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
		return nil, fmt.Errorf("obapp: subscribe events: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, c.decodeError(resp)
	}

	es := &EventStream{
		body:   resp.Body,
		events: make(chan ObEventType, 8),
		done:   make(chan struct{}),
	}
	go es.run()
	return es, nil
}

// EventStream is a long-running subscription to the On-Board FRMCS
// SSE notification channel.
type EventStream struct {
	body   io.ReadCloser
	events chan ObEventType
	done   chan struct{}
	err    error
}

// Events is the channel of decoded events. Closed when the stream
// ends (connection close, context cancellation, or a parse error —
// inspect Err for the reason).
func (s *EventStream) Events() <-chan ObEventType { return s.events }

// Err returns the error that terminated the stream, or nil if it
// ended cleanly. Safe to call after the Events channel is closed.
func (s *EventStream) Err() error {
	<-s.done
	return s.err
}

// Close terminates the stream early. Safe to call multiple times.
func (s *EventStream) Close() error { return s.body.Close() }

// run is the SSE reader loop. SSE framing per WHATWG:
//
//	field: value\n
//	\n         <-- dispatches accumulated fields as one event
//
// FFFIS §9.11.1.8 mandates that the "data:" field carries a JSON
// object of type ObEventType.
func (s *EventStream) run() {
	defer close(s.done)
	defer close(s.events)
	defer s.body.Close()

	scanner := bufio.NewScanner(s.body)
	// Allow up to 1 MB per event — LocReport payloads can be larger
	// than the TS_APP subset due to GNSS attributes.
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)

	var dataBuf strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" { // dispatch
			if dataBuf.Len() == 0 {
				continue
			}
			var evt ObEventType
			if err := json.Unmarshal([]byte(dataBuf.String()), &evt); err != nil {
				s.err = fmt.Errorf("obapp: decode SSE event: %w", err)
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
			continue
		}
		value = strings.TrimPrefix(value, " ")
		if field == "data" {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(value)
		}
	}
	if err := scanner.Err(); err != nil {
		s.err = err
	}
}
