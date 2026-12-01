// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcpttfloor"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// sendTimeout bounds one best-effort frame transmission from the
// background receive/ticker loops, so a wedged Bearer cannot hang them.
const sendTimeout = 2 * time.Second

// Client is one peer's off-network MCPTT participation on one group: it
// runs the group-call announcement/discovery procedure, the
// call-control role and its handover, and (while it holds that role)
// off-network floor arbitration — see doc.go for exactly which parts of
// TS 24.379 clause 15 / TS 24.380 clause 10 this reconstructs versus
// substantiates independently.
//
// A Client handles one call on its configured Group at a time. The zero
// value is not usable; construct with NewClient.
type Client struct {
	cfg Config

	mu                 sync.Mutex
	started            bool
	haveCall           bool
	callID             string
	controller         mcxid.MCServiceID
	isController       bool
	emergency          bool
	imminentPeril      bool
	lastControllerSeen time.Time
	lastAnnounce       time.Time
	seq                uint32
	peers              map[mcxid.MCServiceID]time.Time
	arbiter            *floorState
	floorHolder        mcxid.MCServiceID
	floorPriority      Priority

	events chan Event
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewClient validates cfg and returns a Client that is not yet
// listening or transmitting — call StartCall or Join to begin.
func NewClient(cfg Config) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Client{
		cfg:    cfg,
		peers:  map[mcxid.MCServiceID]time.Time{},
		events: make(chan Event, 64),
	}, nil
}

// Events delivers what this client observes: call discovery, controller
// handover, floor grants/denials/revocations. Best-effort — see Event.
func (c *Client) Events() <-chan Event { return c.events }

// action is one side effect produced while holding c.mu: a frame to
// broadcast and/or an event to surface, applied after the lock is
// released so the bearer and the events channel are never touched while
// holding it.
type action struct {
	frame *Envelope
	event *Event
}

// StartCall originates a new off-network group call on cfg.Group and
// makes this client its call-controlling function (TS 24.379 clause 15:
// the client that originates the call takes on call control). It begins
// broadcasting the periodic announcement immediately.
func (c *Client) StartCall(emergency, imminentPeril bool) (string, error) {
	c.mu.Lock()
	if c.haveCall {
		c.mu.Unlock()
		return "", errors.New("mcoffnet: a call is already active on this client")
	}
	callID := c.cfg.IDGen()
	c.haveCall = true
	c.callID = callID
	c.controller = c.cfg.Self
	c.isController = true
	c.emergency, c.imminentPeril = emergency, imminentPeril
	c.arbiter = newFloorState()
	c.lastControllerSeen = c.cfg.Now()
	c.lastAnnounce = time.Time{} // zero: the first tick announces immediately
	needStart := !c.started
	c.started = true
	c.mu.Unlock()
	if needStart {
		c.startLoops()
	}
	return callID, nil
}

// Join starts this client listening on cfg.Group without originating a
// call. A call already under way is discovered passively, from the
// controller's next periodic re-announcement (this package's
// late-joiner support is passive only — see doc.go).
func (c *Client) Join() error {
	c.mu.Lock()
	needStart := !c.started
	c.started = true
	c.mu.Unlock()
	if needStart {
		c.startLoops()
	}
	return nil
}

// RequestFloor asks for the floor at priority. If this client is itself
// the call controller it arbitrates locally (there is no one else to
// ask); otherwise it sends a FloorRequest to the controller. An
// emergency-priority request pre-empts a lower-priority current holder
// (floor.go's HandleRequest).
func (c *Client) RequestFloor(ctx context.Context, prio Priority) error {
	c.mu.Lock()
	if !c.haveCall {
		c.mu.Unlock()
		return errors.New("mcoffnet: no active call to request the floor on")
	}
	if c.isController {
		now := c.cfg.Now()
		outs := c.arbiter.HandleRequest(c.cfg.Self, prio, now)
		actions := c.applyArbiterOutputsLocked(outs, now)
		c.mu.Unlock()
		c.dispatch(actions)
		return nil
	}
	group, callID, controller := c.cfg.Group, c.callID, c.controller
	c.mu.Unlock()
	fm := &mcpttfloor.Message{Subtype: mcpttfloor.FloorRequest, Fields: []mcpttfloor.Field{
		mcpttfloor.StringField(mcpttfloor.FieldUserID, string(c.cfg.Self)),
		mcpttfloor.FloorPriorityField(uint8(prio)),
	}}
	env := &Envelope{Type: MsgFloorControl, GroupID: group, CallID: callID, Origin: c.cfg.Self, ControllerID: controller, Floor: fm}
	return c.sendEnvelope(ctx, env)
}

