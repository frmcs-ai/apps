// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// location.go — MC location management in the server as the participating
// MCPTT function (3GPP TS 24.379 clause 13.2; TS 23.280 §10.9): it
// configures the MCPTT clients' location reporting
// (§13.2.2), requests reports on demand (§13.2.3.1), consumes their
// reports (§13.2.4.1) and keeps the latest train position. Named areas
// with their responsible controller give location-dependent addressing
// (FRS: reach the controller in charge of the train's current area) and
// the REC area scoping; the same areas are pushed to the clients as
// enter / exit triggers so a train reports the moment it crosses one.
// The procedures live in the shared mmt-mcx/mclocation; this file is
// the flags, the JSON area file, the SIP messenger and the operator
// surface. Off unless -" + cfg.Prefix + "-location-port is set.
package mcpttsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mclocation"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
)

// areaFile is the -" + cfg.Prefix + "-location-areas document: one entry per area,
// either a circle (TS 23.032 §5.7 full ellipsoid arc) or a polygon
// (§5.4, 3..15 corners as [lat, lon]).
type areaFile struct {
	Areas []struct {
		Name       string       `json:"name"`
		Controller string       `json:"controller"`
		Priority   int          `json:"priority"`
		Circle     *circleJSON  `json:"circle,omitempty"`
		Polygon    [][2]float64 `json:"polygon,omitempty"`
	} `json:"areas"`
}

type circleJSON struct {
	Lat, Lon float64
	RadiusM  uint `json:"radius_m"`
}

type locationServer struct {
	srv       *mclocation.Server
	msg       *mcxsip.Messenger
	clients   map[string]string // mcptt id → contact URI
	cfg       *mclocation.Configuration
	rt        *Runtime
	events    []string
	areaNames []string
}

var locRef *locationServer

func parseClients(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		eq := strings.Index(pair, "=")
		if eq <= 0 || eq == len(pair)-1 {
			return nil, fmt.Errorf("-"+cfg.Prefix+"-location-clients entry %q is not mcpttId=sip:user@ip:port", pair)
		}
		contact := strings.TrimSpace(pair[eq+1:])
		if _, err := mcdata.ContactHostPort(contact); err != nil {
			return nil, fmt.Errorf("-"+cfg.Prefix+"-location-clients %q: %w", pair, err)
		}
		out[strings.TrimSpace(pair[:eq])] = contact
	}
	return out, nil
}

func loadAreas(path string) ([]mclocation.Area, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f areaFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []mclocation.Area
	for _, a := range f.Areas {
		var shape mclocation.GeographicalArea
		switch {
		case a.Circle != nil && len(a.Polygon) > 0:
			return nil, fmt.Errorf("area %s carries both a circle and a polygon", a.Name)
		case a.Circle != nil:
			shape, err = mclocation.Circle(a.Circle.Lat, a.Circle.Lon, a.Circle.RadiusM)
		case len(a.Polygon) > 0:
			shape, err = mclocation.PolygonArea(a.Polygon)
		default:
			return nil, fmt.Errorf("area %s has no shape", a.Name)
		}
		if err != nil {
			return nil, fmt.Errorf("area %s: %w", a.Name, err)
		}
		out = append(out, mclocation.Area{Name: a.Name, Shape: shape, Controller: a.Controller, Priority: a.Priority})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s defines no areas", path)
	}
	return out, nil
}

