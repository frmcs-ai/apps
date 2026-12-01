// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mclocation

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
)

// Server is the location management side of the participating MC
// service function (TS 24.379 §13.2): it configures clients
// (§13.2.2), requests reports (§13.2.3.1), consumes reports
// (§13.2.4.1) and keeps the latest location per MC service ID. Named
// areas mapped to a responsible controller give the location-dependent
// addressing the railway plane needs (reach the controller for the
// train's current area) and the emergency-alert / group-area entry and
// exit events of §13.2.4.1 items 2–3.
type Server struct {
	svc Service
	psi string // participating function PSI (P-Asserted-Identity, §13.2.2 item 6)
	out mcdata.Transport
	now func() time.Time
	log func(string, ...any)

	mu       sync.Mutex
	configs  map[string]*Configuration // client → configuration sent
	latest   map[string]*Known
	areas    []Area
	inArea   map[string]map[string]bool // client → area name → inside
	requests int
	stats    map[string]int
	events   []map[string]any
	onEvent  func(client, area string, entered bool)
}

// Known is the latest location report of one client.
type Known struct {
	Lat, Lon   float64
	HasCoord   bool
	ECGI       string
	ReportType string
	TriggerIDs []string
	ReportID   string
	At         time.Time
	Areas      []string // names of the configured areas containing the fix
	Controller string   // controller of the first matching area (by priority)
	// Altitude and Floor are the fix's optional vertical component and
	// floor designation (PS-FEATURE-GAPS-2026-09-07 §1.3), nil when the
	// report carried neither — never a zero-valued Altitude.
	Altitude *Altitude
	Floor    *FloorDesignation
}

// Area is a named geographical area with the controller responsible
// for it (location-dependent addressing) and a priority for overlaps
// (lower wins).
type Area struct {
	Name       string
	Shape      GeographicalArea
	Controller string // MC service ID of the responsible controller, "" when none
	Priority   int
}

// NewServer builds a server for svc with the participating function PSI.
func NewServer(svc Service, psi string, out mcdata.Transport, onEvent func(client, area string, entered bool), log func(string, ...any)) (*Server, error) {
	if !svc.valid() || psi == "" || out == nil {
		return nil, errors.New("mclocation: server needs a service, the participating function PSI and a transport")
	}
	if log == nil {
		log = func(string, ...any) {}
	}
	if onEvent == nil {
		onEvent = func(string, string, bool) {}
	}
	return &Server{svc: svc, psi: psi, out: out, now: time.Now, log: log, configs: map[string]*Configuration{}, latest: map[string]*Known{}, inArea: map[string]map[string]bool{}, stats: map[string]int{}, onEvent: onEvent}, nil
}

