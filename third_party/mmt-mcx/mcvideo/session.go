// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcvideo

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// This file holds the basic transmission control operation of
// TS 24.581 for one association between a transmission participant
// (MCVideo client, §6.2.4) and the transmission control interface of
// the server (§6.3.5), as used by a private / video-pull / video-push
// session with an implicit transmission request (TS 24.281 §6.4).
//
// Timers and counters are configuration (TS 24.484 MCVideo service
// configuration: <T100-transmission-request>, <T101-transmission-end-
// request> and the C100 / C101 upper limits, TS 24.581 §11.1.1); the
// caller supplies them, nothing is defaulted.
//
// Both machines run their transitions under a mutex and dispatch the
// resulting messages and notifications after unlocking, so a send
// callback may synchronously feed the peer machine.

// ParticipantState is a state of the transmission participant (§6.2.4).
type ParticipantState string

const (
	PStartStop         ParticipantState = "Start-stop"
	PNoPermission      ParticipantState = "U: has no permission to transmit"
	PPendingRequest    ParticipantState = "U: pending request to transmit"
	PHasPermission     ParticipantState = "U: has permission to transmit"
	PPendingEnd        ParticipantState = "U: pending end of transmission"
	PCallReleasing     ParticipantState = "Call releasing"
	PQueuedTransmision ParticipantState = "U: queued transmission"
)

// Timers configures T100/T101 and the C100/C101 upper limits.
type Timers struct {
	T100 time.Duration // Transmission Request retransmission
	C100 int           // upper limit of T100 expiries
	T101 time.Duration // Transmission End Request retransmission
	C101 int           // upper limit of T101 expiries
}

func (t Timers) validate() error {
	if t.T100 <= 0 || t.C100 <= 0 || t.T101 <= 0 || t.C101 <= 0 {
		return errors.New("mcvideo: T100/C100 and T101/C101 are required (TS 24.581 §11.1.1; TS 24.484 MCVideo service configuration)")
	}
	return nil
}

// Notifier receives the participant's user-facing notifications
// (§6.2.4.x "shall provide ... notification to the user").
type Notifier interface {
	Granted(videoSSRC uint32, duration uint16)
	Rejected(cause uint16, phrase string)
	Revoked(cause uint16)
	Ended()
	RequestTimeout()
}

// actions collects, in order, what a locked transition wants done once
// unlocked (messages to send and user notifications).
type actions struct {
	sender func(Message)
	steps  []func()
}

func (a *actions) send(m Message) {
	send := a.sender
	a.steps = append(a.steps, func() { send(m) })
}
func (a *actions) note(f func()) { a.steps = append(a.steps, f) }
func (a *actions) run() {
	for _, f := range a.steps {
		f()
	}
}

// Participant is the transmission participant of one session.
type Participant struct {
	mu        sync.Mutex
	state     ParticipantState
	cfg       Timers
	ownSSRC   uint32 // RTCP SSRC assigned to us by the server (mc_transmission_ssrc of the answer)
	priority  uint8
	indicator uint16
	send      func(Message)
	notify    Notifier
	videoSSRC uint32
	t100      *time.Timer
	c100      int
	t101      *time.Timer
	c101      int
	stored    []Message // control messages received before the 200 OK (§6.2.4.2.2 item 2)
}

// NewParticipant creates the state machine in 'Start-stop'. send
// delivers a message on the media plane control channel; ownSSRC is
// the RTCP SSRC the server assigned for our messages (TS 24.581 §4.3).
func NewParticipant(cfg Timers, ownSSRC uint32, priority uint8, indicator uint16, send func(Message), notify Notifier) (*Participant, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if send == nil || notify == nil {
		return nil, errors.New("mcvideo: participant needs send and notify")
	}
	return &Participant{state: PStartStop, cfg: cfg, ownSSRC: ownSSRC, priority: priority, indicator: indicator, send: send, notify: notify}, nil
}

func (p *Participant) dispatch(a actions) { a.run() }

// State returns the current state.
func (p *Participant) State() ParticipantState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

// VideoSSRC is the RTP SSRC the participant must use while it has
// permission (§6.2.4.4.6 item 2).
func (p *Participant) VideoSSRC() (uint32, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.videoSSRC, p.state == PHasPermission
}

