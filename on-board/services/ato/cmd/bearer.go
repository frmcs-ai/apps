// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
)

// Per-ATO-TS-session bearer state. The on-board ATO usually runs with
// a single session to its assigned ATO-TS instance for the duration
// of the mission.

type ATOTSPeer struct {
	SessionID string
	ATOTSURI  string
	LastSeq   uint32
	LastHeard time.Time
	FramesRx  int
	FramesTx  int
}

type BearerRegistry struct {
	mu    sync.RWMutex
	peers map[string]*ATOTSPeer
}

func newBearerRegistry() *BearerRegistry {
	return &BearerRegistry{peers: make(map[string]*ATOTSPeer)}
}

func (r *BearerRegistry) Track(sessionID, atsURI string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.peers[sessionID] = &ATOTSPeer{SessionID: sessionID, ATOTSURI: atsURI, LastHeard: time.Now()}
}

func (r *BearerRegistry) Remove(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.peers, sessionID)
}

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

func (r *BearerRegistry) OnRxPDU(sessionID string, pdu subset037.PDU) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.peers[sessionID]; ok {
		p.FramesRx++
		p.LastSeq = pdu.Header.SeqNo
		p.LastHeard = time.Now()
	}
}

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
			"session_id": p.SessionID,
			"ats_uri":    p.ATOTSURI,
			"last_seq":   p.LastSeq,
			"frames_rx":  p.FramesRx,
			"frames_tx":  p.FramesTx,
			"last_heard": p.LastHeard.Format(time.RFC3339),
		})
	}
	return map[string]any{"ats_sessions": peers, "count": len(peers)}
}
