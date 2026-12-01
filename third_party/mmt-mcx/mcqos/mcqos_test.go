// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcqos

import "testing"

// TestBody_ServiceProfiles pins the AF QoSRequest each MC service
// profile produces: the right mc*Id field, media type, and (for the
// port-exact case) the dstPort filter, plus the bearer-readiness
// subscription every profile carries.
func TestBody_ServiceProfiles(t *testing.T) {
	cases := []struct {
		svc       Service
		wantIDKey string
		wantMedia string
	}{
		{MCPTT, "mcpttId", "AUDIO"},
		{MCVideo, "mcVideoId", "VIDEO"},
		{MCData, "mcDataId", "DATA"},
	}
	for _, c := range cases {
		b, err := Request{
			Service: c.svc, NotifURI: "http://x/cb", AfAppID: "frmcs",
			Supi: "imsi-1", Dnn: "frmcs", McID: "id-1", ResPrio: "PRIO_16",
			MarBwUl: "1 Mbps", MarBwDl: "1 Mbps", Sst: 1,
			Flows: []Flow{{Proto: 17, Dst: "10.45.0.9/32", DstPort: 40000}},
		}.Body()
		if err != nil {
			t.Fatalf("%v: Body: %v", c.svc, err)
		}

		if b[c.wantIDKey] != "id-1" {
			t.Fatalf("%v: %s = %v, want id-1", c.svc, c.wantIDKey, b[c.wantIDKey])
		}
		if b["mediaType"] != c.wantMedia {
			t.Fatalf("%v: mediaType = %v, want %s", c.svc, b["mediaType"], c.wantMedia)
		}
		if b["resPrio"] != "PRIO_16" {
			t.Fatalf("%v: resPrio missing", c.svc)
		}
		fl := b["flows"].([]map[string]any)[0]
		if fl["dst"] != "10.45.0.9/32" || fl["dstPort"] != "40000" {
			t.Fatalf("%v: flow = %v, want port-exact", c.svc, fl)
		}
		evs := b["subscribeEvents"].([]string)
		if len(evs) != 2 || evs[0] != "SUCCESSFUL_RESOURCES_ALLOCATION" {
			t.Fatalf("%v: subscribeEvents = %v", c.svc, evs)
		}
		sn := b["snssai"].(map[string]any)
		if sn["sst"] != 1 {
			t.Fatalf("%v: snssai = %v", c.svc, sn)
		}
	}
}

// TestBody_Minimal — no bandwidth/flows/resPrio/slice ⇒ those keys
// are omitted (a data app that only marks the session MC). An absent
// resPrio is the spec's own absent-attribute case (TS 29.514
// §4.2.2.2), not a value this package invents.
func TestBody_Minimal(t *testing.T) {
	b, err := Request{Service: MCData, NotifURI: "u", Supi: "s", Dnn: "d", McID: "m"}.Body()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"marBwUl", "marBwDl", "resPrio", "flows", "snssai"} {
		if _, ok := b[k]; ok {
			t.Fatalf("minimal body must omit %q, got %v", k, b[k])
		}
	}
	if b["mcDataId"] != "m" || b["mediaType"] != "DATA" {
		t.Fatalf("minimal MCData body wrong: %v", b)
	}
}

// TestBody_Rejections — the zero-value service and a ReservPriority
// outside TS 29.514 §5.6.3.4 are errors, never a silent MCPTT/AUDIO
// or a silently dropped priority.
func TestBody_Rejections(t *testing.T) {
	if _, err := (Request{NotifURI: "u", Supi: "s", Dnn: "d", McID: "m"}).Body(); err == nil {
		t.Fatal("unspecified Service must be rejected")
	}
	if _, err := (Request{Service: Service(42), McID: "m"}).Body(); err == nil {
		t.Fatal("unknown Service must be rejected")
	}
	if _, err := (Request{Service: MCPTT, McID: "m", ResPrio: "PRIO_99"}).Body(); err == nil {
		t.Fatal("out-of-range resPrio must be rejected")
	}
}