// CallInitiated is §6.2.4.2.2: the originating participant's SIP 200
// OK arrived. With an implicit transmission request it starts T100 and
// enters 'U: pending request to transmit'; grantedInAnswer (the
// mc_granted fmtp of the SDP answer, TS 24.581 §14.3.4) goes straight
// to 'U: has permission to transmit' with the granted video SSRC.
func (p *Participant) CallInitiated(implicitRequest bool, grantedInAnswer bool, videoSSRC uint32) {
	a := actions{sender: p.send}
	p.mu.Lock()
	if p.state == PStartStop {
		switch {
		case implicitRequest && grantedInAnswer:
			p.videoSSRC = videoSSRC
			p.state = PHasPermission
			a.note(func() { p.notify.Granted(videoSSRC, 0) })
		case implicitRequest:
			p.c100 = 1
			p.state = PPendingRequest
			p.armT100Locked()
		default:
			p.state = PNoPermission
		}
		stored := p.stored
		p.stored = nil
		for _, m := range stored { // item 4c: act on messages stored before the 200 OK
			p.receiveLocked(m, &a)
		}
	}
	p.mu.Unlock()
	p.dispatch(a)
}

// CallEstablishedTerminating is §6.2.4.2.3: the terminating
// participant enters 'U: has no permission to transmit'.
func (p *Participant) CallEstablishedTerminating() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == PStartStop {
		p.state = PNoPermission
	}
}

// RequestTransmission is §6.2.4.3.2: send a Transmission Request,
// start T100 with C100 = 1, enter 'U: pending request to transmit'.
func (p *Participant) RequestTransmission() error {
	a := actions{sender: p.send}
	p.mu.Lock()
	if p.state != PNoPermission {
		st := p.state
		p.mu.Unlock()
		return fmt.Errorf("mcvideo: Transmission Request only from '%s', in '%s'", PNoPermission, st)
	}
	a.send(NewTransmissionRequest(p.ownSSRC, p.priority, p.indicator))
	p.c100 = 1
	p.state = PPendingRequest
	p.armT100Locked()
	p.mu.Unlock()
	p.dispatch(a)
	return nil
}

// EndTransmission is §6.2.4.5.3 / §6.2.4.4.7: send a Transmission end
// request, start T101 with C101 = 1, enter 'U: pending end of
// transmission'.
func (p *Participant) EndTransmission(user string) error {
	a := actions{sender: p.send}
	p.mu.Lock()
	if p.state != PHasPermission && p.state != PPendingRequest {
		st := p.state
		p.mu.Unlock()
		return fmt.Errorf("mcvideo: Transmission end request only from '%s' or '%s', in '%s'", PHasPermission, PPendingRequest, st)
	}
	p.stopT100Locked()
	a.send(NewTransmissionEndRequest(p.ownSSRC, user, p.videoSSRC, 0, false))
	p.c101 = 1
	p.state = PPendingEnd
	p.armT101Locked()
	p.mu.Unlock()
	p.dispatch(a)
	return nil
}

// Release is §6.2.4.8: the SIP session is being released; timers stop.
func (p *Participant) Release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopT100Locked()
	p.stopT101Locked()
	p.state = PCallReleasing
}

// Receive feeds one server message to the state machine.
func (p *Participant) Receive(m Message) {
	a := actions{sender: p.send}
	p.mu.Lock()
	if p.state == PStartStop { // §6.2.4.2.2 item 2: store until the 200 OK
		p.stored = append(p.stored, m)
	} else {
		p.receiveLocked(m, &a)
	}
	p.mu.Unlock()
	p.dispatch(a)
}

