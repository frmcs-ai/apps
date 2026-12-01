// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mciwf

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Loopback is the LMR side used on the bench: it records what the IWF
// tells the legacy system and lets the tester read it back — the
// tester is the LMR system. Events from the "LMR side" are injected by
// the consuming service's intake.
type Loopback struct {
	mu     sync.Mutex
	calls  []map[string]any
	stats  map[string]int
	system LMRSystem
}

// NewLoopback builds the test double; system labels it (loopback by
// default, or the system it stands in for).
func NewLoopback(system LMRSystem) *Loopback {
	if system == "" {
		system = SystemLoopback
	}
	return &Loopback{stats: map[string]int{}, system: system}
}

func (l *Loopback) record(kind string, fields map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fields["kind"], fields["at"] = kind, time.Now().UTC()
	l.calls = append(l.calls, fields)
	if len(l.calls) > 200 {
		l.calls = l.calls[len(l.calls)-200:]
	}
	l.stats[kind]++
}

func (l *Loopback) System() LMRSystem { return l.system }
func (l *Loopback) GroupCallSetup(_ context.Context, g *Group, caller *User, emergency bool) error {
	l.record("group-call-setup", map[string]any{"lmr_group": g.LMRID, "caller": caller.LMRID, "emergency": emergency})
	return nil
}
func (l *Loopback) GroupCallRelease(_ context.Context, g *Group) error {
	l.record("group-call-release", map[string]any{"lmr_group": g.LMRID})
	return nil
}
func (l *Loopback) FloorTaken(_ context.Context, g *Group, talker string) error {
	l.record("floor-taken", map[string]any{"lmr_group": g.LMRID, "talker": talker})
	return nil
}
func (l *Loopback) FloorIdle(_ context.Context, g *Group) error {
	l.record("floor-idle", map[string]any{"lmr_group": g.LMRID})
	return nil
}
func (l *Loopback) PrivateCallSetup(_ context.Context, from, to *User) error {
	l.record("private-call-setup", map[string]any{"from": from.LMRID, "to": to.LMRID})
	return nil
}
func (l *Loopback) PrivateCallRelease(_ context.Context, to *User) error {
	l.record("private-call-release", map[string]any{"to": to.LMRID})
	return nil
}
func (l *Loopback) SDS(_ context.Context, to string, group bool, text string) error {
	l.record("sds", map[string]any{"to": to, "group": group, "text": text})
	return nil
}
func (l *Loopback) EmergencyAlert(_ context.Context, g *Group, from *User, cancel bool) error {
	l.record("emergency-alert", map[string]any{"lmr_group": g.LMRID, "from": from.LMRID, "cancel": cancel})
	return nil
}

// Status is the /status view; Deliveries lists what reached the "LMR
// system".
func (l *Loopback) Status() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]any{"system": string(l.system), "deployed": true, "gateway": "loopback (the tester is the LMR side)", "deliveries": append([]map[string]any(nil), l.calls...)}
	for k, v := range l.stats {
		out[k] = v
	}
	return out
}

// NotDeployed is the adapter for an LMR system whose gateway contract
// is not implemented in this build: every operation returns
// ErrNotDeployed with the system named, and Status says so. This is
// the honest state for TETRA (ETSI EN 300 392 ISI / TCS gateway), P25
// (TIA-102 ISSI / CSSI), DMR (ETSI TS 102 361 AIS) and GSM-R (the
// railway transition, GAP-INT-002) until a gateway is integrated; the
// MCX side (this package) is the same for all of them.
type NotDeployed struct {
	system  LMRSystem
	gateway string // the contract that would be needed
}

// NewNotDeployed names the missing gateway contract for the system.
func NewNotDeployed(system LMRSystem) *NotDeployed {
	contracts := map[LMRSystem]string{
		SystemTETRA:      "TETRA ISI / TCS gateway (ETSI EN 300 392-3)",
		SystemP25:        "P25 ISSI / CSSI gateway (TIA-102.BACA)",
		SystemDMR:        "DMR AIS gateway (ETSI TS 102 361-4)",
		SystemGSMR:       "GSM-R network gateway (EIRENE / MORANE FFFIS)",
		SystemAnalogueFM: "radio interface unit (audio + PTT, TIA-603-D conventional FM)",
	}
	return &NotDeployed{system: system, gateway: contracts[system]}
}

func (n *NotDeployed) err() error {
	return fmt.Errorf("%w: %s needs a %s", ErrNotDeployed, n.system, n.gateway)
}
func (n *NotDeployed) System() LMRSystem                                         { return n.system }
func (n *NotDeployed) GroupCallSetup(context.Context, *Group, *User, bool) error { return n.err() }
func (n *NotDeployed) GroupCallRelease(context.Context, *Group) error            { return n.err() }
func (n *NotDeployed) FloorTaken(context.Context, *Group, string) error          { return n.err() }
func (n *NotDeployed) FloorIdle(context.Context, *Group) error                   { return n.err() }
func (n *NotDeployed) PrivateCallSetup(context.Context, *User, *User) error      { return n.err() }
func (n *NotDeployed) PrivateCallRelease(context.Context, *User) error           { return n.err() }
func (n *NotDeployed) SDS(context.Context, string, bool, string) error           { return n.err() }
func (n *NotDeployed) EmergencyAlert(context.Context, *Group, *User, bool) error { return n.err() }
func (n *NotDeployed) Status() map[string]any {
	return map[string]any{"system": string(n.system), "deployed": false, "gateway": "not deployed: " + n.gateway}
}

// NewAdapter selects the LMR side for a system: loopback on the bench,
// the not-deployed stub for the systems whose gateway is not integrated.
// gateway is the configured gateway address; an empty gateway for a
// real system yields the not-deployed stub, a non-empty one is refused
// until the contract is implemented — the service must never appear to
// speak to a radio system it cannot.
func NewAdapter(system LMRSystem, gateway string) (LMRSide, error) {
	switch system {
	case SystemLoopback:
		return NewLoopback(system), nil
	case SystemTETRA, SystemP25, SystemDMR, SystemGSMR, SystemAnalogueFM:
		if gateway != "" {
			return nil, fmt.Errorf("mciwf: a %s gateway (%s) is configured but the gateway contract is not implemented in this build; remove the gateway to run with the LMR side explicitly not deployed", system, gateway)
		}
		return NewNotDeployed(system), nil
	}
	return nil, fmt.Errorf("mciwf: unknown LMR system %q", system)
}
