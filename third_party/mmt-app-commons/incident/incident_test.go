// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package incident

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/makemytechnology/mmt-app-commons/rules"
)

type fakeAdapter struct{}

func (fakeAdapter) Name() string { return "tms" }
func (fakeAdapter) Parse(body []byte) (Incident, bool, error) {
	var r struct {
		ID, Kind, Sev, Text, Section string
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return Incident{}, false, err
	}
	return Incident{SourceRef: r.ID, Kind: r.Kind, Severity: r.Sev, Text: r.Text, Location: Location{Section: r.Section}}, false, nil
}

type fakeFanout struct {
	calls []string
	fail  bool
}

func (f *fakeFanout) Post(_ context.Context, service, endpoint string, body map[string]any) (json.RawMessage, error) {
	f.calls = append(f.calls, service+endpoint+":"+body["text"].(string))
	if f.fail {
		return nil, errors.New("downstream 503")
	}
	return json.RawMessage(`{"ok":true}`), nil
}

const ruleSet = `{"rules":[{"name":"derail","source":{"topic":"tms/derailment/+section"},
 "action":{"service":"advisory-messaging","endpoint":"/advisory","body":{"kind":"critical","text":"{{.text}} [{{.match.section}}]","targets":["fa:{{.match.section}}"]}}}]}`

func TestBridge(t *testing.T) {
	rs, err := rules.Parse([]byte(ruleSet), map[string]string{"advisory-messaging": "x"})
	if err != nil {
		t.Fatal(err)
	}
	fo := &fakeFanout{}
	b, err := New(Config{Rules: rs, Fanout: fo, Adapters: []Adapter{fakeAdapter{}}, Now: func() time.Time { return time.Unix(1000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	in, err := b.Ingest(context.Background(), "tms", []byte(`{"ID":"T1","Kind":"derailment","Sev":"critical","Text":"Wagon off rails","Section":"S12"}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.ID != "tms-T1" || in.State != "open" || len(in.Dispatches) != 1 || in.Dispatches[0].Error != "" {
		t.Fatalf("%+v", in)
	}
	if fo.calls[0] != "advisory-messaging/advisory:Wagon off rails [S12]" {
		t.Fatal(fo.calls)
	}
	// An update keeps the trail; an unmatched kind is counted, not dropped silently.
	in, _ = b.Ingest(context.Background(), "tms", []byte(`{"ID":"T1","Kind":"fire","Sev":"high","Text":"Now a fire","Section":"S12"}`))
	if in.State != "updated" || len(in.Dispatches) != 1 {
		t.Fatalf("%+v", in)
	}
	s := b.Snapshot()
	if s["incidents"] != 1 || s["updates"] != 1 || s["unmatched"] != 1 || s["dispatched"] != 1 {
		t.Fatalf("%v", s)
	}
	if _, err := b.Ingest(context.Background(), "tms", []byte(`{"ID":"T2","Kind":"x","Sev":"urgent","Text":"t"}`)); err == nil || !strings.Contains(err.Error(), "severity") {
		t.Fatalf("bad severity must be refused: %v", err)
	}
	if _, err := b.Ingest(context.Background(), "cad", nil); err == nil {
		t.Fatal("unknown adapter must be refused")
	}
	fo.fail = true
	in, err = b.Ingest(context.Background(), "tms", []byte(`{"ID":"T3","Kind":"derailment","Sev":"critical","Text":"x","Section":"S1"}`))
	if err != nil || in.Dispatches[0].Error == "" {
		t.Fatalf("dispatch failure must be recorded on the incident: %v %+v", err, in)
	}
	if err := b.Close("tms-T3", "occ-1"); err != nil || len(b.List()) != 2 {
		t.Fatal(err, b.List())
	}
	if got, _ := b.Get("tms-T3"); got.State != "closed" || got.Refs["closed_by"] != "occ-1" {
		t.Fatalf("%+v", got)
	}
	if _, err := New(Config{Rules: &rules.Set{}, Fanout: fo}); err == nil {
		t.Fatal("a bridge without rules must be refused")
	}
}
