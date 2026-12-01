// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"sort"
	"sync"
	"time"
)

// TS 24.380 floor priorities increase with importance. Zero is the normal
// default (clause 8.2.3.2); the pre-emptive values are local policy.
const (
	priorityNormal    = 0
	priorityImminent  = 224
	priorityEmergency = 255
)

type generalFloorState string

const (
	generalStartStop     generalFloorState = "G: Start-stop"
	generalFloorIdle     generalFloorState = "G: Floor Idle"
	generalFloorTaken    generalFloorState = "G: Floor Taken"
	generalPendingRevoke generalFloorState = "G: pending Floor Revoke"
	generalReleasing     generalFloorState = "G: Releasing"
	generalInitialising  generalFloorState = "G: Floor Initialising"
)

type participantFloorState string

const (
	participantStartStop         participantFloorState = "Start-stop"
	participantNotPermittedIdle  participantFloorState = "U: not permitted and Floor Idle"
	participantNotPermittedTaken participantFloorState = "U: not permitted and Floor Taken"
	participantPermitted         participantFloorState = "U: permitted"
	participantPendingRevoke     participantFloorState = "U: pending Floor Revoke"
	participantNotPermittedMedia participantFloorState = "U: not permitted but sends media"
	participantQueued            participantFloorState = "U: queued"
	participantReleasing         participantFloorState = "Releasing"
	participantInitiating        participantFloorState = "U: not permitted and initiating"
)

type floorDecision string

const (
	floorGranted    floorDecision = "granted"
	floorQueued     floorDecision = "queued"
	floorPreempting floorDecision = "preempting"
	floorDenied     floorDecision = "denied"
)

// Rejection causes from TS 24.380 clause 8.2.6.2.
const (
	rejectAnotherHasPermission uint16 = 1
	rejectInternalError        uint16 = 2
	rejectOnlyParticipant      uint16 = 3
	rejectRetryAfter           uint16 = 4
	rejectReceiveOnly          uint16 = 5
	rejectNoResources          uint16 = 6
	rejectQueueFull            uint16 = 7
	rejectOther                uint16 = 255
)

type floorRequestResult struct {
	Decision      floorDecision
	RejectCause   uint16
	QueuePosition int
	Revoke        string
}

type floorConfig struct {
	Queueing          bool
	MaxQueue          int
	EndMedia          time.Duration // T1
	MaxBurst          time.Duration // T2
	RevokeGrace       time.Duration // T3
	GrantRetry        time.Duration // T20
	GrantRetryLimit   int
	UnauthorisedMedia time.Duration // T8
}

func defaultFloorConfig() floorConfig {
	return floorConfig{
		Queueing:          true,
		MaxQueue:          100,
		EndMedia:          2 * time.Second,
		MaxBurst:          30 * time.Second,
		RevokeGrace:       3 * time.Second,
		GrantRetry:        500 * time.Millisecond,
		GrantRetryLimit:   3,
		UnauthorisedMedia: time.Second,
	}
}

type floorParticipant struct {
	URI          string
	Priority     int
	State        participantFloorState
	ReceiveOnly  bool
	Queueing     bool
	MediaEnabled bool
	SSRC         uint32
	AudioSSRC    uint32
	T1           time.Time
	T2           time.Time
	T8           time.Time
	T20          time.Time
	C20          int
}

type pending struct {
	uri      string
	priority int
	order    uint64
}

type callFloor struct {
	broadcast    bool   // TS 24.379 4.12 broadcast group call
	originator   string // its only permitted transmitter
	holder       string
	holderPri    int
	queue        []pending
	participants map[string]int // retained for existing callers/status compatibility
	members      map[string]*floorParticipant
	state        generalFloorState
	config       floorConfig
	startedAt    time.Time
	queueOrder   uint64
	revokeTarget string
	revokeUntil  time.Time
	sequence     uint16
}

// FloorController implements the TS 24.380 clause 6.3.4 general arbitration
// states and clause 6.3.5 per-participant basic states. Optional dual-floor,
// multi-talker, MBMS, and off-network state machines are separate profiles.
type FloorController struct {
	onBroadcastComplete func(callID string)
	mu                  sync.Mutex
	calls               map[string]*callFloor
}

var floor = &FloorController{calls: make(map[string]*callFloor)}

