// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mclocation

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
)

// Client is the location management client of one MC service user
// (TS 24.379 §13.3): it stores the received configuration, evaluates
// the triggers against position samples, gates reports by the
// minimumReportInterval timer and sends reports as SIP MESSAGE
// requests through a transport.
type Client struct {
	svc    Service
	userID string // this client's MC service ID
	out    mcdata.Transport
	now    func() time.Time
	log    func(string, ...any)

	mu          sync.Mutex
	cfg         *Configuration
	configurer  string // P-Asserted-Identity of the configuring server (§13.3.4.2 item 1)
	last        *Fix
	lastReport  *Fix
	lastReportT time.Time
	minInterval time.Duration
	pendingIDs  []string // TriggerIds fired while the interval timer was running
	pendingReq  string   // RequestId of a request answered when the timer allows
	timer       *time.Timer
	periodic    *time.Timer
	sent        int
	stats       map[string]int
	inAreas     map[string]bool // TriggerId of specific areas the client is inside
}

// NewClient builds a client for svc.
func NewClient(svc Service, userID string, out mcdata.Transport, log func(string, ...any)) (*Client, error) {
	if !svc.valid() || userID == "" || out == nil {
		return nil, errors.New("mclocation: client needs a service, the user's MC service ID and a transport")
	}
	if log == nil {
		log = func(string, ...any) {}
	}
	return &Client{svc: svc, userID: userID, out: out, now: time.Now, log: log, stats: map[string]int{}, inAreas: map[string]bool{}}, nil
}

// HandleMessage processes a SIP MESSAGE toward the client: a
// Configuration (§13.3.2.1) or a Request (§13.3.3.1). It returns the
// response and whether the message was a location message at all.
func (c *Client) HandleMessage(req mcdata.Request, pAssertedIdentity string) (mcdata.Response, bool) {
	svc, ok := IsLocationBody(req.ContentType)
	if !ok {
		return mcdata.Response{}, false
	}
	if svc != c.svc {
		return mcdata.Response{Code: 415, Reason: "Unsupported Media Type", Warning: fmt.Sprintf("location-info of %s, this client serves %s", svc, c.svc)}, true
	}
	info, err := Parse(c.svc, req.Body)
	if err != nil {
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, true
	}
	switch {
	case info.Configuration != nil:
		if pAssertedIdentity == "" {
			pAssertedIdentity = req.From
		}
		c.Configure(info.Configuration, pAssertedIdentity)
		return mcdata.Response{Code: 200, Reason: "OK"}, true
	case info.Request != nil:
		c.OnRequest(info.Request.RequestID)
		return mcdata.Response{Code: 200, Reason: "OK"}, true
	}
	return mcdata.Response{Code: 403, Reason: "Forbidden", Warning: "a client accepts Configuration or Request only (TS 24.379 §13.3)"}, true
}

// Configure is §13.3.2.1: replace (Full) or merge (Update) the stored
// configuration, set the triggers, start the minimumReportInterval
// timer. configurer becomes the Request-URI of the reports.
func (c *Client) Configure(cfg *Configuration, configurer string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cfg.ConfigScope == ScopeUpdate && c.cfg != nil {
		merged := *c.cfg
		if cfg.NonEmergencyLocationInformation != nil {
			merged.NonEmergencyLocationInformation = cfg.NonEmergencyLocationInformation
		}
		if cfg.EmergencyLocationInformation != nil {
			merged.EmergencyLocationInformation = cfg.EmergencyLocationInformation
		}
		t := &merged.TriggeringCriteria
		n := cfg.TriggeringCriteria
		if n.CellChange != nil {
			t.CellChange = n.CellChange
		}
		if n.PeriodicReport != nil {
			t.PeriodicReport = n.PeriodicReport
		}
		if n.TravelledDistance != nil {
			t.TravelledDistance = n.TravelledDistance
		}
		if n.SignallingEvent != nil {
			t.SignallingEvent = n.SignallingEvent
		}
		if n.GeographicalAreaChange != nil {
			t.GeographicalAreaChange = n.GeographicalAreaChange
		}
		c.cfg = &merged
	} else {
		cp := *cfg
		c.cfg = &cp
	}
	c.configurer = configurer
	c.minInterval = c.intervalLocked()
	c.stats["configurations"]++
	c.log("location configuration (%s) from %s: min interval %s", cfg.ConfigScope, configurer, c.minInterval)
	c.armPeriodicLocked()
	c.armIntervalLocked() // item 3: start the minimumReportInterval timer
	// Annex F.3.3 item 3h IV: a received configuration can itself be a trigger.
	if se := c.cfg.TriggeringCriteria.SignallingEvent; se != nil && se.LocationConfigurationReceived != nil {
		c.fireLocked(se.LocationConfigurationReceived.TriggerID)
		// The configuration itself asked for a report: it goes now, the
		// interval timer restarts from it.
		if c.timer != nil {
			c.timer.Stop()
			c.timer = nil
		}
		c.flushLocked()
	}
}

