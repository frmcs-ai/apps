// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"sort"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

// SessionDirection records who initiated a tracked session.
type SessionDirection int

const (
	// SessionIncoming: the session was opened by a remote party and
	// accepted (or rejected) by this service. Always present when
	// OnIncomingSession is invoked.
	SessionIncoming SessionDirection = iota
	// SessionOutgoing: the session was opened by this service via
	// tsapp.Client.OpenSession.
	SessionOutgoing
)

// SessionState reflects the current lifecycle phase of a tracked
// session.
type SessionState int

const (
	// SessionPending: the session has been acknowledged (accepted
	// incoming, or OpenSession returned 201) but no final answer yet.
	SessionPending SessionState = iota
	// SessionActive: the session reached its E2E success state via
	// openSessionFinalAnswerNotif (for outgoing) or directly (for
	// incoming accepted sessions).
	SessionActive
	// SessionClosed: the session has been closed — either by a
	// sessionClosureNotif event, or by a deliberate Close call.
	SessionClosed
	// SessionFailed: the session failed or was declined.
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

// SessionEntry is a single tracked session in the Registry. Fields
// are populated from the TsEventType stream as the session progresses.
type SessionEntry struct {
	SessionId             tsapp.SessionId
	Direction             SessionDirection
	State                 SessionState
	RemoteId              tsapp.RemoteId
	CommunicationCategory tsapp.CommunicationCategory
	NextHopIPAddress      *tsapp.IpAddress
	DestAppIPAddress      *tsapp.IpAddress
	LocalAppIPAddress     *tsapp.IpAddress
	Cause                 tsapp.ErrorCause // set on failed/declined/closed
	Detail                string
	OpenedAt              time.Time
	ClosedAt              time.Time
}

// Registry is the shared state of a service's open TS_APP sessions.
// Concurrent-safe.
type Registry struct {
	mu       sync.RWMutex
	sessions map[tsapp.SessionId]*SessionEntry
}

// NewRegistry builds an empty Registry.
func NewRegistry() *Registry {
	return &Registry{sessions: make(map[tsapp.SessionId]*SessionEntry)}
}

// Add records a new session in the registry. Safe to call for both
// incoming (after the app has decided to accept) and outgoing (after
// OpenSession has returned a sessionId).
func (r *Registry) Add(e SessionEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e.OpenedAt.IsZero() {
		e.OpenedAt = time.Now().UTC()
	}
	r.sessions[e.SessionId] = &e
}

// Update applies a mutation under the registry lock.
func (r *Registry) Update(id tsapp.SessionId, mutate func(*SessionEntry)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[id]
	if !ok {
		return false
	}
	mutate(s)
	return true
}

// Get returns a copy of the entry and whether it was found.
func (r *Registry) Get(id tsapp.SessionId) (SessionEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sessions[id]
	if !ok {
		return SessionEntry{}, false
	}
	return *s, true
}

// Remove deletes a session entry.
func (r *Registry) Remove(id tsapp.SessionId) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, id)
}

// Snapshot returns a time-ordered copy of all entries (oldest first).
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

// Count returns the number of sessions currently tracked in each state.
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
// CategoryRouter — maps CommunicationCategory values to handler
// policy (accept vs reject for incoming) and registers service-level
// defaults.
// ─────────────────────────────────────────────────────────────

// CategoryPolicy is the decision returned by a CategoryRouter when an
// incoming session notification arrives.
type CategoryPolicy int

const (
	// PolicyAccept: the service accepts the incoming session.
	// IncomingSessionNotificationResponseData uses Accept() with the
	// supplied local application IP.
	PolicyAccept CategoryPolicy = iota
	// PolicyReject: the service rejects the session. Reject() is
	// sent back.
	PolicyReject
)

// CategoryRouter decides whether to accept or reject an incoming
// session based on its CommunicationCategory. The default policy
// (used when no category matches) is PolicyReject — services opt in
// to the categories they serve.
type CategoryRouter struct {
	accepted map[tsapp.CommunicationCategory]bool
	// LocalAppIP is returned on PolicyAccept. Required if at least
	// one category is accepted.
	LocalAppIP tsapp.IpAddress
}

// NewCategoryRouter constructs a router that accepts the given
// categories and uses localAppIP in accepted responses.
func NewCategoryRouter(localAppIP tsapp.IpAddress, categories ...tsapp.CommunicationCategory) *CategoryRouter {
	r := &CategoryRouter{
		accepted:   make(map[tsapp.CommunicationCategory]bool, len(categories)),
		LocalAppIP: localAppIP,
	}
	for _, c := range categories {
		r.accepted[c] = true
	}
	return r
}

// Accept extends the accept set.
func (r *CategoryRouter) Accept(cats ...tsapp.CommunicationCategory) {
	for _, c := range cats {
		r.accepted[c] = true
	}
}

// Decide returns the policy for a given category.
func (r *CategoryRouter) Decide(c tsapp.CommunicationCategory) CategoryPolicy {
	if r == nil {
		return PolicyReject
	}
	if r.accepted[c] {
		return PolicyAccept
	}
	return PolicyReject
}

// Categories returns the accepted category set as a sorted slice
// (useful for logging service capabilities at startup).
func (r *CategoryRouter) Categories() []tsapp.CommunicationCategory {
	if r == nil {
		return nil
	}
	out := make([]tsapp.CommunicationCategory, 0, len(r.accepted))
	for c := range r.accepted {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
