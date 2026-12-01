// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset026"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
)

// Per-RBC-session bearer state — the on-board EVC maintains one
// ATP session per RBC it is currently handed over to (usually one,
// two during handover). Subset-037-3 is the application-plane framing;
// the control plane is OB_APP.

type RBCPeer struct {
	SessionID     string
	RBCURI        string
	LastSeq       uint32
	LastHeard     time.Time
	FramesRx      int
	FramesTx      int
	LastMessage   uint8
	PayloadErrors int
}

type BearerRegistry struct {
	mu    sync.RWMutex
	peers map[string]*RBCPeer
	etcs  *ETCSRuntime
}

func newBearerRegistry() *BearerRegistry {
	return &BearerRegistry{peers: make(map[string]*RBCPeer), etcs: newETCSRuntime()}
}

func (r *BearerRegistry) ETCS() *ETCSRuntime { return r.etcs }

func (r *BearerRegistry) Track(sessionID, rbcURI string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.peers[sessionID] = &RBCPeer{SessionID: sessionID, RBCURI: rbcURI, LastHeard: time.Now()}
}

func (r *BearerRegistry) Remove(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.peers, sessionID)
}

// OnRx decodes an inbound Subset-037-3 frame and updates peer state.
// Returns the decoded payload for downstream EVC logic (movement
// authority, track description, position report acks, etc).
func (r *BearerRegistry) OnRx(sessionID string, raw []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.peers[sessionID]
	if !ok {
		return nil, fmt.Errorf("atp: frame for unknown session %s", sessionID)
	}
	pdu, _, err := subset037.Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("atp: subset037 decode: %w", err)
	}
	p.FramesRx++
	p.LastSeq = pdu.Header.SeqNo
	p.LastHeard = time.Now()
	if pdu.IsData() {
		msg, _, err := subset026.Decode(pdu.Payload)
		if err != nil {
			p.PayloadErrors++
			return nil, fmt.Errorf("atp: subset026 decode: %w", err)
		}
		if msgSchema, _ := subset026.SchemaFor(msg.ID); msgSchema.Direction != subset026.TrackToTrain {
			p.PayloadErrors++
			return nil, fmt.Errorf("atp: RBC sent train-to-track message %d", msg.ID)
		}
		if err := r.etcs.ApplyRadio(msg); err != nil {
			p.PayloadErrors++
			return nil, fmt.Errorf("atp: subset026 semantics: %w", err)
		}
		p.LastMessage = msg.ID
	}
	return pdu.Payload, nil
}

// OnRxPDU records an inbound Subset-037-3 PDU that the UPlane has
// already decoded. Kept separate from OnRx (raw bytes) so both entry
// points can coexist — tests use raw, the live U-plane uses PDU.
func (r *BearerRegistry) OnRxPDU(sessionID string, pdu subset037.PDU) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.peers[sessionID]; ok {
		p.FramesRx++
		p.LastSeq = pdu.Header.SeqNo
		p.LastHeard = time.Now()
		if pdu.IsData() {
			msg, _, err := subset026.Decode(pdu.Payload)
			if err != nil {
				p.PayloadErrors++
			} else if msgSchema, _ := subset026.SchemaFor(msg.ID); msgSchema.Direction != subset026.TrackToTrain {
				p.PayloadErrors++
			} else if err := r.etcs.ApplyRadio(msg); err != nil {
				p.PayloadErrors++
			} else {
				p.LastMessage = msg.ID
			}
		}
	}
}

// OnTx records an outbound frame count (the PDU framing itself is
// done by the EVC's higher-layer logic using subset037.Encode).
func (r *BearerRegistry) OnTx(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.peers[sessionID]; ok {
		p.FramesTx++
	}
}

func (r *BearerRegistry) Snapshot() map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	peers := make([]map[string]any, 0, len(r.peers))
	for _, p := range r.peers {
		peers = append(peers, map[string]any{
			"session_id":       p.SessionID,
			"rbc_uri":          p.RBCURI,
			"last_seq":         p.LastSeq,
			"frames_rx":        p.FramesRx,
			"frames_tx":        p.FramesTx,
			"last_nid_message": p.LastMessage,
			"payload_errors":   p.PayloadErrors,
			"last_heard":       p.LastHeard.Format(time.RFC3339),
		})
	}
	return map[string]any{
		"rbc_sessions": peers,
		"count":        len(peers),
	}
}
