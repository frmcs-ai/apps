// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package appcat is the application catalogue both planes keep: one
// entry per application the plane terminates or originates, with its
// class, the 5QI / ARP the core derives for it (TS 23.501 §5.7), the MC
// service it rides (MCPTT / MCVideo / MCData) and the service that
// handles it. The plane supplies the JSON (railway: the UIC FRMCS
// application catalogue; public safety: the 3GPP MC application set);
// this package validates it, resolves entries and binds them to MC QoS
// invocation (mcqos.Binding, TS 29.514 §5.6.3.4 ReservPriority — never
// clamped: an ARP outside 1..15 is a catalogue error).
package appcat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/makemytechnology/mmt-mcx/mcqos"
)

// Class is the application's traffic class.
type Class string

const (
	Voice     Class = "voice"
	Data      Class = "data"
	Video     Class = "video"
	Telemetry Class = "telemetry"
	Safety    Class = "safety" // vital control (railway ATP / Kavach)
)

func (c Class) valid() bool {
	switch c {
	case Voice, Data, Video, Telemetry, Safety:
		return true
	}
	return false
}

// MC is the mission-critical service an application rides.
type MC string

const (
	MCPTT   MC = "MCPTT"
	MCVideo MC = "MCVideo"
	MCData  MC = "MCData"
	NonMC   MC = ""
)

// QoS is the 5G QoS the core derives for the application.
type QoS struct {
	FiveQI      int  `json:"fiveQi"`
	ArpPriority int  `json:"arpPriority"`
	PreemptCap  bool `json:"preemptCap,omitempty"`
	PreemptVuln bool `json:"preemptVuln,omitempty"`
	Gbr         bool `json:"gbr,omitempty"`
}

// App is one catalogue entry.
type App struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Owner   string `json:"owner"` // who defines it: UIC | national | 3gpp | agency | operator | vendor
	Class   Class  `json:"class"`
	QoS     QoS    `json:"qos"`
	MC      MC     `json:"mc,omitempty"`
	Binding string `json:"binding"`          // payload/service standard carried
	Safety  string `json:"safety,omitempty"` // SIL level, e.g. "SIL-4"
	Handler string `json:"handler"`          // app/service that terminates it
	Ref     string `json:"ref,omitempty"`    // spec reference
}

// Namespace is the owner prefix of the ID ("uic" of "uic.rec").
func (a App) Namespace() string {
	if i := strings.IndexByte(a.ID, '.'); i > 0 {
		return a.ID[:i]
	}
	return ""
}

// ResPrio is the TS 29.514 §5.6.3.4 ReservPriority derived from the
// entry's ARP priority level (TS 23.501 §5.7.2.2: 1 highest … 15
// lowest → PRIO_16 … PRIO_2). An ARP outside the range is an error,
// never clamped.
func (a App) ResPrio() (string, error) {
	if a.QoS.ArpPriority < 1 || a.QoS.ArpPriority > 15 {
		return "", fmt.Errorf("appcat: %s has ARP priority level %d outside TS 23.501 §5.7.2.2 range 1..15", a.ID, a.QoS.ArpPriority)
	}
	return fmt.Sprintf("PRIO_%d", 17-a.QoS.ArpPriority), nil
}

// Catalog is a validated catalogue.
type Catalog struct {
	apps []App
	byID map[string]App
}

// Load parses and validates a catalogue document {"apps": [...]}.
func Load(b []byte) (*Catalog, error) {
	var doc struct {
		Apps []App `json:"apps"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("appcat: parse: %w", err)
	}
	c := &Catalog{byID: map[string]App{}}
	for _, a := range doc.Apps {
		if err := validate(a); err != nil {
			return nil, err
		}
		if _, dup := c.byID[a.ID]; dup {
			return nil, fmt.Errorf("appcat: duplicate id %q", a.ID)
		}
		c.byID[a.ID] = a
		c.apps = append(c.apps, a)
	}
	if len(c.apps) == 0 {
		return nil, fmt.Errorf("appcat: empty catalogue")
	}
	return c, nil
}

// MustLoad is Load for an embedded seed; a bad seed is a build error,
// so it panics.
func MustLoad(name string, b []byte) *Catalog {
	c, err := Load(b)
	if err != nil {
		panic(name + ": bad embedded catalogue: " + err.Error())
	}
	return c
}

func validate(a App) error {
	if a.Namespace() == "" {
		return fmt.Errorf("appcat: id %q must be namespaced (owner.name)", a.ID)
	}
	if !a.Class.valid() {
		return fmt.Errorf("appcat: %s: invalid class %q", a.ID, a.Class)
	}
	if a.QoS.FiveQI < 1 || a.QoS.FiveQI > 255 {
		return fmt.Errorf("appcat: %s: 5qi %d out of range", a.ID, a.QoS.FiveQI)
	}
	if a.QoS.ArpPriority < 1 || a.QoS.ArpPriority > 15 {
		return fmt.Errorf("appcat: %s: arpPriority %d out of range (1..15)", a.ID, a.QoS.ArpPriority)
	}
	if a.Binding == "" {
		return fmt.Errorf("appcat: %s: binding (payload standard) required", a.ID)
	}
	if a.Handler == "" {
		return fmt.Errorf("appcat: %s: handler required", a.ID)
	}
	return nil
}

// All returns every entry in catalogue order.
func (c *Catalog) All() []App { return append([]App(nil), c.apps...) }

// ByID resolves one entry.
func (c *Catalog) ByID(id string) (App, bool) { a, ok := c.byID[id]; return a, ok }

// ByClass returns the entries of one class.
func (c *Catalog) ByClass(cl Class) []App {
	var out []App
	for _, a := range c.apps {
		if a.Class == cl {
			out = append(out, a)
		}
	}
	return out
}

// ByOwner returns the entries of one owner (case-insensitive).
func (c *Catalog) ByOwner(owner string) []App {
	var out []App
	for _, a := range c.apps {
		if strings.EqualFold(a.Owner, owner) {
			out = append(out, a)
		}
	}
	return out
}

// ── MC QoS binding ────────────────────────────────────────────────────

func service(mc MC) (mcqos.Service, bool) {
	switch mc {
	case MCPTT:
		return mcqos.MCPTT, true
	case MCVideo:
		return mcqos.MCVideo, true
	case MCData:
		return mcqos.MCData, true
	}
	return mcqos.Unspecified, false
}

// Binding is the catalogue-neutral MC QoS binding of an entry: its MC
// service and ReservPriority. A non-MC entry or an ARP outside the
// range is an error, reported, not clamped.
func Binding(app App) (mcqos.Binding, error) {
	svc, ok := service(app.MC)
	if !ok {
		return mcqos.Binding{}, fmt.Errorf("appcat: %q is not a mission-critical app (mc=%q)", app.ID, app.MC)
	}
	prio, err := mcqos.ResPrioFromARP(app.QoS.ArpPriority)
	if err != nil {
		return mcqos.Binding{}, fmt.Errorf("appcat: %q: %w", app.ID, err)
	}
	return mcqos.Binding{AppID: app.ID, Service: svc, ResPrio: prio}, nil
}

// ForApp fills the MC service type and ReservPriority of the entry
// into an AF request (mcqos.ForBinding).
func ForApp(app App, base mcqos.Request) (mcqos.Request, error) {
	b, err := Binding(app)
	if err != nil {
		return base, err
	}
	return mcqos.ForBinding(b, base)
}