// AddArea registers a named area.
func (s *Server) AddArea(a Area) error {
	if a.Name == "" {
		return errors.New("mclocation: area needs a name")
	}
	if err := a.Shape.validate(); err != nil {
		return fmt.Errorf("mclocation: area %s: %w", a.Name, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.areas {
		if x.Name == a.Name {
			return fmt.Errorf("mclocation: area %s already registered", a.Name)
		}
	}
	s.areas = append(s.areas, a)
	sort.SliceStable(s.areas, func(i, j int) bool { return s.areas[i].Priority < s.areas[j].Priority })
	return nil
}

// Configure is §13.2.2: send the configuration to a client (contact =
// host:port of its SIP endpoint) and store it. The message carries the
// ICSI Accept-Contact (item 2), the service's info body naming the
// target user (item 3), the location-info Configuration (item 4),
// P-Asserted-Identity = PSI (item 6) and P-Asserted-Service (item 7).
func (s *Server) Configure(clientID, contactURI, target string, cfg *Configuration) (int, string, error) {
	if clientID == "" || contactURI == "" || target == "" || cfg == nil {
		return 0, "", errors.New("mclocation: Configure needs the client ID, its contact URI and target, and a configuration")
	}
	body, err := (&Info{Configuration: cfg}).Marshal(s.svc)
	if err != nil {
		return 0, "", err
	}
	og := mcdata.Outgoing{Method: "MESSAGE", RequestURI: contactURI, From: s.psi, To: clientID, Target: target,
		Headers:     map[string][]string{"Accept-Contact": {AcceptContactICSI(s.svc)}, "P-Asserted-Identity": {"<" + s.psi + ">"}, "P-Asserted-Service": {s.svc.ICSI()}},
		ContentType: s.svc.MIME(), Body: body}
	code, warning, err := s.out.Send(og)
	s.mu.Lock()
	if err == nil && code < 300 {
		cp := *cfg
		s.configs[clientID] = &cp // item 10
		s.stats["configured"]++
	} else {
		s.stats["configure_failed"]++
	}
	s.mu.Unlock()
	if err != nil {
		return 0, "", err
	}
	s.log("location configuration to %s: %d %s", clientID, code, warning)
	return code, warning, nil
}

// RequestReport is §13.2.3.1: an explicit location request to a client.
func (s *Server) RequestReport(clientID, contactURI, target string) (requestID string, code int, warning string, err error) {
	if clientID == "" || contactURI == "" || target == "" {
		return "", 0, "", errors.New("mclocation: RequestReport needs the client ID, its contact URI and target")
	}
	s.mu.Lock()
	s.requests++
	requestID = strconv.Itoa(s.requests)
	s.mu.Unlock()
	body, err := (&Info{Request: &Request{RequestID: requestID}}).Marshal(s.svc)
	if err != nil {
		return "", 0, "", err
	}
	og := mcdata.Outgoing{Method: "MESSAGE", RequestURI: contactURI, From: s.psi, To: clientID, Target: target,
		Headers:     map[string][]string{"Accept-Contact": {AcceptContactICSI(s.svc)}, "P-Asserted-Identity": {"<" + s.psi + ">"}, "P-Asserted-Service": {s.svc.ICSI()}},
		ContentType: s.svc.MIME(), Body: body}
	code, warning, err = s.out.Send(og)
	s.mu.Lock()
	s.stats["requests_sent"]++
	s.mu.Unlock()
	return requestID, code, warning, err
}

// HandleMessage consumes a location report (§13.2.4.1). It returns the
// response and whether the message carried a location body.
func (s *Server) HandleMessage(req mcdata.Request) (mcdata.Response, bool) {
	svc, ok := IsLocationBody(req.ContentType)
	if !ok {
		return mcdata.Response{}, false
	}
	if svc != s.svc {
		return mcdata.Response{Code: 415, Reason: "Unsupported Media Type", Warning: fmt.Sprintf("location-info of %s, this server serves %s", svc, s.svc)}, true
	}
	info, err := Parse(s.svc, req.Body)
	if err != nil {
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, true
	}
	if info.Report == nil {
		return mcdata.Response{Code: 403, Reason: "Forbidden", Warning: "the participating function accepts location Reports from clients (TS 24.379 §13.2.4.1)"}, true
	}
	client := req.From
	if client == "" {
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: "report without an originating identity"}, true
	}
	k := &Known{ReportType: info.Report.ReportType, TriggerIDs: info.Report.TriggerID, ReportID: info.Report.ReportID, At: s.now()}
	if c := info.Report.CurrentLocation.CurrentCoordinate; c != nil {
		lat, lon, err := c.LatLon()
		if err != nil {
			return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, true
		}
		k.Lat, k.Lon, k.HasCoord = lat, lon, true
		alt, floor, err := c.Vertical()
		if err != nil {
			return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, true
		}
		k.Altitude, k.Floor = alt, floor
	}
	if e := info.Report.CurrentLocation.CurrentServingEcgi; e != nil {
		k.ECGI = e.ECGI
	}
	var events []func()
	s.mu.Lock()
	if k.HasCoord {
		was := s.inArea[client]
		if was == nil {
			was = map[string]bool{}
			s.inArea[client] = was
		}
		for _, a := range s.areas {
			in := a.Shape.ContainsAt(k.Lat, k.Lon, k.Altitude)
			if in {
				k.Areas = append(k.Areas, a.Name)
				if k.Controller == "" {
					k.Controller = a.Controller
				}
			}
			if in != was[a.Name] {
				name, entered := a.Name, in
				events = append(events, func() { s.onEvent(client, name, entered) })
				s.events = append(s.events, map[string]any{"client": client, "area": name, "entered": entered, "at": k.At.UTC().Format(time.RFC3339Nano)})
				if len(s.events) > 64 {
					s.events = s.events[len(s.events)-64:]
				}
			}
			was[a.Name] = in
		}
	}
	s.latest[client] = k
	s.stats["reports"]++
	s.mu.Unlock()
	s.log("location report from %s: triggers %v coord=%v ecgi=%q areas=%v controller=%q", client, k.TriggerIDs, k.HasCoord, k.ECGI, k.Areas, k.Controller)
	for _, f := range events {
		f()
	}
	return mcdata.Response{Code: 200, Reason: "OK"}, true
}

// Latest returns the latest known location of a client.
func (s *Server) Latest(clientID string) (Known, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.latest[clientID]
	if !ok {
		return Known{}, false
	}
	return *k, true
}

// ControllerFor is location-dependent addressing: the controller
// responsible for the area the client was last reported in. ok is
// false when the client is unknown, has no coordinate, or lies in no
// configured area with a controller.
func (s *Server) ControllerFor(clientID string) (string, bool) {
	k, ok := s.Latest(clientID)
	if !ok || k.Controller == "" {
		return "", false
	}
	return k.Controller, true
}

// ClientsIn lists the clients last reported inside an area.
func (s *Server) ClientsIn(area string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id, k := range s.latest {
		for _, a := range k.Areas {
			if a == area {
				out = append(out, id)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// Snapshot is the operator view.
func (s *Server) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	clients := map[string]any{}
	for id, k := range s.latest {
		e := map[string]any{"report_type": k.ReportType, "report_id": k.ReportID, "triggers": k.TriggerIDs, "ecgi": k.ECGI, "areas": k.Areas, "controller": k.Controller, "at": k.At.UTC().Format(time.RFC3339)}
		if k.HasCoord {
			e["lat"], e["lon"] = k.Lat, k.Lon
		}
		if a := k.Altitude; a != nil {
			e["altitude_m"] = a.MetresUp
			e["altitude_source"] = string(a.Source)
			e["altitude_reference"] = string(a.Reference)
			if a.ConfidencePct > 0 {
				e["altitude_confidence_pct"] = a.ConfidencePct
			}
		}
		if fl := k.Floor; fl != nil {
			e["building"] = fl.Building
			e["floor"] = fl.Floor
		}
		clients[id] = e
	}
	areas := make([]map[string]any, 0, len(s.areas))
	for _, a := range s.areas {
		areas = append(areas, map[string]any{"name": a.Name, "controller": a.Controller, "priority": a.Priority})
	}
	stats := map[string]int{}
	for k, v := range s.stats {
		stats[k] = v
	}
	configured := make([]string, 0, len(s.configs))
	for id := range s.configs {
		configured = append(configured, id)
	}
	sort.Strings(configured)
	return map[string]any{"service": string(s.svc), "psi": s.psi, "clients": clients, "areas": areas, "configured": configured, "stats": stats, "events": append([]map[string]any(nil), s.events...)}
}
