// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// cap.go — CAP 1.2 alert ingest (GAP-INT-003): national disaster and
// weather alerts (NDMA / SACHET cell broadcast feeds, IMD warnings)
// arrive as OASIS CAP 1.2 documents; an alert whose <area> touches a
// corridor section becomes a critical advisory (FRS §11.15) to the
// trains of that section, through the same dispatch as /advisory.
//
// Deployment is explicit: -adv-cap-corridor names the corridor
// sections (polylines with their TS_APP targets) and -adv-cap-senders
// the accepted <sender> identities. Without both, POST /cap answers
// 503 "not deployed". Consumer conformance (CAP 4.4) is the codec's:
// a non-conformant document is refused 400 with the violation named.
//
// What is dispatched (and why not):
//   - status Actual, msgType Alert / Update, scope Public: dispatched to
//     every section any info/area touches; an Update supersedes the
//     referenced alert's record.
//   - msgType Cancel: an "ALL CLEAR" critical advisory to the sections
//     of the referenced alerts (3.2.1 <references>).
//   - status Exercise / System / Test / Draft, scope Restricted /
//     Private, msgType Ack / Error: recorded, not dispatched, with the
//     reason on the record and on /cap/alerts.
//   - an expired alert (every <info> <expires> in the past): recorded,
//     not dispatched.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-app-commons/cap"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	capCorridorFile = flag.String("adv-cap-corridor", "", "JSON corridor file: {\"sections\":[{\"id\":\"S12\",\"name\":\"...\",\"polyline\":[[lat,lon],...],\"targets\":[\"<TS_APP RemoteId>\",...]}],\"sample_km\":0.5}. Empty = CAP ingest NOT deployed.")
	capSenders      = flag.String("adv-cap-senders", "", "Comma-separated accepted CAP <sender> identities (3.2.1), e.g. sachet.ndma.gov.in,imd.gov.in. Empty = CAP ingest NOT deployed.")
	capMaxKept      = flag.Int("adv-cap-max-alerts", 500, "CAP alert records retained for /cap/alerts")
)

// corridor is the -adv-cap-corridor document.
type corridor struct {
	Sections []section `json:"sections"`
	SampleKm float64   `json:"sample_km"` // polyline sampling step for the intersection test; required (>0)
}

type section struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Polyline [][2]float64     `json:"polyline"` // [lat, lon] vertices along the track
	Targets  []tsapp.RemoteId `json:"targets"`  // TS_APP RemoteIds (functional aliases) of the trains on the section
	line     cap.Polyline
}

func loadCorridor(path string) (*corridor, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cap corridor: %w", err)
	}
	var c corridor
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("cap corridor %s: %w", path, err)
	}
	if len(c.Sections) == 0 {
		return nil, fmt.Errorf("cap corridor %s: no sections", path)
	}
	if c.SampleKm <= 0 {
		return nil, fmt.Errorf("cap corridor %s: sample_km must be > 0 (the polyline sampling step of the area test)", path)
	}
	seen := map[string]bool{}
	for i := range c.Sections {
		s := &c.Sections[i]
		if s.ID == "" || seen[s.ID] {
			return nil, fmt.Errorf("cap corridor %s: section %d has a missing or duplicate id", path, i)
		}
		seen[s.ID] = true
		if len(s.Polyline) < 2 {
			return nil, fmt.Errorf("cap corridor %s: section %s needs at least 2 polyline vertices", path, s.ID)
		}
		if len(s.Targets) == 0 {
			return nil, fmt.Errorf("cap corridor %s: section %s has no targets", path, s.ID)
		}
		for _, v := range s.Polyline {
			s.line = append(s.line, cap.Point{Lat: v[0], Lon: v[1]})
		}
	}
	return &c, nil
}

// capRecord is one ingested alert on /cap/alerts.
type capRecord struct {
	Identifier string    `json:"identifier"`
	Sender     string    `json:"sender"`
	Sent       string    `json:"sent"`
	Ref        string    `json:"ref"`
	Status     string    `json:"status"`
	MsgType    string    `json:"msgType"`
	Scope      string    `json:"scope"`
	Event      string    `json:"event,omitempty"`
	Severity   string    `json:"severity,omitempty"`
	Urgency    string    `json:"urgency,omitempty"`
	Headline   string    `json:"headline,omitempty"`
	Sections   []string  `json:"sections"`   // corridor sections touched
	Dispatched bool      `json:"dispatched"` // an advisory went out
	Reason     string    `json:"reason,omitempty"`
	Results    []result  `json:"results,omitempty"`
	ReceivedAt time.Time `json:"received_at"`
	Superseded string    `json:"superseded_by,omitempty"`
}

