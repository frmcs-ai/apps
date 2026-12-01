// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// adapters.go — the railway incident sources (GAP-INT-004): the
// traffic-management system's operational incident record and the
// passenger helpline (Rail Madad / 139) complaint record, each turned
// into the normalised incident of mmt-app-commons/incident. The
// contracts below are this bridge's intake contracts: the source
// system (or its integration layer) POSTs them; anything outside the
// contract is refused with the field named. Severity scales are mapped
// explicitly — an unknown value is an error, never a default.
package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-app-commons/incident"
)

// tmsAdapter ingests POST /tms/incident.
//
//	{"incident_id": "TMS-2026-0917", "type": "derailment", "severity": "S1",
//	 "description": "...", "state": "open|updated|closed",
//	 "location": {"chainage_m": 22500, "section": "S12", "station": "", "lat": 0, "lon": 0},
//	 "train": "12951", "controller": "occ-north", "reported_at": "2026-09-03T10:00:00Z"}
//
// severity: the TMS S1..S4 scale (S1 = highest) → critical/high/medium/low.
type tmsAdapter struct{}

func (tmsAdapter) Name() string { return "tms" }

type tmsIncident struct {
	IncidentID  string `json:"incident_id"`
	Type        string `json:"type"`
	Severity    string `json:"severity"`
	Description string `json:"description"`
	State       string `json:"state"`
	Location    struct {
		ChainageM float64 `json:"chainage_m"`
		Section   string  `json:"section"`
		Station   string  `json:"station"`
		Lat       float64 `json:"lat"`
		Lon       float64 `json:"lon"`
	} `json:"location"`
	Train      string `json:"train"`
	Controller string `json:"controller"`
	ReportedAt string `json:"reported_at"`
}

var tmsSeverity = map[string]string{"S1": "critical", "S2": "high", "S3": "medium", "S4": "low"}

func (tmsAdapter) Parse(body []byte) (incident.Incident, bool, error) {
	var r tmsIncident
	if err := json.Unmarshal(body, &r); err != nil {
		return incident.Incident{}, false, fmt.Errorf("tms record: %w", err)
	}
	if r.IncidentID == "" || r.Type == "" || r.Description == "" {
		return incident.Incident{}, false, fmt.Errorf("tms record: incident_id, type and description are required")
	}
	sev, ok := tmsSeverity[strings.ToUpper(r.Severity)]
	if !ok {
		return incident.Incident{}, false, fmt.Errorf("tms record: severity %q is not S1..S4", r.Severity)
	}
	if r.Location.Section == "" && r.Location.Station == "" && r.Location.ChainageM == 0 && r.Location.Lat == 0 {
		return incident.Incident{}, false, fmt.Errorf("tms record: location needs a section, station, chainage_m or lat/lon")
	}
	var at time.Time
	if r.ReportedAt != "" {
		t, err := time.Parse(time.RFC3339, r.ReportedAt)
		if err != nil {
			return incident.Incident{}, false, fmt.Errorf("tms record: reported_at %q is not RFC 3339", r.ReportedAt)
		}
		at = t
	}
	state := ""
	switch r.State {
	case "", "open":
	case "updated":
		state = "updated"
	case "closed":
		state = "closed"
	default:
		return incident.Incident{}, false, fmt.Errorf("tms record: state %q is not open|updated|closed", r.State)
	}
	refs := map[string]string{}
	if r.Train != "" {
		refs["train"] = r.Train
	}
	if r.Controller != "" {
		refs["controller"] = r.Controller
	}
	attrs := map[string]any{"tms_severity": strings.ToUpper(r.Severity), "type": r.Type}
	return incident.Incident{
		SourceRef: r.IncidentID, Kind: strings.ToLower(r.Type), Severity: sev, Text: r.Description, State: state,
		Location: incident.Location{ChainageM: r.Location.ChainageM, Section: r.Location.Section, Station: r.Location.Station, Lat: r.Location.Lat, Lon: r.Location.Lon},
		Refs:     refs, Attributes: attrs, ReportedAt: at,
	}, r.State == "updated" || r.State == "closed", nil
}

// railMadadAdapter ingests POST /railmadad/complaint — the passenger
// helpline record (139 / Rail Madad).
//
//	{"complaint_id": "RM-4471", "category": "Medical Assistance",
//	 "sub_category": "Passenger unconscious", "urgency": "emergency|urgent|normal",
//	 "description": "...", "pnr": "...", "train_no": "12951", "coach": "B3",
//	 "station": "NDLS", "reported_at": "2026-09-03T10:00:00Z", "status": "open|closed"}
//
// urgency: emergency → critical, urgent → high, normal → medium.
// category → kind (lower-case, hyphenated).
type railMadadAdapter struct{}

func (railMadadAdapter) Name() string { return "railmadad" }

type railMadadComplaint struct {
	ComplaintID string `json:"complaint_id"`
	Category    string `json:"category"`
	SubCategory string `json:"sub_category"`
	Urgency     string `json:"urgency"`
	Description string `json:"description"`
	PNR         string `json:"pnr"`
	TrainNo     string `json:"train_no"`
	Coach       string `json:"coach"`
	Station     string `json:"station"`
	ReportedAt  string `json:"reported_at"`
	Status      string `json:"status"`
}

var railMadadSeverity = map[string]string{"emergency": "critical", "urgent": "high", "normal": "medium"}

func (railMadadAdapter) Parse(body []byte) (incident.Incident, bool, error) {
	var r railMadadComplaint
	if err := json.Unmarshal(body, &r); err != nil {
		return incident.Incident{}, false, fmt.Errorf("railmadad record: %w", err)
	}
	if r.ComplaintID == "" || r.Category == "" || r.Description == "" {
		return incident.Incident{}, false, fmt.Errorf("railmadad record: complaint_id, category and description are required")
	}
	sev, ok := railMadadSeverity[strings.ToLower(r.Urgency)]
	if !ok {
		return incident.Incident{}, false, fmt.Errorf("railmadad record: urgency %q is not emergency|urgent|normal", r.Urgency)
	}
	if r.TrainNo == "" && r.Station == "" {
		return incident.Incident{}, false, fmt.Errorf("railmadad record: train_no or station is required to place the complaint")
	}
	var at time.Time
	if r.ReportedAt != "" {
		t, err := time.Parse(time.RFC3339, r.ReportedAt)
		if err != nil {
			return incident.Incident{}, false, fmt.Errorf("railmadad record: reported_at %q is not RFC 3339", r.ReportedAt)
		}
		at = t
	}
	state := ""
	switch r.Status {
	case "", "open":
	case "closed":
		state = "closed"
	default:
		return incident.Incident{}, false, fmt.Errorf("railmadad record: status %q is not open|closed", r.Status)
	}
	kind := strings.ToLower(strings.Join(strings.Fields(r.Category), "-"))
	refs := map[string]string{}
	for k, v := range map[string]string{"train": r.TrainNo, "coach": r.Coach, "pnr": r.PNR} {
		if v != "" {
			refs[k] = v
		}
	}
	text := r.Description
	if r.SubCategory != "" {
		text = r.SubCategory + ": " + text
	}
	return incident.Incident{
		SourceRef: r.ComplaintID, Kind: kind, Severity: sev, Text: text, State: state,
		Location: incident.Location{Station: r.Station},
		Refs:     refs, Attributes: map[string]any{"category": r.Category, "sub_category": r.SubCategory, "urgency": strings.ToLower(r.Urgency)}, ReportedAt: at,
	}, r.Status == "closed", nil
}
