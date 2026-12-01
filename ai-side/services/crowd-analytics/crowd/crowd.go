// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package crowd is the station crowd-safety analytics core: the
// model-free logic behind CROWD-APPLICATIONS.md. It fuses platform
// vision, the network-as-sensor signal (per-cell device counts and
// RACH rate off the E2 KPM loop), acoustics and operational context
// into a graded assessment — and, crucially, it PROPOSES actions
// rather than taking them.
//
// Two invariants the tests enforce:
//
//  1. Nothing is ever dispatched without a human approval. Crowd-
//     directing is a human decision: a wrong automated announcement
//     causes the very crush it was meant to prevent. The engine has
//     no forwarder and cannot emit; it returns pending proposals that
//     an operator must approve before the sidecar sends anything
//     through the conformant services.
//  2. Silence is never safety. When every signal is stale the
//     assessment is marked Degraded with a reason — a crowd system
//     that goes quiet when its sensors fail is more dangerous than no
//     system at all.
//
// The physics, briefly (§2 of the note): absolute density is a weak
// predictor of a crush. What precedes one is flow stall and counter-
// flow at a choke point, and accumulation outrunning egress capacity.
// So the actionable numbers here are the stall/counter-flow flags and
// time-to-critical, not density alone.
package crowd

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"time"
)

// ── levels ────────────────────────────────────────────────────────────────

// Level is the graded crowd state. There is deliberately no level that
// commands anything: the top of the ladder is a multi-agency alarm,
// still routed to humans.
type Level int

const (
	LevelMonitor  Level = iota // normal; observe only
	LevelAdvisory              // staff should look
	LevelAlert                 // station master + control room, crowd-directing proposed
	LevelCritical              // multi-agency surge response proposed
)

func (l Level) String() string {
	switch l {
	case LevelAdvisory:
		return "CROWD-ADVISORY"
	case LevelAlert:
		return "CROWD-ALERT"
	case LevelCritical:
		return "SURGE-CRITICAL"
	default:
		return "MONITOR"
	}
}

func (l Level) MarshalJSON() ([]byte, error) { return []byte(`"` + l.String() + `"`), nil }

func clampLevel(l Level) Level {
	if l > LevelCritical {
		return LevelCritical
	}
	if l < LevelMonitor {
		return LevelMonitor
	}
	return l
}

// ── configuration ─────────────────────────────────────────────────────────

// ZoneConfig describes one monitored space: a platform, a concourse, or
// — the ones that actually kill people — a choke point (foot-over-bridge
// stairs, a subway mouth, a gate line).
type ZoneConfig struct {
	Station string `json:"station"`
	Name    string `json:"name"`           // "FOB-2 stairs (up end)"
	Kind    string `json:"kind"`           // platform | concourse | chokepoint
	AreaM2  float64 `json:"areaM2"`
	// EgressWidthM drives egress capacity at a choke point (metres of
	// usable width). Zero means "not a metered egress".
	EgressWidthM float64 `json:"egressWidthM,omitempty"`
	// Density thresholds in people/m². Defaults follow the usual
	// level-of-service breakpoints; every station can override them.
	AdvisoryDensity float64 `json:"advisoryDensity,omitempty"`
	AlertDensity    float64 `json:"alertDensity,omitempty"`
	CriticalDensity float64 `json:"criticalDensity,omitempty"`
	// Cells are the gNB cells whose device counts map onto this zone.
	Cells []string `json:"cells,omitempty"`
	// Recipients for proposals (FRMCS RemoteIds; the sidecar never
	// resolves them — the conformant services do).
	StaffTargets   []string `json:"staffTargets,omitempty"`
	PisTargets     []string `json:"pisTargets,omitempty"`
	ControlTargets []string `json:"controlTargets,omitempty"`
	// AlternativeRoute is named in crowd-directing proposals ("use FOB 2").
	AlternativeRoute string `json:"alternativeRoute,omitempty"`
}