// intervalLocked picks minimumIntervalLength for the current state.
func (c *Client) intervalLocked() time.Duration {
	if c.cfg == nil {
		return 0
	}
	r := c.cfg.NonEmergencyLocationInformation
	if c.last != nil && c.last.Emergency && c.cfg.EmergencyLocationInformation != nil {
		r = c.cfg.EmergencyLocationInformation
	}
	if r == nil {
		return 0
	}
	return time.Duration(r.MinimumIntervalLength) * time.Second
}

func (c *Client) armIntervalLocked() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if c.minInterval <= 0 {
		return
	}
	c.timer = time.AfterFunc(c.minInterval, c.onIntervalExpiry)
}

func (c *Client) armPeriodicLocked() {
	if c.periodic != nil {
		c.periodic.Stop()
		c.periodic = nil
	}
	if c.cfg == nil || c.cfg.TriggeringCriteria.PeriodicReport == nil {
		return
	}
	p := c.cfg.TriggeringCriteria.PeriodicReport
	c.periodic = time.AfterFunc(time.Duration(p.Value)*time.Second, func() {
		c.mu.Lock()
		if c.cfg != nil && c.cfg.TriggeringCriteria.PeriodicReport != nil {
			c.fireLocked(c.cfg.TriggeringCriteria.PeriodicReport.TriggerID)
			c.flushLocked()
			c.armPeriodicLocked()
		}
		c.mu.Unlock()
	})
}

// onIntervalExpiry is §13.3.4.1: when the interval timer fires and
// triggers are still pending, send the report.
func (c *Client) onIntervalExpiry() {
	c.mu.Lock()
	c.timer = nil
	if len(c.pendingIDs) > 0 || c.pendingReq != "" {
		c.sendLocked()
	}
	c.mu.Unlock()
}

// OnRequest is §13.3.3.1: an explicit request → report (item 1) and
// the interval timer is reset (item 2).
func (c *Client) OnRequest(requestID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats["requests"]++
	c.pendingReq = requestID
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.sendLocked()
}

// SignalInitialLogOn fires the InitialLogOn signalling trigger.
func (c *Client) SignalInitialLogOn() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg != nil && c.cfg.TriggeringCriteria.SignallingEvent != nil && c.cfg.TriggeringCriteria.SignallingEvent.InitialLogOn != nil {
		c.fireLocked(c.cfg.TriggeringCriteria.SignallingEvent.InitialLogOn.TriggerID)
		c.flushLocked()
	}
}

// Update feeds a position sample and evaluates the configured
// triggers: cell change, travelled distance since the last report,
// and geographical area enter / exit.
func (c *Client) Update(f Fix) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prev := c.last
	cp := f
	c.last = &cp
	c.stats["fixes"]++
	if c.cfg == nil {
		return
	}
	t := c.cfg.TriggeringCriteria
	if t.CellChange != nil && f.ECGI != "" {
		if prev != nil && prev.ECGI != "" && prev.ECGI != f.ECGI {
			if t.CellChange.AnyCellChange != nil {
				c.fireLocked(t.CellChange.AnyCellChange.TriggerID)
			}
			for _, x := range t.CellChange.ExitSpecificCell {
				if x.ECGI == prev.ECGI {
					c.fireLocked(x.TriggerID)
				}
			}
		}
		if prev == nil || prev.ECGI != f.ECGI {
			for _, e := range t.CellChange.EnterSpecificCell {
				if e.ECGI == f.ECGI {
					c.fireLocked(e.TriggerID)
				}
			}
		}
	}
	if t.TravelledDistance != nil {
		ref := c.lastReport
		if ref == nil {
			ref = prev
		}
		if ref != nil && DistanceM(ref.Lat, ref.Lon, f.Lat, f.Lon) >= float64(t.TravelledDistance.Value) {
			c.fireLocked(t.TravelledDistance.TriggerID)
		}
	}
	if g := t.GeographicalAreaChange; g != nil {
		for _, a := range g.EnterSpecificAreaType {
			in := a.GeographicalArea.ContainsAt(f.Lat, f.Lon, f.Altitude)
			was := c.inAreas[a.TriggerID]
			if in && !was {
				c.fireLocked(a.TriggerID)
				if g.AnyAreaChange != nil {
					c.fireLocked(g.AnyAreaChange.TriggerID)
				}
			}
			c.inAreas[a.TriggerID] = in
		}
		for _, a := range g.ExitSpecificAreaType {
			in := a.GeographicalArea.ContainsAt(f.Lat, f.Lon, f.Altitude)
			was, known := c.inAreas[a.TriggerID]
			if known && was && !in {
				c.fireLocked(a.TriggerID)
				if g.AnyAreaChange != nil {
					c.fireLocked(g.AnyAreaChange.TriggerID)
				}
			}
			c.inAreas[a.TriggerID] = in
		}
	}
	c.flushLocked()
}