func (f *FloorController) ensureCall(callID string) *callFloor {
	if f.calls == nil {
		f.calls = make(map[string]*callFloor)
	}
	c := f.calls[callID]
	if c == nil {
		c = &callFloor{
			participants: make(map[string]int),
			members:      make(map[string]*floorParticipant),
			state:        generalFloorIdle,
			config:       defaultFloorConfig(),
			startedAt:    time.Now(),
		}
		f.calls[callID] = c
	}
	if c.participants == nil {
		c.participants = make(map[string]int)
	}
	if c.members == nil {
		c.members = make(map[string]*floorParticipant)
	}
	if c.config.MaxQueue == 0 {
		c.config = defaultFloorConfig()
	}
	if c.state == "" {
		c.state = generalFloorIdle
	}
	if c.startedAt.IsZero() {
		c.startedAt = time.Now()
	}
	return c
}

// AddParticipant creates the per-participant basic state-machine instance.
// It is idempotent and preserves live state on SIP retransmission.
func (f *FloorController) AddParticipant(callID, uri string, priority int) {
	f.AddParticipantWithPolicy(callID, uri, priority, false, true)
}

func (f *FloorController) AddParticipantWithPolicy(callID, uri string, priority int, receiveOnly, queueing bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.ensureCall(callID)
	c.participants[uri] = priority
	if p := c.members[uri]; p != nil {
		p.Priority, p.ReceiveOnly, p.Queueing = priority, receiveOnly, queueing
		return
	}
	state := participantNotPermittedIdle
	if c.holder != "" {
		state = participantNotPermittedTaken
	}
	c.members[uri] = &floorParticipant{
		URI: uri, Priority: priority, State: state, ReceiveOnly: receiveOnly,
		Queueing: queueing, MediaEnabled: true,
	}
}

func (f *FloorController) SetSSRC(callID, uri string, controlSSRC, audioSSRC uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.ensureCall(callID)
	if p := c.members[uri]; p != nil {
		p.SSRC, p.AudioSSRC = controlSSRC, audioSSRC
	}
}

// RequestFloor is the legacy convenience API. It returns true only when the
// requester is permitted immediately; a pre-emption first enters the required
// pending-revoke grace state and therefore returns false.
func (f *FloorController) RequestFloor(callID, uri string) bool {
	return f.RequestFloorAt(callID, uri, -1, time.Now()).Decision == floorGranted
}

func (f *FloorController) RequestFloorAt(callID, uri string, requestedPriority int, now time.Time) floorRequestResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.calls[callID]
	if !ok {
		return floorRequestResult{Decision: floorDenied, RejectCause: rejectInternalError}
	}
	c = f.ensureCall(callID)
	p := c.members[uri]
	if p == nil {
		return floorRequestResult{Decision: floorDenied, RejectCause: rejectOther}
	}
	if p.ReceiveOnly {
		return floorRequestResult{Decision: floorDenied, RejectCause: rejectReceiveOnly}
	}
	if c.broadcast && uri != c.originator {
		// TS 24.379 4.12 / TS 24.380 7.2.3.2.9: in a broadcast group call
		// only the originating user may request the floor.
		return floorRequestResult{Decision: floorDenied, RejectCause: rejectOther}
	}
	priority := p.Priority
	if requestedPriority >= 0 && requestedPriority < 256 {
		priority = requestedPriority
	}
	if c.state == generalReleasing || p.State == participantReleasing {
		return floorRequestResult{Decision: floorDenied, RejectCause: rejectInternalError}
	}
	if c.holder == uri {
		p.T20 = now.Add(c.config.GrantRetry)
		return floorRequestResult{Decision: floorGranted}
	}
	if c.holder == "" {
		f.grantLocked(c, uri, priority, now)
		return floorRequestResult{Decision: floorGranted}
	}
	if priority > c.holderPri && c.state != generalPendingRevoke {
		pos := f.enqueueLocked(c, uri, priority, true)
		c.state = generalPendingRevoke
		c.revokeTarget = c.holder
		c.revokeUntil = now.Add(c.config.RevokeGrace)
		if old := c.members[c.holder]; old != nil {
			old.State = participantPendingRevoke
			old.T1 = time.Time{}
			old.T20 = time.Time{}
		}
		return floorRequestResult{Decision: floorPreempting, QueuePosition: pos, Revoke: c.holder}
	}
	if !c.config.Queueing || !p.Queueing {
		return floorRequestResult{Decision: floorDenied, RejectCause: rejectAnotherHasPermission}
	}
	if c.config.MaxQueue > 0 && len(c.queue) >= c.config.MaxQueue && f.queuePosition(c, uri) == 0 {
		return floorRequestResult{Decision: floorDenied, RejectCause: rejectQueueFull}
	}
	return floorRequestResult{Decision: floorQueued, QueuePosition: f.enqueueLocked(c, uri, priority, false)}
}

