// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package crowd

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 8, 10, 18, 0, 0, 0, time.UTC) // a weekday evening peak

// platform is a 100 m² zone: advisory 200 people, alert 300, critical 400.
// The FOB stairs are 3 m wide → egress capacity 3.3 people/s.
func testZones() map[string]ZoneConfig {
	return map[string]ZoneConfig{
		"PF-1": {
			Station: "NDLS", Name: "Platform 1", Kind: "platform", AreaM2: 100,
			EgressWidthM: 3, AlternativeRoute: "FOB 2",
			StaffTargets: []string{"staff-pf1"}, PisTargets: []string{"pis-pf1"},
			ControlTargets: []string{"control"}, Cells: []string{"cell-101"},
		},
	}
}

func engineAt(t *testing.T) *Engine {
	t.Helper()
	e := NewEngine(testZones())
	e.Now = func() time.Time { return t0 }
	e.Base = NewBaseline(3, NetworkSurgeRatio) // short learn phase for tests
	return e
}

func obsAt(at time.Time, v *VisionSignal) Observation {
	return Observation{Zone: "PF-1", AtMs: at.UnixMilli(), Vision: v}
}

// ── the density ladder ────────────────────────────────────────────────────

func TestDensityLadder(t *testing.T) {
	cases := []struct {
		people float64
		want   Level
	}{
		{100, LevelMonitor},  // 1.0/m² — normal
		{250, LevelAdvisory}, // 2.5/m²
		{320, LevelAlert},    // 3.2/m²
		{450, LevelCritical}, // 4.5/m² — crush territory
	}
	for _, c := range cases {
		e := engineAt(t)
		a := e.Assess(obsAt(t0, &VisionSignal{People: c.people, FlowMps: 1.2}))
		if a.Level != c.want {
			t.Fatalf("%.0f people (%.1f/m²): got %s, want %s (%v)",
				c.people, a.Density, a.Level, c.want, a.Reasons)
		}
		if a.PeopleSource != "vision" || a.Degraded {
			t.Fatalf("fresh vision must not be degraded: %+v", a)
		}
	}
}

// ── the precursors that actually predict a crush ──────────────────────────

func TestStallEscalates(t *testing.T) {
	e := engineAt(t)
	flowing := e.Assess(obsAt(t0, &VisionSignal{People: 250, FlowMps: 1.2}))
	if flowing.Level != LevelAdvisory || flowing.Stalled {
		t.Fatalf("flowing crowd at 2.5/m² should stay ADVISORY: %+v", flowing)
	}
	e2 := engineAt(t)
	stalled := e2.Assess(obsAt(t0, &VisionSignal{People: 250, FlowMps: 0.1}))
	if !stalled.Stalled || stalled.Level != LevelAlert {
		t.Fatalf("stalled crowd at the same density must escalate: %+v", stalled)
	}
}

func TestCounterFlowEscalates(t *testing.T) {
	e := engineAt(t)
	a := e.Assess(obsAt(t0, &VisionSignal{People: 250, FlowMps: 1.0, CounterFlowRatio: 0.3}))
	if !a.CounterFlow || a.Level != LevelAlert {
		t.Fatalf("counter-flow at density must escalate: %+v", a)
	}
	// below the density floor, counter-flow alone is just people walking about
	e2 := engineAt(t)
	b := e2.Assess(obsAt(t0, &VisionSignal{People: 50, FlowMps: 1.0, CounterFlowRatio: 0.5}))
	if b.CounterFlow || b.Level != LevelMonitor {
		t.Fatalf("sparse counter-flow must not alarm: %+v", b)
	}
}