// EmergencyAlert raises this client to emergency (or imminent-peril)
// priority and immediately requests the floor at that priority. The
// on-network procedure (TS 24.379 clause 12) separates the alert
// notification from taking the floor because a server relays the alert
// independently of media; off-network there is no server to relay
// through, so this package folds the alert into the priority already
// carried on the floor request — see doc.go.
func (c *Client) EmergencyAlert(ctx context.Context, imminentPeril bool) error {
	prio := PriorityEmergency
	if imminentPeril {
		prio = PriorityImminentPeril
	}
	c.mu.Lock()
	if c.isController {
		if imminentPeril {
			c.imminentPeril = true
		} else {
			c.emergency = true
		}
	}
	c.mu.Unlock()
	return c.RequestFloor(ctx, prio)
}

// ReleaseFloor gives up the floor this client currently holds.
func (c *Client) ReleaseFloor(ctx context.Context) error {
	c.mu.Lock()
	if !c.haveCall {
		c.mu.Unlock()
		return errors.New("mcoffnet: no active call to release the floor on")
	}
	if c.isController {
		now := c.cfg.Now()
		outs := c.arbiter.HandleRelease(c.cfg.Self, now)
		actions := c.applyArbiterOutputsLocked(outs, now)
		c.mu.Unlock()
		c.dispatch(actions)
		return nil
	}
	group, callID, controller := c.cfg.Group, c.callID, c.controller
	c.mu.Unlock()
	fm := &mcpttfloor.Message{Subtype: mcpttfloor.FloorRelease, Fields: []mcpttfloor.Field{
		mcpttfloor.StringField(mcpttfloor.FieldUserID, string(c.cfg.Self)),
	}}
	env := &Envelope{Type: MsgFloorControl, GroupID: group, CallID: callID, Origin: c.cfg.Self, ControllerID: controller, Floor: fm}
	return c.sendEnvelope(ctx, env)
}

// FloorHolder reports who this client currently believes holds the
// floor (empty when idle), and at what priority.
func (c *Client) FloorHolder() (mcxid.MCServiceID, Priority) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.floorHolder, c.floorPriority
}

// IsController reports whether this client currently holds the
// call-control role for its active call.
func (c *Client) IsController() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.isController
}

// Controller reports who this client currently believes controls the
// call.
func (c *Client) Controller() mcxid.MCServiceID {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.controller
}

// Leave gracefully ends this client's participation. If it was the
// controller it releases the call for everyone (MsgGroupCallEnd) — a
// deliberate release, distinct from Close, which simulates the client
// simply going silent (used to exercise controller handover; a
// production radio dropping off-network without a graceful release is
// exactly that case).
func (c *Client) Leave(ctx context.Context) error {
	c.mu.Lock()
	if !c.haveCall {
		c.mu.Unlock()
		return nil
	}
	wasController := c.isController
	group, callID, self := c.cfg.Group, c.callID, c.cfg.Self
	c.resetCallLocked()
	c.mu.Unlock()
	if wasController {
		env := &Envelope{Type: MsgGroupCallEnd, GroupID: group, CallID: callID, Origin: self, ControllerID: self}
		return c.sendEnvelope(ctx, env)
	}
	return nil
}

// Close stops this client's background loops and closes its bearer
// without announcing a release — modelling a peer that has simply gone
// silent (out of range, crashed, powered off) rather than one that
// gracefully left (Leave). Idempotent.
func (c *Client) Close() error {
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.wg.Wait()
	return c.cfg.Bearer.Close()
}