// Defaults for the tunables, applied where a zone leaves them zero.
const (
	DefaultAdvisoryDensity = 2.0  // people/m² — dense but flowing
	DefaultAlertDensity    = 3.0  // movement becomes constrained
	DefaultCriticalDensity = 4.0  // crush territory
	SpecificFlowPps        = 1.1  // people per metre of width per second
	StallFlowMps           = 0.3  // below this, at density, the crowd is stalled
	CounterFlowFraction    = 0.20 // counter-flow share that means friction
	TTCAlertS              = 300  // time-to-critical that earns an alert
	TTCCriticalS           = 120  // ... and a surge-critical
	NetworkSurgeRatio      = 2.0  // devices vs learned normal that means "surge forming"
	NetworkRisePerMin      = 60.0 // devices/min gradient that corroborates it
	AcousticDeviation      = 0.35 // acoustic baseline deviation that escalates
)

func (z ZoneConfig) advisoryDensity() float64 {
	if z.AdvisoryDensity > 0 {
		return z.AdvisoryDensity
	}
	return DefaultAdvisoryDensity
}

func (z ZoneConfig) alertDensity() float64 {
	if z.AlertDensity > 0 {
		return z.AlertDensity
	}
	return DefaultAlertDensity
}

func (z ZoneConfig) criticalDensity() float64 {
	if z.CriticalDensity > 0 {
		return z.CriticalDensity
	}
	return DefaultCriticalDensity
}

// Density converts an occupancy estimate into people/m².
func (z ZoneConfig) Density(people float64) float64 {
	if z.AreaM2 <= 0 {
		return 0
	}
	return people / z.AreaM2
}

// EgressCapacityPps is how many people per second the zone can clear —
// the denominator that turns an inflow into a countdown.
func (z ZoneConfig) EgressCapacityPps() float64 {
	return z.EgressWidthM * SpecificFlowPps
}

// TimeToCritical returns seconds until the zone reaches critical density
// at the current net accumulation rate, and whether it is accumulating
// at all. This — not density — is the number an operator can act on.
func (z ZoneConfig) TimeToCritical(people, inflowPps float64) (float64, bool) {
	capacity := z.EgressCapacityPps()
	net := inflowPps - capacity
	if net <= 0 || z.AreaM2 <= 0 {
		return 0, false
	}
	headroom := z.criticalDensity()*z.AreaM2 - people
	if headroom <= 0 {
		return 0, true // already there
	}
	return headroom / net, true
}

// ── signals ───────────────────────────────────────────────────────────────

// VisionSignal is the platform-camera estimate. Nil means no fresh
// vision — blinded, dark, or the link is down.
type VisionSignal struct {
	People           float64 `json:"people"`
	FlowMps          float64 `json:"flowMps"`
	CounterFlowRatio float64 `json:"counterFlowRatio"`
	InflowPps        float64 `json:"inflowPps"`
}

// NetworkSignal is the network-as-sensor observation: per-cell connected
// devices and RACH attempt rate, straight off the E2 KPM loop. It is a
// proxy — see Calibration — but it works at night, through smoke, and
// where no camera looks.
type NetworkSignal struct {
	Devices  float64 `json:"devices"`
	RachRate float64 `json:"rachRate,omitempty"`
}

// AcousticSignal carries the station soundscape's deviation from its own
// learned normal (0..1) — the same baseline discipline as the cab radio.
type AcousticSignal struct {
	Deviation float64 `json:"deviation"`
}

// ContextSignal is the operational state that drives accumulation:
// delayed trains pile people up, and a platform-change announcement is
// the classic surge trigger.
type ContextSignal struct {
	TrainsDelayed  int  `json:"trainsDelayed,omitempty"`
	TrainsHeld     int  `json:"trainsHeld,omitempty"`
	PlatformChange bool `json:"platformChange,omitempty"`
}

// Observation is one fused sample for one zone. Absent signals are nil —
// the engine reports what it actually knows.
type Observation struct {
	Zone     string          `json:"zone"`
	AtMs     int64           `json:"atMs,omitempty"`
	Vision   *VisionSignal   `json:"vision,omitempty"`
	Network  *NetworkSignal  `json:"network,omitempty"`
	Acoustic *AcousticSignal `json:"acoustic,omitempty"`
	Context  *ContextSignal  `json:"context,omitempty"`
}