func TestTimeToCriticalDrivesTheLadder(t *testing.T) {
	// 100 people (1.0/m² — quiet), but 10/s arriving against 3.3/s egress:
	// the platform is quiet AND about to be lethal. Density alone misses this.
	e := engineAt(t)
	a := e.Assess(obsAt(t0, &VisionSignal{People: 100, FlowMps: 1.0, InflowPps: 10}))
	if a.Level != LevelCritical {
		t.Fatalf("fast accumulation must reach SURGE-CRITICAL: %s %v", a.Level, a.Reasons)
	}
	if a.TimeToCriticalS <= 0 || a.TimeToCriticalS > TTCCriticalS {
		t.Fatalf("time-to-critical should be reported and short: %.0fs", a.TimeToCriticalS)
	}
	// a milder inflow is an alert, not a crisis
	e2 := engineAt(t)
	b := e2.Assess(obsAt(t0, &VisionSignal{People: 100, FlowMps: 1.0, InflowPps: 5}))
	if b.Level != LevelAlert {
		t.Fatalf("slow accumulation should be CROWD-ALERT: %s %v", b.Level, b.Reasons)
	}
	// inflow within egress capacity is not accumulation at all
	e3 := engineAt(t)
	c := e3.Assess(obsAt(t0, &VisionSignal{People: 100, FlowMps: 1.0, InflowPps: 2}))
	if c.Level != LevelMonitor || c.TimeToCriticalS != 0 {
		t.Fatalf("inflow below egress must not accumulate: %+v", c)
	}
}

// ── network as a sensor ───────────────────────────────────────────────────

func TestCalibrationLearnsAndGuards(t *testing.T) {
	c := NewCalibration()
	if c.Learn("PF-1", 100, 2) { // sample too small
		t.Fatal("a 2-device sample must not teach a ratio")
	}
	if c.Learn("PF-1", 10000, 100) { // 100 people per phone: implausible
		t.Fatal("an implausible ratio must be rejected")
	}
	for i := 0; i < 3; i++ {
		if !c.Learn("PF-1", 200, 100) {
			t.Fatal("a plausible sample should teach")
		}
	}
	got, n := c.Ratio("PF-1")
	if n != 3 || got < 1.9 || got > 2.1 {
		t.Fatalf("ratio %v after %d samples, want ~2.0", got, n)
	}
	if _, ok := c.Estimate("PF-2", 100); ok {
		t.Fatal("an uncalibrated zone must not pretend to count people")
	}
	people, ok := c.Estimate("PF-1", 150)
	if !ok || people < 290 || people > 310 {
		t.Fatalf("estimate %v (ok=%v), want ~300", people, ok)
	}
}

func TestNetworkSubstitutesForBlindedCameras(t *testing.T) {
	e := engineAt(t)
	// three samples with both signals present teach the zone's ratio
	for i := 0; i < 3; i++ {
		at := t0.Add(time.Duration(i) * time.Minute)
		e.Assess(Observation{Zone: "PF-1", AtMs: at.UnixMilli(),
			Vision:  &VisionSignal{People: 200, FlowMps: 1.2},
			Network: &NetworkSignal{Devices: 100}})
	}
	// camera blinded: the network alone must still produce a graded answer
	a := e.Assess(Observation{Zone: "PF-1", AtMs: t0.Add(4 * time.Minute).UnixMilli(),
		Network: &NetworkSignal{Devices: 175}})
	if a.PeopleSource != "network-estimate" {
		t.Fatalf("expected a network estimate, got %q (%v)", a.PeopleSource, a.Reasons)
	}
	if a.People < 330 || a.People > 370 {
		t.Fatalf("estimated %.0f people, want ~350", a.People)
	}
	if a.Level != LevelAlert {
		t.Fatalf("3.5/m² estimated should be CROWD-ALERT, got %s", a.Level)
	}
	if !a.Degraded {
		t.Fatal("an estimate-only assessment must be flagged degraded")
	}
}