func (p *Participant) receiveLocked(m Message, a *actions) {
	ack := func() {
		if m.AckRequired {
			a.send(NewTransmissionControlAck(p.ownSSRC, SourceParticipant, m))
		}
	}
	switch {
	case m.Name == NameServerToClient && m.Subtype == TransmissionGranted && p.state == PPendingRequest: // §6.2.4.4.6
		ack()
		if s, ok := m.VideoSSRC(); ok {
			p.videoSSRC = s
		}
		d, _ := m.Duration()
		ssrc := p.videoSSRC
		p.stopT100Locked()
		p.state = PHasPermission
		a.note(func() { p.notify.Granted(ssrc, d) })
	case m.Name == NameServerToClient && m.Subtype == TransmissionRejected && p.state == PPendingRequest: // §6.2.4.4.2
		ack()
		c, phrase, _ := m.RejectCause()
		p.stopT100Locked()
		p.state = PNoPermission
		a.note(func() { p.notify.Rejected(c, phrase) })
	case m.Name == NameServerToClient && m.Subtype == TransmissionRevoked && p.state == PHasPermission: // §6.2.4.5.5
		c, _, _ := m.RejectCause()
		a.note(func() { p.notify.Revoked(c) })
		// Item 4a: terminate the RTP stream → Transmission end request, T101.
		a.send(NewTransmissionEndRequest(p.ownSSRC, "", p.videoSSRC, c, false))
		p.c101 = 1
		p.state = PPendingEnd
		p.armT101Locked()
	case m.Name == NameBoth && m.Subtype == TransmissionEndRequest && p.state == PHasPermission: // §6.2.4.5.7
		ack()
		a.send(NewTransmissionEndResponse(p.ownSSRC, "", p.videoSSRC, false))
		p.state = PNoPermission
		a.note(p.notify.Ended)
	case m.Name == NameBoth && m.Subtype == TransmissionEndResponse && p.state == PPendingEnd: // §6.2.4.6.4
		ack()
		p.stopT101Locked()
		p.state = PNoPermission
		a.note(p.notify.Ended)
	case m.Name == NameServerToClient && m.Subtype == TransmissionIdle:
		ack() // informational in this profile
	default:
		// §9.1.4 item 1: unknown / unexpected messages are ignored.
	}
}

func (p *Participant) armT100Locked() {
	p.stopT100Locked()
	p.t100 = time.AfterFunc(p.cfg.T100, p.onT100)
}

func (p *Participant) stopT100Locked() {
	if p.t100 != nil {
		p.t100.Stop()
		p.t100 = nil
	}
}

func (p *Participant) armT101Locked() {
	p.stopT101Locked()
	p.t101 = time.AfterFunc(p.cfg.T101, p.onT101)
}

func (p *Participant) stopT101Locked() {
	if p.t101 != nil {
		p.t101.Stop()
		p.t101 = nil
	}
}

// onT100 is §6.2.4.4.3 / §6.2.4.4.4.
func (p *Participant) onT100() {
	a := actions{sender: p.send}
	p.mu.Lock()
	if p.state == PPendingRequest {
		if p.c100 < p.cfg.C100 {
			a.send(NewTransmissionRequest(p.ownSSRC, p.priority, p.indicator))
			p.c100++
			p.t100 = time.AfterFunc(p.cfg.T100, p.onT100)
		} else {
			p.t100 = nil
			p.state = PNoPermission
			a.note(p.notify.RequestTimeout)
		}
	}
	p.mu.Unlock()
	p.dispatch(a)
}

// onT101 is §6.2.4.6.2 / §6.2.4.6.3.
func (p *Participant) onT101() {
	a := actions{sender: p.send}
	p.mu.Lock()
	if p.state == PPendingEnd {
		if p.c101 < p.cfg.C101 {
			a.send(NewTransmissionEndRequest(p.ownSSRC, "", p.videoSSRC, 0, false))
			p.c101++
			p.t101 = time.AfterFunc(p.cfg.T101, p.onT101)
		} else {
			p.t101 = nil
			p.state = PNoPermission
			a.note(p.notify.Ended)
		}
	}
	p.mu.Unlock()
	p.dispatch(a)
}

// ── server side (§6.3.5) ────────────────────────────────────────────────

// ServerState is a state of the transmission control interface toward
// one MCVideo client (§6.3.5).
type ServerState string

const (
	SStartStop           ServerState = "Start-stop"
	SNotPermittedIdle    ServerState = "U: not permitted and Transmit Idle"
	SNotPermittedTaken   ServerState = "U: not permitted and transmit taken"
	SPermitted           ServerState = "U: permitted"
	SPendingRevoke       ServerState = "U: pending Transmit Revoke"
	SNotPermittedButSend ServerState = "U: not permitted but sends media"
	SReleasing           ServerState = "Releasing"
)

