// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset147"
)

// Per-train TCMS federation state. Each incoming session represents
// one consist-network gateway reaching out to this trackside TCMS.
// The session's remote identity parses as an IEC 61375-2-5 URI (see
// libs/railway-common/subset147.ParseURI); we key session state by
// the consist/train tuple so multiple sessions from the same train
// coalesce into one view.

// ConsistPeer is the per-train bearer state.
type ConsistPeer struct {
	SessionID string
	Address   subset147.URIForm // parsed from the session remote ID
	FramesRx  int
	LastComID uint32 // last PD ComID seen — useful for operator dashboards
	LastSeq   uint32
	LastHeard time.Time
}

// ConsistRegistry tracks active train peers.
type ConsistRegistry struct {
	mu    sync.RWMutex
	peers map[string]*ConsistPeer
}

func newConsistRegistry() *ConsistRegistry {
	return &ConsistRegistry{peers: make(map[string]*ConsistPeer)}
}

// Track registers a new train peer. remoteID is taken verbatim from
// the TS_APP IncomingSessionNotifData; if it parses as a subset147
// URI we populate the address fields, otherwise the URI is empty
// and only SessionID + LastHeard are meaningful.
func (r *ConsistRegistry) Track(sessionID, remoteID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	addr, _ := subset147.ParseURI(remoteID) // ignore parse error — remote may not use consist URIs
	r.peers[sessionID] = &ConsistPeer{
		SessionID: sessionID,
		Address:   addr,
		LastHeard: time.Now(),
	}
}

func (r *ConsistRegistry) Remove(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.peers, sessionID)
}

// OnRx decodes a Subset-147 TRDP Process Data telegram received on
// a session and updates the peer's counters.
func (r *ConsistRegistry) OnRx(sessionID string, raw []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.peers[sessionID]
	if !ok {
		return nil, fmt.Errorf("tcms: PD telegram for unknown session %s", sessionID)
	}
	tel, err := subset147.Decode(raw)
	if err != nil {
		return nil, fmt.Errorf("tcms: subset147 decode: %w", err)
	}
	p.FramesRx++
	p.LastComID = tel.Header.ComID
	p.LastSeq = tel.Header.SeqNo
	p.LastHeard = time.Now()
	return tel.Payload, nil
}

func (r *ConsistRegistry) Snapshot() map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	peers := make([]map[string]any, 0, len(r.peers))
	for _, p := range r.peers {
		peers = append(peers, map[string]any{
			"session_id":  p.SessionID,
			"address":     p.Address.String(),
			"vehicle":     string(subset147.VehicleID(p.Address.Vehicle)),
			"consist":     string(subset147.ConsistID(p.Address.Consist)),
			"train":       p.Address.Train,
			"frames_rx":   p.FramesRx,
			"last_com_id": p.LastComID,
			"last_seq":    p.LastSeq,
			"last_heard":  p.LastHeard.Format(time.RFC3339),
		})
	}
	return map[string]any{
		"trains": len(r.peers),
		"peers":  peers,
	}
}