func (c *Client) resetCallLocked() {
	c.haveCall = false
	c.callID = ""
	c.controller = ""
	c.isController = false
	c.emergency, c.imminentPeril = false, false
	c.arbiter = nil
	c.floorHolder = ""
	c.floorPriority = 0
}

// ── background loops ─────────────────────────────────────────────────

func (c *Client) startLoops() {
	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
	c.wg.Add(2)
	go c.receiveLoop(ctx)
	go c.tickerLoop(ctx)
}

func (c *Client) receiveLoop(ctx context.Context) {
	defer c.wg.Done()
	for {
		frame, err := c.cfg.Bearer.Recv(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue // transient bearer error: keep listening
		}
		env, err := UnmarshalEnvelope(frame)
		if err != nil {
			continue // malformed frame from the medium: drop, don't crash the loop
		}
		c.dispatch(c.handle(env))
	}
}

func (c *Client) tickerLoop(ctx context.Context) {
	defer c.wg.Done()
	period := c.cfg.AnnounceInterval
	if c.cfg.FloorMaxHold < period {
		period = c.cfg.FloorMaxHold
	}
	period /= 4
	if period <= 0 {
		period = time.Millisecond
	}
	t := time.NewTicker(period)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.dispatch(c.onTick())
		}
	}
}

// handle processes one inbound envelope and returns the resulting
// actions. Self-transmissions and traffic for another group are dropped
// here (see Bearer.Recv's doc comment on why this, not the transport,
// is where self-echo is filtered).
func (c *Client) handle(env *Envelope) []action {
	if env.Origin == c.cfg.Self || env.GroupID != c.cfg.Group {
		return nil
	}
	now := c.cfg.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.peers[env.Origin] = now
	if !c.started {
		return nil
	}
	switch env.Type {
	case MsgGroupCallAnnouncement:
		return c.onAnnouncementLocked(env, now)
	case MsgGroupCallEnd:
		return c.onCallEndLocked(env, now)
	case MsgFloorControl:
		return c.onFloorLocked(env, now)
	case MsgParticipantPresence:
		return nil // peers[env.Origin] is already updated above; nothing else to do
	default:
		return nil
	}
}

func (c *Client) onAnnouncementLocked(env *Envelope, now time.Time) []action {
	if !c.haveCall {
		c.haveCall = true
		c.callID = env.CallID
		c.controller = env.ControllerID
		c.isController = env.ControllerID == c.cfg.Self
		c.emergency, c.imminentPeril = env.Emergency, env.ImminentPeril
		c.lastControllerSeen = now
		return []action{{event: &Event{Kind: EventCallDiscovered, CallID: env.CallID, Who: env.ControllerID, At: now}}}
	}
	if env.CallID != c.callID {
		return nil // a different call on the same group: one active call per client
	}
	if env.ControllerID == c.controller {
		if env.Origin == c.controller {
			c.lastControllerSeen = now
		}
		c.emergency, c.imminentPeril = env.Emergency, env.ImminentPeril
		return nil
	}
	if now.Sub(c.lastControllerSeen) > c.cfg.ControllerTimeout {
		old := c.controller
		c.controller = env.ControllerID
		c.isController = env.ControllerID == c.cfg.Self
		c.lastControllerSeen = now
		if !c.isController {
			c.arbiter = nil
		}
		return []action{{event: &Event{Kind: EventControllerChanged, CallID: c.callID, Who: env.ControllerID, Cause: "took over from " + string(old), At: now}}}
	}
	return nil
}

func (c *Client) onCallEndLocked(env *Envelope, now time.Time) []action {
	if !c.haveCall || env.CallID != c.callID || env.Origin != c.controller {
		return nil
	}
	c.resetCallLocked()
	return []action{{event: &Event{Kind: EventCallEnded, CallID: env.CallID, Who: env.Origin, At: now}}}
}