type capIngest struct {
	corridor *corridor
	senders  map[string]bool
	rt       *frmcsapp.Runtime
	localIP  tsapp.IpAddress
	em       *mcxsip.Emitter

	mu      sync.Mutex
	records map[string]*capRecord // by Ref
	order   []string
	stats   map[string]int
}

// newCAPIngest returns (nil, nil) when CAP ingest is not deployed.
func newCAPIngest(rt *frmcsapp.Runtime, localIP tsapp.IpAddress, em *mcxsip.Emitter) (*capIngest, error) {
	if *capCorridorFile == "" && *capSenders == "" {
		rt.Log.Printf("CAP 1.2 ingest NOT deployed (-adv-cap-corridor / -adv-cap-senders empty): POST /cap answers 503")
		return nil, nil
	}
	if *capCorridorFile == "" || *capSenders == "" {
		return nil, errors.New("cap ingest: -adv-cap-corridor and -adv-cap-senders are both required to deploy it")
	}
	c, err := loadCorridor(*capCorridorFile)
	if err != nil {
		return nil, err
	}
	senders := map[string]bool{}
	for _, s := range strings.Split(*capSenders, ",") {
		if s = strings.TrimSpace(s); s != "" {
			senders[s] = true
		}
	}
	if len(senders) == 0 {
		return nil, errors.New("cap ingest: -adv-cap-senders names no sender")
	}
	rt.Log.Printf("CAP 1.2 ingest deployed: %d corridor sections, %d accepted senders", len(c.Sections), len(senders))
	return &capIngest{corridor: c, senders: senders, rt: rt, localIP: localIP, em: em, records: map[string]*capRecord{}, stats: map[string]int{}}, nil
}