// startLocation builds the server, its messenger and the configuration
// the clients get, then configures every provisioned client.
func startLocation(ctx context.Context, rt *Runtime) error {
	if cfg.Location.Port <= 0 {
		rt.Log.Printf("location management off (-" + cfg.Prefix + "-location-port 0): no MC location reporting, area addressing unavailable (GAP-PRO-005 open in this deployment)")
		return nil
	}
	if cfg.Location.AreasFile == "" || cfg.Location.MinInterval <= 0 || cfg.Location.Retry <= 0 {
		return errors.New("mcptt location: -" + cfg.Prefix + "-location-areas, -" + cfg.Prefix + "-location-min-interval and -" + cfg.Prefix + "-location-configure-retry are required")
	}
	clients, err := parseClients(cfg.Location.Clients)
	if err != nil {
		return err
	}
	areas, err := loadAreas(cfg.Location.AreasFile)
	if err != nil {
		return err
	}
	ls := &locationServer{clients: clients, rt: rt}
	handle := func(req mcdata.Request) (mcdata.Response, bool) {
		if req.Method != "MESSAGE" {
			return mcdata.Response{Code: 405, Reason: "Method Not Allowed"}, true
		}
		return ls.srv.HandleMessage(req)
	}
	msg, err := mcxsip.StartMessenger(ctx, mcxsip.MessengerOptions{ListenHost: cfg.SIPHost, LocalIP: cfg.LocalIP, Port: cfg.Location.Port, Handle: handle, Log: rt.Log.Printf})
	if err != nil {
		return err
	}
	ls.msg = msg
	srv, err := mclocation.NewServer(mclocation.ServiceMCPTT, cfg.ServiceURI, msg, func(client, area string, entered bool) {
		verb := "left"
		if entered {
			verb = "entered"
		}
		rt.Log.Printf("location: %s %s area %s", client, verb, area)
		ls.events = append(ls.events, fmt.Sprintf("%s %s %s", client, verb, area))
		if len(ls.events) > 64 {
			ls.events = ls.events[len(ls.events)-64:]
		}
	}, rt.Log.Printf)
	if err != nil {
		return err
	}
	for _, a := range areas {
		if err := srv.AddArea(a); err != nil {
			return err
		}
		ls.areaNames = append(ls.areaNames, a.Name)
	}
	ls.srv = srv
	ls.cfg = buildConfiguration(areas)
	locRef = ls
	rt.Log.Printf("location management on %s:%d as %s: %d areas, %d provisioned clients", cfg.LocalIP, cfg.Location.Port, cfg.ServiceURI, len(areas), len(clients))
	for id, contact := range clients {
		go ls.configureLoop(ctx, id, contact)
	}
	return nil
}

// buildConfiguration is the §13.2.2 item 4 configuration: the
// requested location elements with the operator's minimum interval, the
// flag-selected triggers and one enter + one exit trigger per area
// (Annex F.3.3 item 3i), TriggerIds derived from the area names (item 5).
func buildConfiguration(areas []mclocation.Area) *mclocation.Configuration {
	lc := &mclocation.Configuration{ConfigScope: mclocation.ScopeFull,
		NonEmergencyLocationInformation: &mclocation.RequestedLocation{ServingEcgi: &struct{}{}, GeographicalCoordinate: &struct{}{}, MinimumIntervalLength: cfg.Location.MinInterval},
		EmergencyLocationInformation:    &mclocation.RequestedLocation{ServingEcgi: &struct{}{}, GeographicalCoordinate: &struct{}{}, MinimumIntervalLength: cfg.Location.MinInterval}}
	t := &lc.TriggeringCriteria
	t.SignallingEvent = &mclocation.SignallingEvent{LocationConfigurationReceived: &mclocation.Triggered{TriggerID: "config-received"}}
	if cfg.Location.Periodic > 0 {
		t.PeriodicReport = &mclocation.TriggeredInt{TriggerID: "periodic", Value: cfg.Location.Periodic}
	}
	if cfg.Location.Distance > 0 {
		t.TravelledDistance = &mclocation.TriggeredInt{TriggerID: "distance", Value: cfg.Location.Distance}
	}
	if cfg.Location.CellChange {
		t.CellChange = &mclocation.CellChange{AnyCellChange: &mclocation.Triggered{TriggerID: "cell-change"}}
	}
	g := &mclocation.GeographicalAreaChange{}
	for _, a := range areas {
		g.EnterSpecificAreaType = append(g.EnterSpecificAreaType, mclocation.SpecificArea{TriggerID: "enter:" + a.Name, GeographicalArea: a.Shape})
		g.ExitSpecificAreaType = append(g.ExitSpecificAreaType, mclocation.SpecificArea{TriggerID: "exit:" + a.Name, GeographicalArea: a.Shape})
	}
	t.GeographicalAreaChange = g
	return lc
}

