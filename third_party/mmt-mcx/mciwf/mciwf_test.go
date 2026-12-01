// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mciwf

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcptt"
)

const mapping = `{"system":"loopback","iwf_id":"sip:iwf@mc.example",
 "users":[{"lmr_id":"issi:1234567","mcptt_id":"sip:lmr-1234567@mc.example","functional_alias":"sip:patrol-7@mc.example"},{"lmr_id":"issi:7654321","mcptt_id":"sip:lmr-7654321@mc.example"}],
 "groups":[{"lmr_id":"gssi:100","mc_group_id":"sip:tg-north@mc.example","homed_in":"mc"},{"lmr_id":"gssi:200","mc_group_id":"sip:tg-lmr-south@mc.example","homed_in":"lmr"}]}`

func loadMap(t *testing.T) *Map {
	dir := t.TempDir()
	p := filepath.Join(dir, "map.json")
	_ = os.WriteFile(p, []byte(mapping), 0o644)
	m, err := LoadMap(p)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMapAndComposition(t *testing.T) {
	m := loadMap(t)
	if u, err := m.UserByLMR("issi:1234567"); err != nil || u.MCDataID != u.MCPTTID {
		t.Fatal(err, u)
	}
	if _, err := m.UserByLMR("issi:0"); err == nil {
		t.Fatal("unmapped LMR user must be refused (8.1)")
	}
	if got := m.HomedIDs(); len(got) != 2 || got[0] != "sip:lmr-1234567@mc.example" {
		t.Fatal(got)
	}
	inv, err := GroupCallInvite(m, "sip:mcptt-controlling@mc.example", "issi:1234567", "gssi:100", "emergency", []byte("v=0\r\n"), 1800)
	if err != nil {
		t.Fatal(err)
	}
	if inv.RequestURI != "sip:mcptt-controlling@mc.example" || inv.Headers["P-Asserted-Identity"][0] != "<sip:iwf@mc.example>" || inv.Headers["Session-Expires"][0] != "1800" || inv.Headers["Supported"][0] != "timer" {
		t.Fatalf("%+v", inv.Headers)
	}
	parts, err := mcptt.SplitBodies(inv.ContentType, inv.Body)
	if err != nil || len(parts) != 2 {
		t.Fatal(err, len(parts))
	}
	raw, _ := mcptt.FindPart(parts, mcptt.MIMEInfo)
	info, err := mcptt.Parse(raw)
	if err != nil || info.SessionType != mcptt.SessionPrearranged || info.RequestURI != "sip:tg-north@mc.example" || info.CallingUserID != "sip:lmr-1234567@mc.example" || info.EmergencyInd == nil || !*info.EmergencyInd {
		t.Fatalf("%+v %v", info, err)
	}
	if _, err := GroupCallInvite(m, "", "issi:1234567", "gssi:100", "", nil, 0); err == nil {
		t.Fatal("controlling PSI is required (10.1.3.1.1)")
	}
	if _, err := GroupCallInvite(m, "sip:c@mc", "issi:1234567", "gssi:999", "", nil, 0); err == nil {
		t.Fatal("unmapped group must be refused")
	}
	pc, err := PrivateCallInvite(m, "sip:mcptt-participating@mc.example", "issi:7654321", "sip:dispatcher@mc.example", "Auto", []byte("v=0\r\n"), 1800)
	if err != nil || pc.Headers["Answer-Mode"][0] != "Auto" {
		t.Fatal(err)
	}
	parts, _ = mcptt.SplitBodies(pc.ContentType, pc.Body)
	rl, _ := mcptt.FindPart(parts, mcptt.MIMEResourceLists)
	uris, _ := mcptt.ParseResourceList(rl)
	if len(uris) != 1 || uris[0] != "sip:dispatcher@mc.example" {
		t.Fatal(uris)
	}
	if _, err := PrivateCallInvite(m, "sip:p@mc", "issi:7654321", "sip:d@mc", "Later", nil, 0); err == nil {
		t.Fatal("answer mode must be Auto or Manual")
	}
	em, err := EmergencyAlertMessage(m, "sip:mcptt-controlling@mc.example", "issi:1234567", "gssi:100", false)
	if err != nil || em.ContentType != mcptt.MIMEInfo || !strings.Contains(string(em.Body), "<alert-ind>true</alert-ind>") {
		t.Fatal(err, string(em.Body))
	}
	cancel, _ := EmergencyAlertMessage(m, "sip:mcptt-controlling@mc.example", "issi:1234567", "gssi:100", true)
	if !strings.Contains(string(cancel.Body), "<alert-ind>false</alert-ind>") {
		t.Fatal(string(cancel.Body))
	}
}

func TestMapValidation(t *testing.T) {
	bad := []string{
		`{"system":"cb-radio","iwf_id":"sip:iwf@mc","users":[],"groups":[]}`,
		`{"system":"tetra","users":[],"groups":[]}`,
		`{"system":"tetra","iwf_id":"sip:iwf@mc","users":[{"lmr_id":"a","mcptt_id":"sip:a@mc"},{"lmr_id":"a","mcptt_id":"sip:b@mc"}],"groups":[]}`,
		`{"system":"tetra","iwf_id":"sip:iwf@mc","users":[],"groups":[{"lmr_id":"g","mc_group_id":"sip:g@mc","homed_in":"somewhere"}]}`,
	}
	for _, b := range bad {
		var m Map
		if err := json.Unmarshal([]byte(b), &m); err != nil {
			t.Fatal(err)
		}
		if err := m.Validate(); err == nil {
			t.Fatalf("must refuse %s", b)
		}
	}
}

func TestEventsAndAdapters(t *testing.T) {
	m := loadMap(t)
	ev := Event{Kind: "group-call", LMRUser: "issi:1234567", LMRGroup: "gssi:100", Priority: "emergency"}
	if err := ev.Validate(m); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Event{{Kind: "group-call", LMRUser: "issi:1234567"}, {Kind: "sds", LMRUser: "issi:1234567"}, {Kind: "dance", LMRUser: "issi:1234567"}, {Kind: "ptt-press", LMRUser: "issi:1234567", LMRGroup: "gssi:100", Priority: "urgent"}} {
		if err := bad.Validate(m); err == nil {
			t.Fatalf("must refuse %+v", bad)
		}
	}
	lb, err := NewAdapter(SystemLoopback, "")
	if err != nil {
		t.Fatal(err)
	}
	g, _ := m.GroupByLMR("gssi:100")
	u, _ := m.UserByLMR("issi:1234567")
	if err := lb.GroupCallSetup(context.Background(), g, u, true); err != nil || lb.Status()["group-call-setup"] != 1 {
		t.Fatal(err, lb.Status())
	}
	nd, err := NewAdapter(SystemTETRA, "")
	if err != nil || nd.Status()["deployed"] != false {
		t.Fatal(err, nd.Status())
	}
	if err := nd.SDS(context.Background(), "issi:1", false, "x"); err == nil || !strings.Contains(err.Error(), "TETRA ISI") {
		t.Fatal("not-deployed adapter must name the missing gateway contract:", err)
	}
	if _, err := NewAdapter(SystemP25, "10.0.0.9:5060"); err == nil {
		t.Fatal("a configured gateway without an implemented contract must be refused")
	}
	st := NewState(nil)
	s := st.Put(Session{Kind: "group", MCGroup: g.MCGroupID, LMRGroup: g.LMRID, Origin: "lmr", CallID: "c1", State: "inviting"})
	if s.StartedAt.IsZero() || st.ByGroup(g.MCGroupID) == nil {
		t.Fatal("session bookkeeping")
	}
	if _, ok := st.Update("c1", func(x *Session) { x.State = "released" }); !ok || st.ByGroup(g.MCGroupID) != nil {
		t.Fatal("released sessions are not current")
	}
}