// ── learned normal (per zone × hour × daytype) ─────────────────────────────

type bin struct {
	mean float64
	n    int
}

// Baseline is the station's memory of its own normal: a running mean per
// (zone, day type, hour). Silent while learning; a deviation must be
// sustained before it counts; deviant samples never teach the mean.
//
// Same pattern as the cab radio's corridor and acoustic memories — learn
// the normal, detect the deviation — applied to crowd counts.
type Baseline struct {
	LearnN    int     // samples per bin before the bin may judge
	Threshold float64 // ratio above normal that counts as deviant
	bins      map[string]*bin
}

func NewBaseline(learnN int, threshold float64) *Baseline {
	if learnN <= 0 {
		learnN = 20
	}
	if threshold <= 0 {
		threshold = NetworkSurgeRatio
	}
	return &Baseline{LearnN: learnN, Threshold: threshold, bins: map[string]*bin{}}
}

// Key is the bin identity: zone, weekday/weekend, hour of day.
func Key(zone string, at time.Time) string {
	day := "wd"
	if wd := at.Weekday(); wd == time.Saturday || wd == time.Sunday {
		day = "we"
	}
	return fmt.Sprintf("%s|%s|%02d", zone, day, at.Hour())
}

// Observe folds v into its bin and reports (ratio, learned). While the
// bin is still learning, learned is false and the caller must not judge.
// A sample well above normal is measured but not learned from — the
// poisoning guard: a crowd surge must never become "normal for 18:00".
func (b *Baseline) Observe(key string, v float64) (ratio float64, learned bool) {
	e := b.bins[key]
	if e == nil {
		b.bins[key] = &bin{mean: v, n: 1}
		return 1, false
	}
	if e.n < b.LearnN {
		e.mean = (e.mean*float64(e.n) + v) / float64(e.n+1)
		e.n++
		return 1, false
	}
	if e.mean <= 0 {
		return 1, true
	}
	ratio = v / e.mean
	if ratio < 1+((b.Threshold-1)/2) { // comfortably normal: keep teaching
		n := math.Min(float64(e.n), 500)
		e.mean = (e.mean*n + v) / (n + 1)
		e.n++
	}
	return ratio, true
}

// Mean exposes a bin's learned normal (for /status and tests).
func (b *Baseline) Mean(key string) (float64, int) {
	if e := b.bins[key]; e != nil {
		return e.mean, e.n
	}
	return 0, 0
}

// ── network → people calibration ──────────────────────────────────────────

// Calibration turns the network's device count into a people estimate.
// The ratio is per zone and learned from vision ground truth whenever
// both are fresh — phone penetration, multi-SIM and idle devices differ
// by station, so the honest answer is to measure it here rather than
// assume it. Guards keep a tiny or implausible sample from poisoning it.
type Calibration struct {
	Alpha      float64 // EMA weight for new observations
	MinDevices float64 // below this, the sample is too small to learn from
	MinRatio   float64
	MaxRatio   float64
	// mu guards ratios and counts. Learn is called from every /event
	// handler goroutine, and an unguarded map write is not a data race
	// warning in Go — it is `fatal error: concurrent map writes`, which
	// kills the WHOLE process unrecoverably. That is exactly how this
	// service died minutes into the 100K and 1M load runs: two
	// simultaneous observations, one dead sidecar, and every event
	// after it scored as ConnectionRefused.
	mu         sync.Mutex
	ratios     map[string]float64
	counts     map[string]int
}

func NewCalibration() *Calibration {
	return &Calibration{
		Alpha: 0.2, MinDevices: 5, MinRatio: 0.5, MaxRatio: 20,
		ratios: map[string]float64{}, counts: map[string]int{},
	}
}