func (f *FloorController) enqueueLocked(c *callFloor, uri string, priority int, front bool) int {
	for i := range c.queue {
		if c.queue[i].uri == uri {
			c.queue[i].priority = priority
			if front {
				c.queue[i].order = 0
			}
			f.sortQueue(c)
			if p := c.members[uri]; p != nil {
				p.State = participantQueued
			}
			return f.queuePosition(c, uri)
		}
	}
	c.queueOrder++
	order := c.queueOrder
	if front {
		order = 0
	}
	c.queue = append(c.queue, pending{uri: uri, priority: priority, order: order})
	f.sortQueue(c)
	if p := c.members[uri]; p != nil {
		p.State = participantQueued
	}
	return f.queuePosition(c, uri)
}

func (f *FloorController) sortQueue(c *callFloor) {
	sort.SliceStable(c.queue, func(i, j int) bool {
		if c.queue[i].priority != c.queue[j].priority {
			return c.queue[i].priority > c.queue[j].priority
		}
		return c.queue[i].order < c.queue[j].order
	})
}

func (f *FloorController) queuePosition(c *callFloor, uri string) int {
	for i := range c.queue {
		if c.queue[i].uri == uri {
			return i + 1
		}
	}
	return 0
}

func (f *FloorController) grantLocked(c *callFloor, uri string, priority int, now time.Time) {
	c.holder, c.holderPri = uri, priority
	c.state = generalFloorTaken
	c.revokeTarget = ""
	c.revokeUntil = time.Time{}
	for _, p := range c.members {
		p.State = participantNotPermittedTaken
	}
	if p := c.members[uri]; p != nil {
		p.State = participantPermitted
		p.T20 = now.Add(c.config.GrantRetry)
		p.C20 = 1
	}
}

func (f *FloorController) promoteLocked(c *callFloor, now time.Time) string {
	c.holder, c.holderPri = "", 0
	if len(c.queue) == 0 {
		c.state = generalFloorIdle
		c.revokeTarget = ""
		c.revokeUntil = time.Time{}
		for _, p := range c.members {
			p.State = participantNotPermittedIdle
		}
		return ""
	}
	next := c.queue[0]
	c.queue = c.queue[1:]
	f.grantLocked(c, next.uri, next.priority, now)
	return next.uri
}

// ReleaseFloor handles both a permitted participant releasing the floor and a
// queued participant cancelling its own request (clause 8.2.7).
func (f *FloorController) ReleaseFloor(callID, uri string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.calls[callID]
	if !ok {
		return ""
	}
	if c.holder != uri {
		f.removeQueuedLocked(c, uri)
		return ""
	}
	if p := c.members[uri]; p != nil {
		p.T1, p.T2, p.T20 = time.Time{}, time.Time{}, time.Time{}
	}
	if c.broadcast && uri == c.originator {
		// The originator's transmission is complete: nobody else may
		// take the floor, the session ends (4.12; 6.3.8.1 item 2).
		c.holder, c.holderPri = "", 0
		c.queue = nil
		if f.onBroadcastComplete != nil {
			go f.onBroadcastComplete(callID)
		}
		return ""
	}
	return f.promoteLocked(c, time.Now())
}

func (f *FloorController) removeQueuedLocked(c *callFloor, uri string) bool {
	for i := range c.queue {
		if c.queue[i].uri == uri {
			c.queue = append(c.queue[:i], c.queue[i+1:]...)
			if p := c.members[uri]; p != nil {
				if c.holder == "" {
					p.State = participantNotPermittedIdle
				} else {
					p.State = participantNotPermittedTaken
				}
			}
			return true
		}
	}
	return false
}

func (f *FloorController) QueuePosition(callID, uri string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.calls[callID]; c != nil {
		return f.queuePosition(c, uri)
	}
	return 0
}

func (f *FloorController) SetMediaEnabled(callID, uri string, enabled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.calls[callID]; c != nil {
		if p := c.members[uri]; p != nil {
			p.MediaEnabled = enabled
		}
	}
}

// ReceiveMedia drives T1/T2 for a permitted talker and T8 for a participant
// sending without permission.
func (f *FloorController) ReceiveMedia(callID, uri string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls[callID]
	if c == nil || c.members[uri] == nil {
		return false
	}
	p := c.members[uri]
	if c.holder != uri || p.State != participantPermitted {
		p.State = participantNotPermittedMedia
		p.T8 = now.Add(c.config.UnauthorisedMedia)
		return false
	}
	p.T1 = now.Add(c.config.EndMedia)
	if p.T2.IsZero() {
		p.T2 = now.Add(c.config.MaxBurst)
	}
	p.T20 = time.Time{}
	return true
}