// fireLocked records a fired trigger; flushLocked sends the pending
// set unless the minimumReportInterval timer is running (§13.3.4.1),
// so every trigger that fires on one evaluation lands in one report
// (§13.3.4.2 item 3b: all fired TriggerIds).
func (c *Client) fireLocked(id string) {
	for _, p := range c.pendingIDs {
		if p == id {
			return
		}
	}
	c.pendingIDs = append(c.pendingIDs, id)
	c.stats["triggers_fired"]++
}

func (c *Client) flushLocked() {
	if c.timer == nil && (len(c.pendingIDs) > 0 || c.pendingReq != "") {
		c.sendLocked()
	}
}

// sendLocked is §13.3.4.2: the MESSAGE toward the configurer with the
// Report (ReportID from a pending request, fired TriggerIds, the
// location elements the configuration asked for), then the interval
// timer restarts and triggers reset.
func (c *Client) sendLocked() {
	if c.configurer == "" || c.cfg == nil {
		c.pendingIDs, c.pendingReq = nil, ""
		return
	}
	rep := &Report{ReportType: ReportNonEmergency, TriggerID: c.pendingIDs, ReportID: c.pendingReq}
	requested := c.cfg.NonEmergencyLocationInformation
	if c.last != nil && c.last.Emergency && c.cfg.EmergencyLocationInformation != nil {
		rep.ReportType = ReportEmergency
		requested = c.cfg.EmergencyLocationInformation
	}
	if c.last != nil && requested != nil {
		if requested.GeographicalCoordinate != nil {
			if p, err := NewPointWithVertical(c.last.Lat, c.last.Lon, c.last.Altitude, c.last.Floor); err == nil {
				rep.CurrentLocation.CurrentCoordinate = &p
			} else {
				c.log("location report: %v", err)
			}
		}
		if requested.ServingEcgi != nil && c.last.ECGI != "" {
			rep.CurrentLocation.CurrentServingEcgi = &CellLocation{Type: "Normal", ECGI: c.last.ECGI}
		}
		rep.CurrentLocation.AnyExt = &LocationExt{Timestamp: Timestamp(c.now())}
	}
	body, err := (&Info{Report: rep}).Marshal(c.svc)
	if err != nil {
		c.log("location report: %v", err)
		return
	}
	og := mcdata.Outgoing{Method: "MESSAGE", RequestURI: c.configurer, From: c.userID, To: c.configurer,
		Headers: map[string][]string{"Accept-Contact": {AcceptContactFeatureTag(c.svc)}}, ContentType: c.svc.MIME(), Body: body}
	ids := c.pendingIDs
	c.pendingIDs, c.pendingReq = nil, ""
	if c.last != nil {
		lr := *c.last
		c.lastReport = &lr
	}
	c.lastReportT = c.now()
	c.sent++
	c.minInterval = c.intervalLocked()
	c.armIntervalLocked()
	go func() {
		code, warning, err := c.out.Send(og)
		c.mu.Lock()
		if err != nil {
			c.stats["report_errors"]++
			c.log("location report (%v): %v", ids, err)
		} else {
			c.stats[fmt.Sprintf("report_%d", code)]++
			if code >= 300 {
				c.log("location report (%v) refused: %d %s", ids, code, warning)
			}
		}
		c.mu.Unlock()
	}()
}

// Snapshot is the operator view.
func (c *Client) Snapshot() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := map[string]int{}
	for k, v := range c.stats {
		stats[k] = v
	}
	out := map[string]any{"service": string(c.svc), "user": c.userID, "configured": c.cfg != nil, "configurer": c.configurer, "reports_sent": c.sent, "stats": stats,
		"min_interval_s": c.minInterval.Seconds(), "pending_triggers": append([]string(nil), c.pendingIDs...)}
	if c.last != nil {
		lf := map[string]any{"lat": c.last.Lat, "lon": c.last.Lon, "ecgi": c.last.ECGI, "emergency": c.last.Emergency}
		if a := c.last.Altitude; a != nil {
			lf["altitude_m"] = a.MetresUp
			lf["altitude_source"] = string(a.Source)
			lf["altitude_reference"] = string(a.Reference)
			if a.ConfidencePct > 0 {
				lf["altitude_confidence_pct"] = a.ConfidencePct
			}
		}
		if fl := c.last.Floor; fl != nil {
			lf["building"] = fl.Building
			lf["floor"] = fl.Floor
		}
		out["last_fix"] = lf
	}
	if !c.lastReportT.IsZero() {
		out["last_report_at"] = c.lastReportT.UTC().Format(time.RFC3339)
	}
	return out
}