func TestNetworkSurgeIsAnEarlyWarning(t *testing.T) {
	e := engineAt(t)
	// learn the hour's normal (~100 devices) with a quiet platform
	for i := 0; i < 4; i++ {
		at := t0.Add(time.Duration(i) * time.Minute)
		e.Assess(Observation{Zone: "PF-1", AtMs: at.UnixMilli(),
			Vision:  &VisionSignal{People: 100, FlowMps: 1.2},
			Network: &NetworkSignal{Devices: 100}})
	}
	// devices double and climb fast while the platform still looks quiet
	a := e.Assess(Observation{Zone: "PF-1", AtMs: t0.Add(5 * time.Minute).UnixMilli(),
		Vision:  &VisionSignal{People: 120, FlowMps: 1.2},
		Network: &NetworkSignal{Devices: 260}})
	if a.Level < LevelAlert {
		t.Fatalf("a doubling, fast-rising device count is an early warning: %s %v", a.Level, a.Reasons)
	}
}

func TestBaselineLearnsSilentlyAndResistsPoisoning(t *testing.T) {
	b := NewBaseline(3, 2.0)
	k := Key("PF-1", t0)
	for i := 0; i < 3; i++ {
		if _, learned := b.Observe(k, 100); learned {
			t.Fatalf("bin must stay silent while learning (sample %d)", i)
		}
	}
	ratio, learned := b.Observe(k, 300)
	if !learned || ratio < 2.9 || ratio > 3.1 {
		t.Fatalf("ratio %v learned %v, want ~3.0 and true", ratio, learned)
	}
	mean, _ := b.Mean(k)
	if mean < 99 || mean > 101 {
		t.Fatalf("a surge must not become the new normal: mean %v", mean)
	}
}

// ── honesty when the sensors fail ─────────────────────────────────────────

func TestSilenceIsNeverSafety(t *testing.T) {
	e := engineAt(t)
	a := e.Assess(Observation{Zone: "PF-1", AtMs: t0.UnixMilli()})
	if !a.Degraded || a.PeopleSource != "none" {
		t.Fatalf("no signals must report DEGRADED, not clear: %+v", a)
	}
	if len(a.Reasons) == 0 {
		t.Fatal("a degraded assessment must say why")
	}
	if len(a.ProposalIDs) != 0 {
		t.Fatal("a blind engine must not propose crowd-directing action")
	}
	// an unknown zone is a configuration error, reported as such
	b := e.Assess(Observation{Zone: "PF-9", AtMs: t0.UnixMilli(),
		Vision: &VisionSignal{People: 500}})
	if !b.Degraded || b.Level != LevelMonitor {
		t.Fatalf("unknown zone must be degraded, not graded: %+v", b)
	}
}

// ── the human gate ────────────────────────────────────────────────────────

