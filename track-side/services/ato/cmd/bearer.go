// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
)

// Per-ATO-session bearer state — application-plane frames are all
// Subset-037-3 PDUs (FRS §11.5 ATO comm + FIS §4.2 flows on top of
// packet-switched bearer). Each session represents one train's on-
// board ATO client talking to the trackside ATO-TS entity.

type ATOPeer struct {
	SessionID string
	LastSeq   uint32
	LastHeard time.Time
	FramesRx  int
	FramesTx  int
}

type BearerRegistry struct {
	mu    sync.RWMutex
	peers map[string]*ATOPeer
}

func newBearerRegistry() *BearerRegistry {
	return &BearerRegistry{peers: make(map[string]*ATOPeer)}
}

func (r *BearerRegistry) Track(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.peers[sessionID] = &ATOPeer{SessionID: sessionID, LastHeard: time.Now()}
}

func (r *BearerRegistry) Remove(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.peers, sessionID)
}

// OnRx decodes a raw Subset-037-3 PDU and updates the peer state.
// Returns the decoded application payload for downstream ATO logic
// (Movement Authority messages, Journey Profile updates, etc).
func (r *BearerRegistry) OnRx(sessionID string, raw []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.peers[sessionID]
	if !ok {
		return nil, fmt.Errorf("ato: frame for unknown session %s", sessionID)
	}
	pdu, _, err := subset037.Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("ato: subset037 decode: %w", err)
	}
	p.FramesRx++
	p.LastSeq = pdu.Header.SeqNo
	p.LastHeard = time.Now()
	return pdu.Payload, nil
}

func (r *BearerRegistry) Snapshot() map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	peers := make([]map[string]any, 0, len(r.peers))
	for _, p := range r.peers {
		peers = append(peers, map[string]any{
			"session_id": p.SessionID,
			"last_seq":   p.LastSeq,
			"frames_rx":  p.FramesRx,
			"frames_tx":  p.FramesTx,
			"last_heard": p.LastHeard.Format(time.RFC3339),
		})
	}
	return map[string]any{
		"trains":      len(r.peers),
		"train_peers": peers,
	}
}