// ServerPolicy is what the server's arbitration logic decides for a
// request in this association; the caller owns arbitration (§6.3.4)
// and this interface only realises the per-client state.
type ServerPolicy struct {
	// Duration is the granted transmission time in seconds (0 = not limited).
	Duration uint16
	// MaxPriority is the negotiated maximum the client may request
	// (mc_priority of the SDP answer); a request above it is lowered.
	MaxPriority uint8
	// AckRequired sets the acknowledgment bit on Granted/Rejected/
	// Revoked/Idle (implementation option, §6.3.5.3.5 item 2).
	AckRequired bool
}

// ServerAssociation is the transmission control interface of the
// server toward one MCVideo client.
type ServerAssociation struct {
	mu        sync.Mutex
	state     ServerState
	ownSSRC   uint32 // RTCP SSRC the client assigned for our messages
	user      string // MCVideo ID of the client
	videoSSRC uint32 // RTP SSRC allocated to the client for its video
	policy    ServerPolicy
	send      func(Message)
	seq       uint16
	onGrant   func()
	onEnd     func()
}

// NewServerAssociation creates the interface in 'Start-stop'.
// videoSSRC is the RTP SSRC the server allocates for the client's
// video stream (carried in Transmission Granted, §9.2.5).
func NewServerAssociation(ownSSRC uint32, user string, videoSSRC uint32, policy ServerPolicy, send func(Message), onGrant, onEnd func()) (*ServerAssociation, error) {
	if send == nil || user == "" {
		return nil, errors.New("mcvideo: server association needs send and the client's MCVideo ID")
	}
	if onGrant == nil {
		onGrant = func() {}
	}
	if onEnd == nil {
		onEnd = func() {}
	}
	return &ServerAssociation{state: SStartStop, ownSSRC: ownSSRC, user: user, videoSSRC: videoSSRC, policy: policy, send: send, onGrant: onGrant, onEnd: onEnd}, nil
}

func (s *ServerAssociation) dispatch(a actions) { a.run() }

// State returns the current state.
func (s *ServerAssociation) State() ServerState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Permitted reports whether the client currently holds permission.
func (s *ServerAssociation) Permitted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == SPermitted
}

func (s *ServerAssociation) idleLocked(a *actions) {
	s.seq++
	a.send(NewTransmissionIdle(s.ownSSRC, s.seq, IndicatorNormalCall, s.policy.AckRequired))
}

// SessionInitiated is §6.3.5.2.2: the SIP session is established. With
// an implicit transmission request and nobody transmitting, the
// request is processed as a Transmission Request (item 3a) and the
// association enters 'U: permitted'; grantInAnswer says the grant was
// already conveyed by mc_granted in the SDP answer (§14.3.4) so no
// Transmission Granted message is sent. Otherwise 'U: not permitted
// and Transmit Idle' after a Transmission Idle (item 4b).
func (s *ServerAssociation) SessionInitiated(implicitRequest, grantInAnswer, othersTransmitting bool) {
	a := actions{sender: s.send}
	s.mu.Lock()
	if s.state == SStartStop {
		switch {
		case implicitRequest && !othersTransmitting:
			if !grantInAnswer {
				a.send(NewTransmissionGranted(s.ownSSRC, s.policy.Duration, s.videoSSRC, s.policy.MaxPriority, IndicatorNormalCall, s.policy.AckRequired))
			}
			s.state = SPermitted
			a.note(s.onGrant)
		case implicitRequest && othersTransmitting:
			a.send(NewTransmissionRejected(s.ownSSRC, RejectTransmissionLimitReached, "another MCVideo client has permission", IndicatorNormalCall, s.policy.AckRequired))
			s.state = SNotPermittedTaken
		case othersTransmitting:
			s.state = SNotPermittedTaken
		default:
			s.idleLocked(&a)
			s.state = SNotPermittedIdle
		}
	}
	s.mu.Unlock()
	s.dispatch(a)
}