func TestProposalsRequireHumanApproval(t *testing.T) {
	e := engineAt(t)
	a := e.Assess(obsAt(t0, &VisionSignal{People: 450, FlowMps: 0.1}))
	if a.Level != LevelCritical {
		t.Fatalf("setup: want SURGE-CRITICAL, got %s", a.Level)
	}
	if len(a.ProposalIDs) < 4 {
		t.Fatalf("critical should propose staff, control, PIS, hold and throttle: %v", a.ProposalIDs)
	}
	pending := e.Pending()
	if len(pending) != len(a.ProposalIDs) {
		t.Fatalf("all proposals must start pending: %d vs %d", len(pending), len(a.ProposalIDs))
	}
	for _, p := range pending {
		if p.State != StatePending {
			t.Fatalf("proposal %s is %s at birth — nothing may self-approve", p.ID, p.State)
		}
		if len(p.Rationale) == 0 {
			t.Fatalf("proposal %s carries no rationale — an operator cannot judge it", p.ID)
		}
	}

	id := a.ProposalIDs[0]
	if _, err := e.Approve(id, ""); err == nil {
		t.Fatal("approval without an operator identity must be refused")
	}
	approved, err := e.Approve(id, "sm.ndls")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if approved.State != StateApproved || approved.DecidedBy != "sm.ndls" {
		t.Fatalf("approval must record who decided: %+v", approved)
	}
	if _, err := e.Approve(id, "sm.ndls"); err == nil {
		t.Fatal("a proposal must not be approvable twice")
	}
	e.MarkDispatched(id)
	if p, _ := e.Get(id); p.State != StateDispatched {
		t.Fatalf("dispatch must be recorded: %s", p.State)
	}

	// rejection closes the loop without action
	other := a.ProposalIDs[1]
	if _, err := e.Reject(other, "sm.ndls"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if p, _ := e.Get(other); p.State != StateRejected {
		t.Fatalf("rejected proposal state %s", p.State)
	}
	if _, err := e.Approve(other, "sm.ndls"); err == nil {
		t.Fatal("a rejected proposal must not later be approved")
	}
}

func TestProposalsDedupeAndExpire(t *testing.T) {
	now := t0
	e := NewEngine(testZones())
	e.Now = func() time.Time { return now }
	e.Base = NewBaseline(3, NetworkSurgeRatio)
	e.ProposalTTL = 5 * time.Minute

	first := e.Assess(obsAt(now, &VisionSignal{People: 320, FlowMps: 1.0}))
	if len(first.ProposalIDs) == 0 {
		t.Fatal("setup: expected proposals at CROWD-ALERT")
	}
	again := e.Assess(obsAt(now, &VisionSignal{People: 325, FlowMps: 1.0}))
	if len(again.ProposalIDs) != 0 {
		t.Fatalf("a live proposal must not be duplicated every tick: %v", again.ProposalIDs)
	}

	now = now.Add(6 * time.Minute) // past the TTL: stale advice is dangerous
	if len(e.Pending()) != 0 {
		t.Fatalf("expired proposals must not stay pending: %+v", e.Pending())
	}
	if p, _ := e.Get(first.ProposalIDs[0]); p.State != StateExpired {
		t.Fatalf("expected expired, got %s", p.State)
	}
	if _, err := e.Approve(first.ProposalIDs[0], "sm.ndls"); err == nil {
		t.Fatal("an expired proposal must not be approvable")
	}
	// with the old ones expired, a fresh assessment proposes again
	fresh := e.Assess(obsAt(now, &VisionSignal{People: 330, FlowMps: 1.0}))
	if len(fresh.ProposalIDs) == 0 {
		t.Fatal("after expiry the engine must propose again")
	}
}

func TestContextAndAcousticModifiers(t *testing.T) {
	e := engineAt(t)
	base := e.Assess(obsAt(t0, &VisionSignal{People: 250, FlowMps: 1.2}))
	if base.Level != LevelAdvisory {
		t.Fatalf("setup: want ADVISORY, got %s", base.Level)
	}
	e2 := engineAt(t)
	withChange := e2.Assess(Observation{Zone: "PF-1", AtMs: t0.UnixMilli(),
		Vision:  &VisionSignal{People: 250, FlowMps: 1.2},
		Context: &ContextSignal{PlatformChange: true, TrainsDelayed: 2}})
	if withChange.Level != LevelAlert {
		t.Fatalf("a platform-change announcement at density must escalate: %s", withChange.Level)
	}
	e3 := engineAt(t)
	withSound := e3.Assess(Observation{Zone: "PF-1", AtMs: t0.UnixMilli(),
		Vision:   &VisionSignal{People: 250, FlowMps: 1.2},
		Acoustic: &AcousticSignal{Deviation: 0.6}})
	if withSound.Level != LevelAlert {
		t.Fatalf("an abnormal soundscape at density must escalate: %s", withSound.Level)
	}
	// modifiers alone, on a quiet platform, must not manufacture an alarm
	e4 := engineAt(t)
	quiet := e4.Assess(Observation{Zone: "PF-1", AtMs: t0.UnixMilli(),
		Vision:   &VisionSignal{People: 50, FlowMps: 1.2},
		Acoustic: &AcousticSignal{Deviation: 0.9},
		Context:  &ContextSignal{PlatformChange: true}})
	if quiet.Level != LevelMonitor {
		t.Fatalf("modifiers must not alarm an empty platform: %s %v", quiet.Level, quiet.Reasons)
	}
}
