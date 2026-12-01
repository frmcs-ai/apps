// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"sort"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

// SessionDirection records who initiated a tracked session.
type SessionDirection int

const (
	SessionIncoming SessionDirection = iota
	SessionOutgoing
)

// SessionState reflects the current lifecycle phase of a tracked session.
type SessionState int

const (
	SessionPending SessionState = iota
	SessionActive
	SessionClosed
	SessionFailed
)

func (s SessionState) String() string {
	switch s {
	case SessionPending:
		return "pending"
	case SessionActive:
		return "active"
	case SessionClosed:
		return "closed"
	case SessionFailed:
		return "failed"
	}
	return "unknown"
}

// SessionEntry is a single tracked session in the Registry.
type SessionEntry struct {
	SessionId             obapp.SessionId
	Direction             SessionDirection
	State                 SessionState
	RemoteId              obapp.RemoteId
	CommunicationCategory obapp.CommunicationCategory
	NextHopIPAddress      *obapp.IpAddress
	DestAppIPAddress      *obapp.IpAddress
	LocalAppIPAddress     *obapp.IpAddress
	Cause                 obapp.ErrorCause
	Detail                string
	OpenedAt              time.Time
	ClosedAt              time.Time
}

// Registry is the shared state of a service's open OB_APP sessions.
type Registry struct {
	mu       sync.RWMutex
	sessions map[obapp.SessionId]*SessionEntry
}

func NewRegistry() *Registry {
	return &Registry{sessions: make(map[obapp.SessionId]*SessionEntry)}
}

func (r *Registry) Add(e SessionEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e.OpenedAt.IsZero() {
		e.OpenedAt = time.Now().UTC()
	}
	r.sessions[e.SessionId] = &e
}

func (r *Registry) Update(id obapp.SessionId, mutate func(*SessionEntry)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[id]
	if !ok {
		return false
	}
	mutate(s)
	return true
}

func (r *Registry) Get(id obapp.SessionId) (SessionEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sessions[id]
	if !ok {
		return SessionEntry{}, false
	}
	return *s, true
}

func (r *Registry) Remove(id obapp.SessionId) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, id)
}

func (r *Registry) Snapshot() []SessionEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SessionEntry, 0, len(r.sessions))
	for _, s := range r.sessions {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OpenedAt.Before(out[j].OpenedAt) })
	return out
}

func (r *Registry) Count() (total, pending, active, closed, failed int) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, s := range r.sessions {
		total++
		switch s.State {
		case SessionPending:
			pending++
		case SessionActive:
			active++
		case SessionClosed:
			closed++
		case SessionFailed:
			failed++
		}
	}
	return
}

// ─────────────────────────────────────────────────────────────
// CategoryRouter — accept/reject decision for incoming sessions
// based on CommunicationCategory. Default is reject.
// ─────────────────────────────────────────────────────────────

type CategoryPolicy int

const (
	PolicyAccept CategoryPolicy = iota
	PolicyReject
)

type CategoryRouter struct {
	accepted   map[obapp.CommunicationCategory]bool
	LocalAppIP obapp.IpAddress
}

func NewCategoryRouter(localAppIP obapp.IpAddress, categories ...obapp.CommunicationCategory) *CategoryRouter {
	r := &CategoryRouter{
		accepted:   make(map[obapp.CommunicationCategory]bool, len(categories)),
		LocalAppIP: localAppIP,
	}
	for _, c := range categories {
		r.accepted[c] = true
	}
	return r
}

func (r *CategoryRouter) Accept(cats ...obapp.CommunicationCategory) {
	for _, c := range cats {
		r.accepted[c] = true
	}
}

func (r *CategoryRouter) Decide(c obapp.CommunicationCategory) CategoryPolicy {
	if r == nil {
		return PolicyReject
	}
	if r.accepted[c] {
		return PolicyAccept
	}
	return PolicyReject
}

func (r *CategoryRouter) Categories() []obapp.CommunicationCategory {
	if r == nil {
		return nil
	}
	out := make([]obapp.CommunicationCategory, 0, len(r.accepted))
	for c := range r.accepted {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