// Receive feeds one client message to the interface. othersTransmitting
// reports the arbitration state for a Transmission Request in
// 'U: not permitted and Transmit Idle' (§6.3.5.3.4).
func (s *ServerAssociation) Receive(m Message, othersTransmitting bool) {
	a := actions{sender: s.send}
	s.mu.Lock()
	switch {
	case m.Name == NameClientToServer && m.Subtype == TransmissionRequest && (s.state == SNotPermittedIdle || s.state == SNotPermittedTaken):
		if othersTransmitting { // §6.3.5.4.4 item 1: Cx reached → reject cause #1
			a.send(NewTransmissionRejected(s.ownSSRC, RejectTransmissionLimitReached, "another MCVideo client has permission", IndicatorNormalCall, s.policy.AckRequired))
			break
		}
		prio, _ := m.Priority()
		if prio > s.policy.MaxPriority {
			prio = s.policy.MaxPriority // §6.3.5.4.4: lower of requested and negotiated maximum
		}
		a.send(NewTransmissionGranted(s.ownSSRC, s.policy.Duration, s.videoSSRC, prio, IndicatorNormalCall, s.policy.AckRequired)) // §6.3.5.3.5
		s.state = SPermitted
		a.note(s.onGrant)
	case m.Name == NameBoth && m.Subtype == TransmissionEndRequest && (s.state == SPermitted || s.state == SNotPermittedIdle || s.state == SPendingRevoke): // §6.3.5.5.3 / §6.3.5.3.7
		if m.AckRequired {
			a.send(NewTransmissionControlAck(s.ownSSRC, SourceControlling, m))
		}
		wasPermitted := s.state == SPermitted || s.state == SPendingRevoke
		a.send(NewTransmissionEndResponse(s.ownSSRC, s.user, s.videoSSRC, false)) // §6.3.5.5.3a
		s.idleLocked(&a)
		s.state = SNotPermittedIdle
		if wasPermitted {
			a.note(s.onEnd)
		}
	case m.Name == NameClientToServer && m.Subtype == TransmissionRelease && s.state == SPermitted:
		s.idleLocked(&a)
		s.state = SNotPermittedIdle
		a.note(s.onEnd)
	case m.Name == NameBoth && m.Subtype == TransmissionControlAck:
		// acknowledgement handling is an implementation option (§6.3.5.3.5 NOTE)
	default:
		// §9.1.4: ignore unknown or unexpected messages
	}
	s.mu.Unlock()
	s.dispatch(a)
}

// MediaFromUnpermitted is §6.3.5.3.8: RTP media arrived from a client
// without permission; revoke with cause #3 and enter 'U: not permitted
// but sends media'. It returns false when the client is permitted (the
// media is legitimate).
func (s *ServerAssociation) MediaFromUnpermitted() bool {
	a := actions{sender: s.send}
	s.mu.Lock()
	switch s.state {
	case SPermitted, SPendingRevoke:
		s.mu.Unlock()
		return false
	case SNotPermittedButSend:
		s.mu.Unlock()
		return true
	}
	a.send(NewTransmissionRevoked(s.ownSSRC, RevokeNoPermission, IndicatorNormalCall, s.policy.AckRequired))
	s.state = SNotPermittedButSend
	s.mu.Unlock()
	s.dispatch(a)
	return true
}

// Revoke is the server's decision to withdraw permission (§6.3.5.5.5
// Transmission Revoke, e.g. cause #5 terminate the RTP stream); the
// client answers with a Transmission end request.
func (s *ServerAssociation) Revoke(cause uint16) error {
	a := actions{sender: s.send}
	s.mu.Lock()
	if s.state != SPermitted {
		st := s.state
		s.mu.Unlock()
		return fmt.Errorf("mcvideo: revoke only in '%s', in '%s'", SPermitted, st)
	}
	a.send(NewTransmissionRevoked(s.ownSSRC, cause, IndicatorNormalCall, s.policy.AckRequired))
	s.state = SPendingRevoke
	s.mu.Unlock()
	s.dispatch(a)
	return nil
}

// Release is §6.3.5.9: the SIP session is released.
func (s *ServerAssociation) Release() {
	a := actions{sender: s.send}
	s.mu.Lock()
	if s.state == SPermitted || s.state == SPendingRevoke {
		a.note(s.onEnd)
	}
	s.state = SReleasing
	s.mu.Unlock()
	s.dispatch(a)
}

// VideoSSRC is the RTP SSRC allocated to this client's video.
func (s *ServerAssociation) VideoSSRC() uint32 { return s.videoSSRC }
