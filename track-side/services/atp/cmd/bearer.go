// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset026"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset098"
)

// Bearer state tracked per remote peer (an on-board ETCS EVC for
// train sessions, or an adjacent RBC for RBC-RBC handover sessions).
// The ATP service uses CommunicationCategory to distinguish train-
// facing (Subset-037-3 packet-switched) from RBC-facing (Subset-098
// SAI) sessions.

// PeerKind tags the protocol profile for a bearer peer.
type PeerKind int

const (
	// PeerEVC — on-board ETCS client over Subset-037-3 PDU framing.
	PeerEVC PeerKind = iota
	// PeerRBC — adjacent Radio Block Centre over Subset-098 SAI
	// framing. Inter-RBC handover traffic.
	PeerRBC
)

func (k PeerKind) String() string {
	if k == PeerEVC {
		return "EVC"
	}
	return "RBC"
}

// Peer is the per-session bearer state.
type Peer struct {
	SessionID     string
	Kind          PeerKind
	LastSeq       uint32    // last received sequence
	LastHeard     time.Time // freshness tracker
	FramesRx      int
	FramesTx      int
	LastMessage   uint8
	PayloadErrors int
	SeqGuard      subset098.SequenceGuard // for RBC peers
}

// BearerRegistry tracks Peer state keyed by session ID.
type BearerRegistry struct {
	mu    sync.RWMutex
	peers map[string]*Peer
}

func newBearerRegistry() *BearerRegistry {
	return &BearerRegistry{peers: make(map[string]*Peer)}
}

// Track registers a new bearer peer for an accepted session.
func (r *BearerRegistry) Track(sessionID string, kind PeerKind) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.peers[sessionID] = &Peer{
		SessionID: sessionID,
		Kind:      kind,
		LastHeard: time.Now(),
	}
}

// Remove drops a peer (session closed).
func (r *BearerRegistry) Remove(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.peers, sessionID)
}

// OnRx processes a raw application-plane frame received on a session.
// For EVC peers the frame is a Subset-037-3 PDU; for RBC peers it is
// a Subset-098 SAI message. Returns the decoded payload (or an error).
func (r *BearerRegistry) OnRx(sessionID string, raw []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.peers[sessionID]
	if !ok {
		return nil, fmt.Errorf("atp: frame for unknown session %s", sessionID)
	}
	p.FramesRx++
	p.LastHeard = time.Now()

	switch p.Kind {
	case PeerEVC:
		pdu, _, err := subset037.Decode(raw)
		if err != nil {
			return nil, fmt.Errorf("atp: subset037 decode: %w", err)
		}
		p.LastSeq = pdu.Header.SeqNo
		if pdu.IsData() {
			msg, _, err := subset026.Decode(pdu.Payload)
			if err != nil {
				p.PayloadErrors++
				return nil, fmt.Errorf("atp: subset026 decode: %w", err)
			}
			if msgSchema, _ := subset026.SchemaFor(msg.ID); msgSchema.Direction != subset026.TrainToTrack {
				p.PayloadErrors++
				return nil, fmt.Errorf("atp: EVC sent track-to-train message %d", msg.ID)
			}
			p.LastMessage = msg.ID
		}
		return pdu.Payload, nil
	case PeerRBC:
		msg, err := subset098.Decode(raw)
		if err != nil {
			return nil, fmt.Errorf("atp: subset098 decode: %w", err)
		}
		if err := p.SeqGuard.Accept(msg.Header.SeqNo); err != nil {
			return nil, fmt.Errorf("atp: subset098 seq guard: %w", err)
		}
		p.LastSeq = uint32(msg.Header.SeqNo)
		return msg.Payload, nil
	}
	return nil, fmt.Errorf("atp: unknown peer kind")
}

// Snapshot returns a /status-friendly view of the bearer registry.
func (r *BearerRegistry) Snapshot() map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	evc, rbc := 0, 0
	peers := make([]map[string]any, 0, len(r.peers))
	for _, p := range r.peers {
		if p.Kind == PeerEVC {
			evc++
		} else {
			rbc++
		}
		peers = append(peers, map[string]any{
			"session_id":       p.SessionID,
			"kind":             p.Kind.String(),
			"last_seq":         p.LastSeq,
			"frames_rx":        p.FramesRx,
			"frames_tx":        p.FramesTx,
			"last_nid_message": p.LastMessage,
			"payload_errors":   p.PayloadErrors,
			"last_heard":       p.LastHeard.Format(time.RFC3339),
		})
	}
	return map[string]any{
		"evc_peers": evc,
		"rbc_peers": rbc,
		"peers":     peers,
	}
}

// peerKindForCategory maps the CommunicationCategory the FRMCS
// Trackside Gateway used to route an incoming session onto the
// bearer profile it speaks. Operators configure these strings via
// the -atp-accept-category flag; the mapping honours the defaults
// ("atp-etcs" / "atp-handover" → EVC; "rbc-rbc" → RBC).
func peerKindForCategory(cat string) PeerKind {
	if strings.Contains(cat, "rbc") {
		return PeerRBC
	}
	return PeerEVC
}