func (c *Client) onFloorLocked(env *Envelope, now time.Time) []action {
	if !c.haveCall || env.CallID != c.callID || env.Floor == nil {
		return nil
	}
	fm := env.Floor
	requester := mcxid.MCServiceID(env.Origin)
	if raw, ok := fm.First(mcpttfloor.FieldUserID); ok && len(raw) > 0 {
		requester = mcxid.MCServiceID(raw)
	}
	switch fm.Subtype.Base() {
	case mcpttfloor.FloorRequest:
		if !c.isController || c.arbiter == nil {
			return nil // not this call's arbitrator; the real controller will answer
		}
		return c.applyArbiterOutputsLocked(c.arbiter.HandleRequest(requester, Priority(fm.Priority()), now), now)
	case mcpttfloor.FloorRelease:
		if !c.isController || c.arbiter == nil {
			return nil
		}
		return c.applyArbiterOutputsLocked(c.arbiter.HandleRelease(requester, now), now)
	case mcpttfloor.FloorGranted:
		if env.Origin != c.controller {
			return nil // only the arbitrator's own broadcasts are authoritative
		}
		c.floorHolder, c.floorPriority = requester, Priority(fm.Priority())
		return []action{{event: &Event{Kind: EventFloorGranted, CallID: c.callID, Who: requester, Priority: c.floorPriority, At: now}}}
	case mcpttfloor.FloorTaken:
		if env.Origin != c.controller {
			return nil
		}
		c.floorHolder, c.floorPriority = requester, Priority(fm.Priority())
		return nil // FloorGranted already carried the event; Taken is the wire-level echo
	case mcpttfloor.FloorDeny:
		if env.Origin != c.controller {
			return nil
		}
		return []action{{event: &Event{Kind: EventFloorDenied, CallID: c.callID, Who: requester, At: now}}}
	case mcpttfloor.FloorRevoke:
		if env.Origin != c.controller {
			return nil
		}
		if requester == c.floorHolder {
			c.floorHolder = ""
		}
		return []action{{event: &Event{Kind: EventFloorRevoked, CallID: c.callID, Who: requester, At: now}}}
	case mcpttfloor.FloorIdle:
		if env.Origin != c.controller {
			return nil
		}
		c.floorHolder = ""
		return []action{{event: &Event{Kind: EventFloorIdle, CallID: c.callID, At: now}}}
	default:
		return nil // queue-position-info and anything else: informational only
	}
}

func (c *Client) onTick() []action {
	now := c.cfg.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.haveCall {
		return nil
	}
	var actions []action
	if c.isController {
		if now.Sub(c.lastAnnounce) >= c.cfg.AnnounceInterval {
			c.seq++
			actions = append(actions, action{frame: c.announceEnvelopeLocked()})
			c.lastAnnounce = now
		}
		if c.arbiter != nil {
			actions = append(actions, c.applyArbiterOutputsLocked(c.arbiter.ReclaimIfExpired(now, c.cfg.FloorMaxHold), now)...)
		}
		return actions
	}
	if now.Sub(c.lastControllerSeen) > c.cfg.ControllerTimeout && c.iAmLowestKnownPeerLocked(now) {
		old := c.controller
		c.isController = true
		c.controller = c.cfg.Self
		c.arbiter = newFloorState()
		c.lastControllerSeen = now
		c.seq++
		actions = append(actions,
			action{frame: c.announceEnvelopeLocked()},
			action{event: &Event{Kind: EventControllerChanged, CallID: c.callID, Who: c.cfg.Self, Cause: "promoted after " + string(old) + " timed out", At: now}},
		)
		c.lastAnnounce = now
		return actions
	}
	// Still a participant: beacon presence at the announcement cadence
	// so every other participant — not just the controller — knows this
	// peer is here. Without this, a participant that has only ever
	// heard the controller cannot tell who else could take over the
	// call-control role if the controller falls silent (see
	// MsgParticipantPresence's doc comment).
	if now.Sub(c.lastAnnounce) >= c.cfg.AnnounceInterval {
		c.lastAnnounce = now
		actions = append(actions, action{frame: &Envelope{Type: MsgParticipantPresence, GroupID: c.cfg.Group, CallID: c.callID, Origin: c.cfg.Self, ControllerID: c.controller}})
	}
	return actions
}

