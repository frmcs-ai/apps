// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcqos"
)

// fakeAF stands in for the 5G core AF northbound (/naf-session/v1).
type fakeAF struct {
	mu      sync.Mutex
	created []map[string]any
	deleted []string
	srv     *httptest.Server
}

func newFakeAF() *fakeAF {
	f := &fakeAF{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/naf-session/v1/sessions":
			body, _ := io.ReadAll(r.Body)
			var qr map[string]any
			_ = json.Unmarshal(body, &qr)
			f.mu.Lock()
			f.created = append(f.created, qr)
			n := len(f.created)
			f.mu.Unlock()
			w.Header().Set("Location", fmt.Sprintf("/naf-session/v1/sessions/afsess-%d", n))
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/naf-session/v1/sessions/") &&
			strings.HasSuffix(r.URL.Path, "/delete"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/naf-session/v1/sessions/"), "/delete")
			f.mu.Lock()
			f.deleted = append(f.deleted, id)
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	return f
}

// TestAFQoS_MCPTTInvocationAndRelease — an admitted REC call invokes
// the AF with the TS 29.514 §4.2.2.19 attributes (mcpttId + resPrio
// PRIO_16 → ARP 1 at the core) and AUDIO media toward the caller's
// IP; BYE releases the app session.
func TestAFQoS_MCPTTInvocationAndRelease(t *testing.T) {
	af := newFakeAF()
	defer af.srv.Close()

	cfg = testQoSConfig("sip:driver4711@mcptt.rail=imsi-001010000000001")

	a := newAFQoS(af.srv.URL, "http://vas.test/notify")
	logf := log.New(io.Discard, "", 0).Printf

	a.request(logf, "call-1", testSubAppREC, "sip:driver4711@mcptt.rail", "10.45.0.9", 40000)

	af.mu.Lock()
	n := len(af.created)
	af.mu.Unlock()
	if n != 1 {
		t.Fatalf("AF sessions created = %d, want 1", n)
	}
	qr := af.created[0]
	if qr["mcpttId"] != "sip:driver4711@mcptt.rail" {
		t.Fatalf("mcpttId = %v, want the caller's MCPTT URI (TS 29.514 §4.2.2.19)", qr["mcpttId"])
	}
	if qr["resPrio"] != "PRIO_16" {
		t.Fatalf("REC resPrio = %v, want PRIO_16 (emergency → ARP 1)", qr["resPrio"])
	}
	if qr["mediaType"] != "AUDIO" || qr["supi"] != "imsi-001010000000001" || qr["dnn"] != "frmcs" {
		t.Fatalf("session binding = (%v, %v, %v), want (AUDIO, imsi-001010000000001, frmcs)",
			qr["mediaType"], qr["supi"], qr["dnn"])
	}
	flows := qr["flows"].([]any)
	if len(flows) != 1 {
		t.Fatalf("flows = %v, want one flow", flows)
	}
	fl := flows[0].(map[string]any)
	if fl["dst"] != "10.45.0.9/32" || fl["dstPort"] != "40000" {
		t.Fatalf("flow = %v, want port-exact dst 10.45.0.9/32 dstPort 40000", fl)
	}
	evs := qr["subscribeEvents"].([]any)
	if len(evs) != 2 || evs[0] != "SUCCESSFUL_RESOURCES_ALLOCATION" {
		t.Fatalf("subscribeEvents = %v, want bearer-readiness events (§4.2.5.2)", evs)
	}

	// Duplicate INVITE (retransmission) must not create a second session.
	a.request(logf, "call-1", testSubAppREC, "sip:driver4711@mcptt.rail", "10.45.0.9", 40000)
	af.mu.Lock()
	n = len(af.created)
	af.mu.Unlock()
	if n != 1 {
		t.Fatalf("re-INVITE created a duplicate AF session (%d)", n)
	}

	// BYE → release.
	a.release(logf, "call-1")
	af.mu.Lock()
	del := append([]string(nil), af.deleted...)
	af.mu.Unlock()
	if len(del) != 1 || del[0] != "afsess-1" {
		t.Fatalf("deleted = %v, want [afsess-1]", del)
	}
}

// TestAFQoS_NoSupiMapping — unknown caller: the call proceeds, no AF
// session is invoked.
func TestAFQoS_NoSupiMapping(t *testing.T) {
	af := newFakeAF()
	defer af.srv.Close()

	cfg = testQoSConfig("")
	a := newAFQoS(af.srv.URL, "http://vas.test/notify")
	a.request(log.New(io.Discard, "", 0).Printf, "call-2", testSubAppVoice, "sip:unknown@x", "10.45.0.10", 0)

	af.mu.Lock()
	defer af.mu.Unlock()
	if len(af.created) != 0 {
		t.Fatalf("AF session created for unmapped caller: %v", af.created)
	}
}

// testQoSConfig binds the two test sub-apps the way a plane catalogue
// would: REC → PRIO_16, voice → PRIO_10 (TS 29.514 §5.6.3.4).
func testQoSConfig(supiMap string) *Config {
	c := &Config{Policy: testPolicy()}
	c.QoS.DNN, c.QoS.SST, c.QoS.VoiceBw, c.QoS.SupiMap, c.QoS.AppID = "frmcs", 1, "1 Mbps", supiMap, "test-mcptt"
	c.QoS.ResPrio = func(s SubApp) string {
		if s == testSubAppREC {
			return "PRIO_16"
		}
		return "PRIO_10"
	}
	c.QoS.ForSubApp = func(s SubApp, base mcqos.Request) (mcqos.Request, error) {
		return mcqos.ForBinding(mcqos.Binding{AppID: "test." + string(s), Service: mcqos.MCPTT, ResPrio: c.QoS.ResPrio(s)}, base)
	}
	return c
}
