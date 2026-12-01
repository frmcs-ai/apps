// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxsip

import (
	"context"
	"fmt"
	"strings"

	"github.com/makemytechnology/mmt-mcx/mcdata"
)

// Emitter is the originating side of an FRMCS messaging application
// over MCData standalone SDS (TS 24.282 §9.2.2.2.1): one MCData client
// plus the configured map from TS_APP RemoteId to the on-board MCData
// ID the text is addressed to. A target without a mapping is reported,
// never guessed.
type Emitter struct {
	Client  *mcdata.Client
	targets map[string]string
}

// EmitResult is the SDS leg of one delivery, embedded in a service's
// per-target result.
type EmitResult struct {
	// SDS is "not deployed", "no mapping", "refused" or the
	// participating function's final response code.
	SDS          string `json:"sds"`
	MessageID    string `json:"message_id,omitempty"`
	SDSError     string `json:"sds_error,omitempty"`
	Disposition  string `json:"disposition,omitempty"`
	MCDataTarget string `json:"mcdata_target,omitempty"`
}

// NotDeployed is the result when the deployment carries no MCData.
func NotDeployed() EmitResult { return EmitResult{SDS: "not deployed"} }

// ParseTargets parses "remoteId=sip:uri,remoteId=sip:uri".
func ParseTargets(s, flagName string) (map[string]string, error) {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		eq := strings.Index(pair, "=")
		if eq <= 0 || eq == len(pair)-1 {
			return nil, fmt.Errorf("%s entry %q is not remoteId=sip:uri", flagName, pair)
		}
		out[strings.TrimSpace(pair[:eq])] = strings.TrimSpace(pair[eq+1:])
	}
	return out, nil
}

// StartEmitter starts the MCData client and parses the target map.
func StartEmitter(ctx context.Context, o ClientOptions, targets, targetsFlag string) (*Emitter, error) {
	m, err := ParseTargets(targets, targetsFlag)
	if err != nil {
		return nil, err
	}
	c, err := StartClient(ctx, o)
	if err != nil {
		return nil, fmt.Errorf("mcdata client: %w", err)
	}
	return &Emitter{Client: c, targets: m}, nil
}

// Targets is the number of mapped targets.
func (e *Emitter) Targets() int { return len(e.targets) }

// Emit sends text to the MCData ID mapped for remoteID with the given
// disposition request ("", "delivery", "read", "delivery-and-read").
func (e *Emitter) Emit(remoteID, text, disposition string) EmitResult {
	id, ok := e.targets[remoteID]
	if !ok {
		return EmitResult{SDS: "no mapping", SDSError: fmt.Sprintf("no MCData ID mapped for target %s", remoteID)}
	}
	r := EmitResult{MCDataTarget: id, Disposition: disposition}
	rec, err := e.Client.Send(mcdata.SendRequest{To: id, Text: text, Disposition: disposition})
	if rec != nil {
		r.SDS = fmt.Sprintf("%d", rec.Code)
		r.MessageID = rec.MessageID
	} else {
		r.SDS = "refused"
	}
	if err != nil {
		r.SDSError = err.Error()
	}
	return r
}

// Snapshot feeds a service's /status.
func (e *Emitter) Snapshot() map[string]any {
	return map[string]any{"mcdata": e.Client.Snapshot(), "sds_sent": e.Client.Sent()}
}