// iAmLowestKnownPeerLocked reports whether cfg.Self sorts lowest among
// itself and every peer heard from within the last ControllerTimeout —
// this package's deterministic, election-free rule for who takes over
// the call-control role when the controller goes silent (see doc.go).
func (c *Client) iAmLowestKnownPeerLocked(now time.Time) bool {
	lowest := c.cfg.Self
	for id, seen := range c.peers {
		if id == c.controller {
			continue // the very peer that just timed out is not a candidate
		}
		if now.Sub(seen) > c.cfg.ControllerTimeout {
			continue // stale sighting: that peer may itself be gone
		}
		if id < lowest {
			lowest = id
		}
	}
	return lowest == c.cfg.Self
}

func (c *Client) announceEnvelopeLocked() *Envelope {
	return &Envelope{
		Type: MsgGroupCallAnnouncement, GroupID: c.cfg.Group, CallID: c.callID,
		Origin: c.cfg.Self, ControllerID: c.cfg.Self, Seq: c.seq,
		Emergency: c.emergency, ImminentPeril: c.imminentPeril,
	}
}

// applyArbiterOutputsLocked turns the floorState's decisions into wire
// frames, updates this controller's own shadow floor state (it never
// receives its own broadcasts — see Bearer.Recv), and surfaces the
// matching events.
func (c *Client) applyArbiterOutputsLocked(outs []Outbound, now time.Time) []action {
	var actions []action
	for _, o := range outs {
		switch o.Subtype.Base() {
		case mcpttfloor.FloorGranted, mcpttfloor.FloorTaken:
			c.floorHolder, c.floorPriority = o.To, o.Priority
		case mcpttfloor.FloorIdle:
			c.floorHolder, c.floorPriority = "", 0
		case mcpttfloor.FloorRevoke:
			if o.To == c.floorHolder {
				c.floorHolder = ""
			}
		}
		var fields []mcpttfloor.Field
		if o.To != "" {
			fields = append(fields, mcpttfloor.StringField(mcpttfloor.FieldUserID, string(o.To)))
		}
		switch o.Subtype.Base() {
		case mcpttfloor.FloorGranted, mcpttfloor.FloorTaken:
			fields = append(fields, mcpttfloor.FloorPriorityField(uint8(o.Priority)))
		case mcpttfloor.FloorQueuePositionInfo:
			fields = append(fields, mcpttfloor.QueueInfoField(o.Position, uint8(o.Priority)))
		}
		if o.Cause != "" {
			fields = append(fields, mcpttfloor.RejectCauseField(0, o.Cause))
		}
		env := &Envelope{
			Type: MsgFloorControl, GroupID: c.cfg.Group, CallID: c.callID,
			Origin: c.cfg.Self, ControllerID: c.cfg.Self,
			Floor: &mcpttfloor.Message{Subtype: o.Subtype, Fields: fields},
		}
		actions = append(actions, action{frame: env})
		switch o.Subtype.Base() {
		case mcpttfloor.FloorGranted:
			actions = append(actions, action{event: &Event{Kind: EventFloorGranted, CallID: c.callID, Who: o.To, Priority: o.Priority, At: now}})
		case mcpttfloor.FloorDeny:
			actions = append(actions, action{event: &Event{Kind: EventFloorDenied, CallID: c.callID, Who: o.To, Priority: o.Priority, Cause: o.Cause, At: now}})
		case mcpttfloor.FloorRevoke:
			actions = append(actions, action{event: &Event{Kind: EventFloorRevoked, CallID: c.callID, Who: o.To, Cause: o.Cause, At: now}})
		case mcpttfloor.FloorIdle:
			actions = append(actions, action{event: &Event{Kind: EventFloorIdle, CallID: c.callID, At: now}})
		}
	}
	return actions
}

func (c *Client) sendEnvelope(ctx context.Context, env *Envelope) error {
	frame, err := env.MarshalBinary()
	if err != nil {
		return err
	}
	return c.cfg.Bearer.Send(ctx, frame)
}

func (c *Client) dispatch(actions []action) {
	for _, a := range actions {
		if a.frame != nil {
			ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
			_ = c.sendEnvelope(ctx, a.frame)
			cancel()
		}
		if a.event != nil {
			c.emit(*a.event)
		}
	}
}

func (c *Client) emit(e Event) {
	select {
	case c.events <- e:
	default: // best-effort: see Event's doc comment
	}
}