// configureLoop keeps trying to configure a provisioned client until
// it answers 2xx (it may start after the server).
func (ls *locationServer) configureLoop(ctx context.Context, id, contact string) {
	for {
		target, _ := mcdata.ContactHostPort(contact)
		code, warning, err := ls.srv.Configure(id, contact, target, ls.cfg)
		if err == nil && code < 300 {
			return
		}
		if err != nil {
			ls.rt.Log.Printf("location: configuring %s: %v (retry in %s)", id, err, cfg.Location.Retry)
		} else {
			ls.rt.Log.Printf("location: configuring %s refused %d %s (retry in %s)", id, code, warning, cfg.Location.Retry)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(cfg.Location.Retry):
		}
	}
}

// handler serves /location/: status, re-configure, request, controller.
func (ls *locationServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/location/status", func(w http.ResponseWriter, _ *http.Request) { writeLocJSON(w, 200, ls.snapshot()) })
	mux.HandleFunc("/location/configure", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Client string `json:"client"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&in) != nil || in.Client == "" {
			writeLocJSON(w, 400, map[string]any{"error": "POST {client}"})
			return
		}
		contact, ok := ls.clients[in.Client]
		if !ok {
			writeLocJSON(w, 404, map[string]any{"error": "client not provisioned (-" + cfg.Prefix + "-location-clients)"})
			return
		}
		target, _ := mcdata.ContactHostPort(contact)
		code, warning, err := ls.srv.Configure(in.Client, contact, target, ls.cfg)
		if err != nil {
			writeLocJSON(w, 502, map[string]any{"error": err.Error()})
			return
		}
		writeLocJSON(w, 200, map[string]any{"code": code, "warning": warning})
	})
	mux.HandleFunc("/location/request", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Client string `json:"client"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&in) != nil || in.Client == "" {
			writeLocJSON(w, 400, map[string]any{"error": "POST {client}"})
			return
		}
		contact, ok := ls.clients[in.Client]
		if !ok {
			writeLocJSON(w, 404, map[string]any{"error": "client not provisioned (-" + cfg.Prefix + "-location-clients)"})
			return
		}
		target, _ := mcdata.ContactHostPort(contact)
		rid, code, warning, err := ls.srv.RequestReport(in.Client, contact, target)
		if err != nil {
			writeLocJSON(w, 502, map[string]any{"error": err.Error()})
			return
		}
		writeLocJSON(w, 200, map[string]any{"request_id": rid, "code": code, "warning": warning})
	})
	mux.HandleFunc("/location/in", func(w http.ResponseWriter, r *http.Request) {
		area := r.URL.Query().Get("area")
		writeLocJSON(w, 200, map[string]any{"area": area, "clients": ls.srv.ClientsIn(area)})
	})
	mux.HandleFunc("/location/controller", func(w http.ResponseWriter, r *http.Request) {
		client := r.URL.Query().Get("client")
		ctrl, ok := ls.srv.ControllerFor(client)
		if !ok {
			writeLocJSON(w, 404, map[string]any{"error": "no controller: client unknown, without coordinate, or outside every configured area"})
			return
		}
		k, _ := ls.srv.Latest(client)
		writeLocJSON(w, 200, map[string]any{"client": client, "controller": ctrl, "areas": k.Areas})
	})
	return mux
}

func (ls *locationServer) snapshot() map[string]any {
	out := ls.srv.Snapshot()
	out["provisioned_clients"] = ls.clients
	out["area_events"] = append([]string(nil), ls.events...)
	return out
}

func writeLocJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