type floorTimerEvent struct {
	Type        string
	CallID      string
	Participant string
	NewHolder   string
	Cause       uint16
}

// Tick advances normative timers without spawning one goroutine per radio.
func (f *FloorController) Tick(now time.Time) []floorTimerEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	var events []floorTimerEvent
	for callID, c := range f.calls {
		if c.state == generalPendingRevoke && !c.revokeUntil.IsZero() && !now.Before(c.revokeUntil) {
			old := c.holder
			newHolder := f.promoteLocked(c, now)
			events = append(events, floorTimerEvent{Type: "T3", CallID: callID, Participant: old, NewHolder: newHolder, Cause: 4})
			continue
		}
		if c.holder == "" {
			continue
		}
		p := c.members[c.holder]
		if p == nil {
			continue
		}
		if !p.T2.IsZero() && !now.Before(p.T2) {
			p.T2 = time.Time{}
			p.State = participantPendingRevoke
			c.state = generalPendingRevoke
			c.revokeTarget = p.URI
			c.revokeUntil = now.Add(c.config.RevokeGrace)
			events = append(events, floorTimerEvent{Type: "T2", CallID: callID, Participant: p.URI, Cause: 2})
			continue
		}
		if !p.T1.IsZero() && !now.Before(p.T1) {
			old := p.URI
			newHolder := f.promoteLocked(c, now)
			events = append(events, floorTimerEvent{Type: "T1", CallID: callID, Participant: old, NewHolder: newHolder})
			continue
		}
		if !p.T20.IsZero() && !now.Before(p.T20) && p.C20 < c.config.GrantRetryLimit {
			p.C20++
			p.T20 = now.Add(c.config.GrantRetry)
			events = append(events, floorTimerEvent{Type: "T20", CallID: callID, Participant: p.URI})
		}
	}
	return events
}

func (f *FloorController) BeginRelease(callID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.calls[callID]; c != nil {
		c.state = generalReleasing
		for _, p := range c.members {
			p.State = participantReleasing
		}
	}
}

// SetBroadcast marks a call as a broadcast group call (TS 24.379 4.12)
// whose only permitted transmitter is the originator.
func (f *FloorController) SetBroadcast(callID, originator string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.ensureCall(callID)
	c.broadcast, c.originator = true, originator
}

// IsBroadcast reports the broadcast mark and originator of a call.
func (f *FloorController) IsBroadcast(callID string) (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.calls[callID]
	if !ok {
		return false, ""
	}
	return c.broadcast, c.originator
}

// OnBroadcastComplete registers the hook run when the originator of a
// broadcast group call releases the floor (the transmission is
// complete, so is the call — TS 24.379 4.12, 6.3.8.1).
func (f *FloorController) OnBroadcastComplete(fn func(callID string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onBroadcastComplete = fn
}

func (f *FloorController) RemoveCall(callID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.calls, callID)
}

func (f *FloorController) nextSequence(callID string) uint16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.ensureCall(callID)
	c.sequence++
	return c.sequence
}

func (f *FloorController) Snapshot() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]map[string]any, 0, len(f.calls))
	for id, c := range f.calls {
		queue := make([]map[string]any, 0, len(c.queue))
		for i, q := range c.queue {
			queue = append(queue, map[string]any{"uri": q.uri, "priority": q.priority, "position": i + 1})
		}
		members := make([]map[string]any, 0, len(c.members))
		for _, p := range c.members {
			members = append(members, map[string]any{
				"uri": p.URI, "priority": p.Priority, "state": p.State,
				"receive_only": p.ReceiveOnly, "queueing": p.Queueing,
				"media_enabled": p.MediaEnabled, "control_ssrc": p.SSRC,
			})
		}
		sort.Slice(members, func(i, j int) bool { return members[i]["uri"].(string) < members[j]["uri"].(string) })
		out = append(out, map[string]any{
			"call_id": id, "general_state": c.state, "holder": c.holder,
			"holder_pri": c.holderPri, "participants": len(c.participants),
			"participant_states": members, "queue": queue,
			"revoke_target": c.revokeTarget, "age_s": int(time.Since(c.startedAt).Seconds()),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["call_id"].(string) < out[j]["call_id"].(string) })
	return map[string]any{"active_calls": out}
}