// sectionsTouched lists the corridor sections any area of any info
// intersects (CAP 3.2.4: an alert's area is the union of its polygons
// and circles; an info without an area applies nowhere on the corridor
// and is reported as such).
func (ci *capIngest) sectionsTouched(a *cap.Alert) ([]string, error) {
	hit := map[string]bool{}
	for i := range a.Info {
		for j := range a.Info[i].Area {
			shapes, err := a.Info[i].Area[j].Shapes()
			if err != nil {
				return nil, err
			}
			for _, sh := range shapes {
				for _, s := range ci.corridor.Sections {
					if !hit[s.ID] && s.line.Intersects(sh, ci.corridor.SampleKm) {
						hit[s.ID] = true
					}
				}
			}
		}
	}
	out := make([]string, 0, len(hit))
	for id := range hit {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func (ci *capIngest) targets(sections []string) []tsapp.RemoteId {
	seen := map[tsapp.RemoteId]bool{}
	var out []tsapp.RemoteId
	for _, id := range sections {
		for _, s := range ci.corridor.Sections {
			if s.ID == id {
				for _, t := range s.Targets {
					if !seen[t] {
						seen[t] = true
						out = append(out, t)
					}
				}
			}
		}
	}
	return out
}

// text renders the advisory text of an alert: headline, description
// and instruction of its first info, prefixed with event / severity.
func advisoryText(a *cap.Alert) string {
	if len(a.Info) == 0 {
		return a.Identifier
	}
	i := a.Info[0]
	parts := []string{fmt.Sprintf("%s %s (%s, %s)", strings.ToUpper(i.Severity), strings.ToUpper(i.Event), i.Urgency, i.Certainty)}
	for _, s := range []string{i.Headline, i.Description, i.Instruction} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	if i.Expires != "" {
		parts = append(parts, "Until "+i.Expires)
	}
	return strings.Join(parts, ". ")
}

// Handle is POST /cap.
func (ci *capIngest) Handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	a, err := cap.Parse(body)
	if err != nil {
		ci.count("refused")
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !ci.senders[a.Sender] {
		ci.count("refused_sender")
		http.Error(w, fmt.Sprintf("cap: sender %q is not an accepted sender (-adv-cap-senders)", a.Sender), http.StatusForbidden)
		return
	}
	rec := &capRecord{Identifier: a.Identifier, Sender: a.Sender, Sent: a.Sent, Ref: a.Ref(), Status: a.Status, MsgType: a.MsgType, Scope: a.Scope, ReceivedAt: time.Now().UTC(), Sections: []string{}}
	if len(a.Info) > 0 {
		rec.Event, rec.Severity, rec.Urgency, rec.Headline = a.Info[0].Event, a.Info[0].Severity, a.Info[0].Urgency, a.Info[0].Headline
	}
	sections, err := ci.sectionsTouched(a)
	if err != nil {
		ci.count("refused")
		http.Error(w, "cap: "+err.Error(), http.StatusBadRequest)
		return
	}
	rec.Sections = sections
	var text string
	var targets []tsapp.RemoteId
	switch {
	case a.Status != "Actual":
		rec.Reason = "status " + a.Status + " is not Actual (3.2.1): recorded, not dispatched"
	case a.Scope != "Public":
		rec.Reason = "scope " + a.Scope + " is not Public (3.2.1): recorded, not dispatched"
	case a.MsgType == "Ack" || a.MsgType == "Error":
		rec.Reason = "msgType " + a.MsgType + " carries no alert content: recorded, not dispatched"
	case a.MsgType == "Cancel":
		refs, _ := cap.ParseReferences(a.References)
		secs := map[string]bool{}
		for _, s := range sections { // the Cancel's own area, if any
			secs[s] = true
		}
		rec.Sections = nil
		ci.mu.Lock()
		for _, ref := range refs {
			if prev := ci.records[ref.Sender+","+ref.Identifier+","+ref.Sent]; prev != nil {
				prev.Superseded = rec.Identifier
				for _, s := range prev.Sections {
					secs[s] = true
				}
			}
		}
		ci.mu.Unlock()
		for s := range secs {
			rec.Sections = append(rec.Sections, s)
		}
		sort.Strings(rec.Sections)
		if len(rec.Sections) == 0 {
			rec.Reason = "Cancel references no alert this corridor dispatched: recorded, not dispatched"
			break
		}
		text = "ALL CLEAR: alert " + strings.Join(refIDs(refs), ", ") + " cancelled by " + a.Sender
		if a.Note != "" {
			text += ". " + a.Note
		}
		targets = ci.targets(rec.Sections)
	case a.Expired(time.Now()):
		rec.Reason = "every <info> has expired (3.2.2 <expires>): recorded, not dispatched"
	case len(sections) == 0:
		rec.Reason = "no <area> touches a corridor section: recorded, not dispatched"
	default:
		if a.MsgType == "Update" {
			refs, _ := cap.ParseReferences(a.References)
			ci.mu.Lock()
			for _, ref := range refs {
				if prev := ci.records[ref.Sender+","+ref.Identifier+","+ref.Sent]; prev != nil {
					prev.Superseded = rec.Identifier
				}
			}
			ci.mu.Unlock()
		}
		text = advisoryText(a)
		targets = ci.targets(sections)
	}
	if text != "" && len(targets) > 0 {
		adv := advisory{Kind: "critical", Text: text, Targets: targets}
		ci.rt.Log.Printf("CAP %s %s/%s from %s → %d section(s) %v, %d target(s)", a.MsgType, a.Identifier, rec.Event, a.Sender, len(rec.Sections), rec.Sections, len(targets))
		rec.Results = dispatch(context.Background(), ci.rt, ci.localIP, tsapp.CommunicationCategory(*criticalCat), adv, ci.em)
		rec.Dispatched = true
		ci.count("dispatched")
	} else {
		ci.rt.Log.Printf("CAP %s %s from %s not dispatched: %s", a.MsgType, a.Identifier, a.Sender, rec.Reason)
		ci.count("recorded_only")
	}
	ci.mu.Lock()
	ci.records[rec.Ref] = rec
	ci.order = append(ci.order, rec.Ref)
	if len(ci.order) > *capMaxKept {
		delete(ci.records, ci.order[0])
		ci.order = ci.order[1:]
	}
	ci.stats["alerts"]++
	ci.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rec)
}

func refIDs(refs []cap.Reference) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Identifier
	}
	return out
}

// Alerts is GET /cap/alerts.
func (ci *capIngest) Alerts(w http.ResponseWriter, _ *http.Request) {
	ci.mu.Lock()
	out := make([]capRecord, 0, len(ci.order))
	for i := len(ci.order) - 1; i >= 0; i-- {
		if r := ci.records[ci.order[i]]; r != nil {
			out = append(out, *r)
		}
	}
	ci.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (ci *capIngest) count(k string) {
	ci.mu.Lock()
	ci.stats[k]++
	ci.mu.Unlock()
}

// Snapshot is the /status view.
func (ci *capIngest) Snapshot() map[string]any {
	if ci == nil {
		return map[string]any{"deployed": false}
	}
	ci.mu.Lock()
	defer ci.mu.Unlock()
	senders := make([]string, 0, len(ci.senders))
	for s := range ci.senders {
		senders = append(senders, s)
	}
	sort.Strings(senders)
	out := map[string]any{"deployed": true, "sections": len(ci.corridor.Sections), "senders": senders, "retained": len(ci.order)}
	for k, v := range ci.stats {
		out[k] = v
	}
	return out
}