// Learn folds one (people, devices) pair into the zone's ratio. Returns
// false when the sample is rejected.
func (c *Calibration) Learn(zone string, people, devices float64) bool {
	if devices < c.MinDevices || people <= 0 {
		return false
	}
	r := people / devices
	if r < c.MinRatio || r > c.MaxRatio {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cur, ok := c.ratios[zone]; ok {
		c.ratios[zone] = cur*(1-c.Alpha) + r*c.Alpha
	} else {
		c.ratios[zone] = r
	}
	c.counts[zone]++
	return true
}

// Estimate converts devices into people for a zone. ok is false until
// the zone has a learned ratio — an uncalibrated station must not
// pretend to count people from radios.
func (c *Calibration) Estimate(zone string, devices float64) (float64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.ratios[zone]
	if !ok || c.counts[zone] < 3 {
		return 0, false
	}
	return devices * r, true
}

// Ratio reports the learned people-per-device for a zone.
func (c *Calibration) Ratio(zone string) (float64, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ratios[zone], c.counts[zone]
}

// ── proposals (the human gate) ────────────────────────────────────────────

// Proposal states.
const (
	StatePending    = "pending"
	StateApproved   = "approved"
	StateRejected   = "rejected"
	StateDispatched = "dispatched"
	StateExpired    = "expired"
)

// Proposal actions.
const (
	ActionStaffAdvisory = "staff-advisory"   // tell the platform staff
	ActionPisAnnounce   = "pis-announce"     // crowd-directing announcement
	ActionControlAlert  = "control-alert"    // station master + control room
	ActionHoldTrain     = "hold-train-advice" // hold the incoming train outside
	ActionThrottleEntry = "throttle-entry"   // stop admitting at the gate line
)

// Proposal is a recommended action awaiting a human decision. It is the
// only way anything reaches the conformant services, and it never
// approves itself.
type Proposal struct {
	ID         string   `json:"id"`
	Zone       string   `json:"zone"`
	Station    string   `json:"station"`
	Action     string   `json:"action"`
	Level      Level    `json:"level"`
	Text       string   `json:"text"`
	Targets    []string `json:"targets"`
	Rationale  []string `json:"rationale"`
	CreatedMs  int64    `json:"createdMs"`
	State      string   `json:"state"`
	DecidedBy  string   `json:"decidedBy,omitempty"`
	DecidedMs  int64    `json:"decidedMs,omitempty"`
}

// ── assessment ────────────────────────────────────────────────────────────

// Assessment is what the engine concluded for one zone, with the
// provenance of every number it used.
type Assessment struct {
	Zone            string   `json:"zone"`
	Station         string   `json:"station"`
	Level           Level    `json:"level"`
	People          float64  `json:"people"`
	PeopleSource    string   `json:"peopleSource"` // vision | network-estimate | none
	Density         float64  `json:"density"`
	TimeToCriticalS float64  `json:"timeToCriticalS,omitempty"`
	Stalled         bool     `json:"stalled,omitempty"`
	CounterFlow     bool     `json:"counterFlow,omitempty"`
	Degraded        bool     `json:"degraded,omitempty"`
	Reasons         []string `json:"reasons"`
	ProposalIDs     []string `json:"proposalIds,omitempty"`
	AtMs            int64    `json:"atMs"`
}

// ── engine ────────────────────────────────────────────────────────────────

// Engine holds the station model and the pending proposals. It has no
// forwarder and no network client: it is structurally incapable of
// dispatching anything. The sidecar dispatches, and only what a human
// approved.
type Engine struct {
	Zones map[string]ZoneConfig
	Base  *Baseline
	Cal   *Calibration
	// ProposalTTL expires stale advice — a crowd instruction that
	// describes a situation from ten minutes ago is dangerous.
	ProposalTTL time.Duration
	// Now is injectable for tests.
	Now func() time.Time

	mu        sync.Mutex
	proposals map[string]*Proposal
	seq       int
	trend     map[string]trendSample
	lastLevel map[string]Level
}

type trendSample struct {
	devices float64
	at      time.Time
}

// NewEngine builds an engine over a zone map.
func NewEngine(zones map[string]ZoneConfig) *Engine {
	return &Engine{
		Zones:       zones,
		Base:        NewBaseline(20, NetworkSurgeRatio),
		Cal:         NewCalibration(),
		ProposalTTL: 10 * time.Minute,
		Now:         time.Now,
		proposals:   map[string]*Proposal{},
		trend:       map[string]trendSample{},
		lastLevel:   map[string]Level{},
	}
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Assess fuses one observation into a graded assessment, creating
// pending proposals when the level warrants them.
func (e *Engine) Assess(obs Observation) Assessment {
	at := e.now()
	if obs.AtMs > 0 {
		at = time.UnixMilli(obs.AtMs)
	}
	z, known := e.Zones[obs.Zone]
	a := Assessment{Zone: obs.Zone, Station: z.Station, AtMs: at.UnixMilli(),
		Level: LevelMonitor, Reasons: []string{}}
	if !known {
		a.Degraded = true
		a.PeopleSource = "none"
		a.Reasons = append(a.Reasons, "unknown zone — not in the station model")
		return a
	}

	// 1. How many people, and how do we know?
	switch {
	case obs.Vision != nil:
		a.People, a.PeopleSource = obs.Vision.People, "vision"
		if obs.Network != nil {
			// ground truth present: this is when the proxy gets calibrated
			e.Cal.Learn(obs.Zone, obs.Vision.People, obs.Network.Devices)
		}
	case obs.Network != nil:
		if p, ok := e.Cal.Estimate(obs.Zone, obs.Network.Devices); ok {
			a.People, a.PeopleSource = p, "network-estimate"
			a.Degraded = true
			a.Reasons = append(a.Reasons, "no fresh vision — count estimated from network devices")
		} else {
			a.PeopleSource = "none"
			a.Degraded = true
			a.Reasons = append(a.Reasons,
				"no fresh vision and no calibration for this zone — network count not convertible")
		}
	default:
		a.PeopleSource = "none"
		a.Degraded = true
		a.Reasons = append(a.Reasons, "no fresh signal — crowd sensing DEGRADED, not clear")
		e.rememberLevel(obs.Zone, a.Level)
		return a
	}

	// 2. Density ladder — the coarse term.
	if a.PeopleSource != "none" {
		a.Density = z.Density(a.People)
		switch {
		case a.Density >= z.criticalDensity():
			a.Level = LevelCritical
			a.Reasons = append(a.Reasons, fmt.Sprintf("density %.1f/m² at or above critical %.1f",
				a.Density, z.criticalDensity()))
		case a.Density >= z.alertDensity():
			a.Level = LevelAlert
			a.Reasons = append(a.Reasons, fmt.Sprintf("density %.1f/m² above alert %.1f",
				a.Density, z.alertDensity()))
		case a.Density >= z.advisoryDensity():
			a.Level = LevelAdvisory
			a.Reasons = append(a.Reasons, fmt.Sprintf("density %.1f/m² above advisory %.1f",
				a.Density, z.advisoryDensity()))
		}
	}

	// 3. The precursors that actually predict a crush.
	if obs.Vision != nil {
		v := obs.Vision
		if a.Density >= z.advisoryDensity() && v.FlowMps < StallFlowMps {
			a.Stalled = true
			a.Level = clampLevel(a.Level + 1)
			a.Reasons = append(a.Reasons,
				fmt.Sprintf("flow stalled (%.2f m/s) at density %.1f/m² — turbulence precursor", v.FlowMps, a.Density))
		}
		if a.Density >= z.advisoryDensity() && v.CounterFlowRatio >= CounterFlowFraction {
			a.CounterFlow = true
			a.Level = clampLevel(a.Level + 1)
			a.Reasons = append(a.Reasons,
				fmt.Sprintf("counter-flow %.0f%% at a choke point — friction", v.CounterFlowRatio*100))
		}
		if ttc, accumulating := z.TimeToCritical(a.People, v.InflowPps); accumulating {
			a.TimeToCriticalS = math.Round(ttc)
			switch {
			case ttc <= TTCCriticalS:
				a.Level = clampLevel(maxLevel(a.Level, LevelCritical))
				a.Reasons = append(a.Reasons,
					fmt.Sprintf("inflow %.1f/s exceeds egress %.1f/s — critical density in ~%.0fs",
						v.InflowPps, z.EgressCapacityPps(), ttc))
			case ttc <= TTCAlertS:
				a.Level = clampLevel(maxLevel(a.Level, LevelAlert))
				a.Reasons = append(a.Reasons,
					fmt.Sprintf("accumulating: critical density in ~%.0fs at current inflow", ttc))
			}
		}
	}

	// 4. Network-as-sensor: the early-warning term. A surge shows in the
	//    device count and its gradient before it shows in platform density.
	if obs.Network != nil {
		ratio, learned := e.Base.Observe(Key(obs.Zone, at), obs.Network.Devices)
		rise := e.deviceRise(obs.Zone, obs.Network.Devices, at)
		if learned && ratio >= NetworkSurgeRatio {
			reason := fmt.Sprintf("network devices %.1f× the learned normal for this hour", ratio)
			if rise >= NetworkRisePerMin {
				reason += fmt.Sprintf(", rising %.0f/min", rise)
				a.Level = clampLevel(maxLevel(a.Level, LevelAlert))
			} else {
				a.Level = clampLevel(maxLevel(a.Level, LevelAdvisory))
			}
			a.Reasons = append(a.Reasons, reason)
		}
	}

	// 5. Acoustic and context modifiers.
	if obs.Acoustic != nil && obs.Acoustic.Deviation >= AcousticDeviation && a.Level >= LevelAdvisory {
		a.Level = clampLevel(a.Level + 1)
		a.Reasons = append(a.Reasons,
			fmt.Sprintf("station soundscape %.2f from its own normal", obs.Acoustic.Deviation))
	}
	if obs.Context != nil {
		if obs.Context.PlatformChange && a.Level >= LevelAdvisory {
			a.Level = clampLevel(a.Level + 1)
			a.Reasons = append(a.Reasons, "platform-change announcement in force — surge trigger")
		}
		if obs.Context.TrainsDelayed > 0 {
			a.Reasons = append(a.Reasons,
				fmt.Sprintf("%d train(s) delayed — accumulation driver", obs.Context.TrainsDelayed))
		}
	}

	// 6. Proposals — pending, never dispatched here.
	a.ProposalIDs = e.propose(z, a)
	e.rememberLevel(obs.Zone, a.Level)
	return a
}

func maxLevel(a, b Level) Level {
	if a > b {
		return a
	}
	return b
}

func (e *Engine) rememberLevel(zone string, l Level) {
	e.mu.Lock()
	e.lastLevel[zone] = l
	e.mu.Unlock()
}

// deviceRise reports devices/minute since the previous sample.
func (e *Engine) deviceRise(zone string, devices float64, at time.Time) float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	prev, ok := e.trend[zone]
	e.trend[zone] = trendSample{devices: devices, at: at}
	if !ok {
		return 0
	}
	dt := at.Sub(prev.at).Minutes()
	if dt <= 0 {
		return 0
	}
	return (devices - prev.devices) / dt
}

// propose creates the pending proposals a level calls for, deduplicated
// against anything already awaiting a decision for the same zone+action.
func (e *Engine) propose(z ZoneConfig, a Assessment) []string {
	if a.Level < LevelAdvisory {
		return nil
	}
	type want struct {
		action  string
		targets []string
		text    string
	}
	var wants []want
	where := z.Name
	if where == "" {
		where = a.Zone
	}
	head := fmt.Sprintf("[%s] %s", a.Level, where)

	wants = append(wants, want{ActionStaffAdvisory, z.StaffTargets,
		fmt.Sprintf("%s: %s. Staff to attend and report.", head, summarize(a))})
	if a.Level >= LevelAlert {
		alt := z.AlternativeRoute
		if alt == "" {
			alt = "the alternative route"
		}
		wants = append(wants,
			want{ActionControlAlert, z.ControlTargets,
				fmt.Sprintf("%s: %s. Control room to assess holding and entry control.", head, summarize(a))},
			want{ActionPisAnnounce, z.PisTargets,
				fmt.Sprintf("Passenger announcement (PROPOSED, requires approval): congestion at %s — please use %s.", where, alt)})
	}
	if a.Level >= LevelCritical {
		wants = append(wants,
			want{ActionHoldTrain, z.ControlTargets,
				fmt.Sprintf("%s: propose holding inbound services outside the station until egress recovers.", head)},
			want{ActionThrottleEntry, z.ControlTargets,
				fmt.Sprintf("%s: propose suspending entry at the gate line and ticket sales for this station.", head)})
	}

	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expireLocked(now)
	var ids []string
	for _, w := range wants {
		if e.pendingLocked(a.Zone, w.action) != nil {
			continue // one live proposal per zone+action; operators need a decision, not a queue
		}
		e.seq++
		p := &Proposal{
			ID:        fmt.Sprintf("cp-%d", e.seq),
			Zone:      a.Zone,
			Station:   z.Station,
			Action:    w.action,
			Level:     a.Level,
			Text:      w.text,
			Targets:   append([]string(nil), w.targets...),
			Rationale: append([]string(nil), a.Reasons...),
			CreatedMs: now.UnixMilli(),
			State:     StatePending,
		}
		e.proposals[p.ID] = p
		ids = append(ids, p.ID)
	}
	return ids
}

func summarize(a Assessment) string {
	s := fmt.Sprintf("~%.0f people, density %.1f/m² (%s)", a.People, a.Density, a.PeopleSource)
	if a.Stalled {
		s += ", flow stalled"
	}
	if a.CounterFlow {
		s += ", counter-flow"
	}
	if a.TimeToCriticalS > 0 {
		s += fmt.Sprintf(", critical in ~%.0fs", a.TimeToCriticalS)
	}
	return s
}

func (e *Engine) pendingLocked(zone, action string) *Proposal {
	for _, p := range e.proposals {
		if p.Zone == zone && p.Action == action && p.State == StatePending {
			return p
		}
	}
	return nil
}

func (e *Engine) expireLocked(now time.Time) {
	if e.ProposalTTL <= 0 {
		return
	}
	for _, p := range e.proposals {
		if p.State == StatePending && now.Sub(time.UnixMilli(p.CreatedMs)) > e.ProposalTTL {
			p.State = StateExpired
		}
	}
}

// Pending lists the proposals awaiting a decision, newest first.
func (e *Engine) Pending() []Proposal {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expireLocked(e.now())
	out := []Proposal{}          // never nil: an empty list must marshal as [], not null
	for _, p := range e.proposals {
		if p.State == StatePending {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs > out[j].CreatedMs })
	return out
}

// Get returns a copy of one proposal.
func (e *Engine) Get(id string) (Proposal, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok := e.proposals[id]
	if !ok {
		return Proposal{}, false
	}
	return *p, true
}

// Approve marks a pending proposal approved and returns it for dispatch.
// This is the human gate: no other path exists to a dispatchable action.
func (e *Engine) Approve(id, who string) (Proposal, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expireLocked(e.now())
	p, ok := e.proposals[id]
	if !ok {
		return Proposal{}, fmt.Errorf("no such proposal %q", id)
	}
	if p.State != StatePending {
		return Proposal{}, fmt.Errorf("proposal %s is %s, not pending", id, p.State)
	}
	if who == "" {
		return Proposal{}, fmt.Errorf("approval requires an operator identity")
	}
	p.State = StateApproved
	p.DecidedBy = who
	p.DecidedMs = e.now().UnixMilli()
	return *p, nil
}

// Reject closes a proposal without action.
func (e *Engine) Reject(id, who string) (Proposal, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok := e.proposals[id]
	if !ok {
		return Proposal{}, fmt.Errorf("no such proposal %q", id)
	}
	if p.State != StatePending {
		return Proposal{}, fmt.Errorf("proposal %s is %s, not pending", id, p.State)
	}
	p.State = StateRejected
	p.DecidedBy = who
	p.DecidedMs = e.now().UnixMilli()
	return *p, nil
}

// MarkDispatched records that an approved proposal reached the
// conformant services.
func (e *Engine) MarkDispatched(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p, ok := e.proposals[id]; ok && p.State == StateApproved {
		p.State = StateDispatched
	}
}

// Levels reports the last assessed level per zone (for /status).
func (e *Engine) Levels() map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]string{}
	for z, l := range e.lastLevel {
		out[z] = l.String()
	}
	return out
}
