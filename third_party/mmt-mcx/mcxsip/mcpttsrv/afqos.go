// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// afqos.go — mission-critical QoS invocation toward the 5G core.
//
// When the server admits an MCPTT call it invokes the core's AF
// northbound (mmt-studio-5g6g-ha nf/af, /naf-session/v1) with the
// TS 29.514 §4.2.2.19 "Invocation of MCPTT" attributes: "mcpttId"
// marks the app session mission-critical and "resPrio" carries the
// reservation priority (§5.6.3.4: PRIO_1 lowest … PRIO_16 highest).
// The PCF then derives the MC 5QIs of TS 23.501 Table 5.7.4-1
// (AUDIO → 5QI 65, MC PTT voice) with pre-emption-capable ARP
// (§5.7.2.2), and the SMF installs the GBR flow toward the caller.
//
// The chain this completes (FRMCS priority end-to-end):
//
//	REC INVITE (Resource-Priority: emergency, TS 24.379 §6.2.8)
//	  → VAS admission/floor
//	  → AF QoSRequest {mcpttId, resPrio, AUDIO, flows}
//	  → PCF PCC rule (5QI 65, ARP pre-emption)
//	  → SMF/UPF GBR QoS flow
//	  → SUCCESSFUL_RESOURCES_ALLOCATION back at the AF (§4.2.5.2).
//
// BYE releases the app session so the dedicated flow is torn down.
package mcpttsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcqos"
)

// qos is the process-wide AF client — nil when -" + cfg.Prefix + "-af-url is empty
// (QoS invocation disabled; calls ride the default flow only).
var qos *afQoS

// afQoS is the server-side client of the core AF northbound. One app
// session per admitted call, keyed by SIP Call-ID.
type afQoS struct {
	base    string
	notify  string
	supiOf  map[string]string // SIP URI → SUPI
	hc      *http.Client
	mu      sync.Mutex
	session map[string]string // Call-ID → afSessionId
}

func newAFQoS(base, notifyURI string) *afQoS {
	supi := map[string]string{}
	for _, pair := range strings.Split(cfg.QoS.SupiMap, ",") {
		if eq := strings.Index(pair, "="); eq > 0 {
			supi[strings.TrimSpace(pair[:eq])] = strings.TrimSpace(pair[eq+1:])
		}
	}
	return &afQoS{
		base:    strings.TrimRight(base, "/"),
		notify:  notifyURI,
		supiOf:  supi,
		hc:      &http.Client{Timeout: 5 * time.Second},
		session: map[string]string{},
	}
}

// request invokes MC QoS for an admitted call. Fire-and-forget from
// the SIP path (never blocks call setup — QoS is an enhancement, the
// call proceeds on the default flow until the dedicated one lands).
// rtpPort is the caller's audio RTP port from the SDP offer; when >0
// the SDF filter is port-exact, when 0 (no offer) it matches the
// whole UE IP.
func (a *afQoS) request(logf func(string, ...any), callID string, sub SubApp, fromURI, ueIP string, rtpPort int) {
	a.mu.Lock()
	if _, dup := a.session[callID]; dup {
		a.mu.Unlock()
		return // re-INVITE — session already invoked
	}
	a.mu.Unlock()

	supi, ok := a.supiOf[fromURI]
	if !ok {
		logf("af-qos: no SUPI mapping for %s — call %s proceeds without dedicated QoS", fromURI, callID)
		return
	}

	// Build the invocation from the sub-app's application catalogue
	// entry: the plane's QoS.ForSubApp fills the MC service type +
	// ReservPriority through the catalogue-neutral mcqos.Binding; the
	// runtime fields below stay here. One RTP flow toward the caller,
	// port-exact when the SDP offer carried a port (else whole UE IP);
	// the SMF mirrors it for UL.
	req0, err := cfg.QoS.ForSubApp(sub, mcqos.Request{
		NotifURI: a.notify,
		AfAppID:  cfg.QoS.AppID,
		Supi:     supi,
		Dnn:      cfg.QoS.DNN,
		McID:     fromURI,
		MarBwUl:  cfg.QoS.VoiceBw,
		MarBwDl:  cfg.QoS.VoiceBw,
		Sst:      cfg.QoS.SST,
		Sd:       cfg.QoS.SD,
		Flows:    []mcqos.Flow{{Proto: 17, Dst: ueIP + "/32", DstPort: rtpPort}},
	})
	if err != nil {
		logf("af-qos: %v — call %s proceeds without dedicated QoS", err, callID)
		return
	}
	qr, err := req0.Body()
	if err != nil {
		logf("af-qos: %v — call %s proceeds without dedicated QoS", err, callID)
		return
	}

	raw, _ := json.Marshal(qr)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
		a.base+"/naf-session/v1/sessions", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.hc.Do(req)
	if err != nil {
		logf("af-qos: invoke for call %s failed: %v", callID, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		logf("af-qos: invoke for call %s rejected: %d", callID, resp.StatusCode)
		return
	}
	loc := resp.Header.Get("Location")
	id := loc[strings.LastIndex(loc, "/")+1:]
	a.mu.Lock()
	a.session[callID] = id
	a.mu.Unlock()
	logf("af-qos: MC QoS invoked call=%s sub-app=%s resPrio=%s supi=%s port=%d afSession=%s (TS 29.514 §4.2.2.19)",
		callID, sub, cfg.QoS.ResPrio(sub), supi, rtpPort, id)
}

// release tears the app session down when the call ends (BYE) so the
// PCF removes the MC PCC rule and the SMF releases the GBR flow.
func (a *afQoS) release(logf func(string, ...any), callID string) {
	a.mu.Lock()
	id, ok := a.session[callID]
	delete(a.session, callID)
	a.mu.Unlock()
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("%s/naf-session/v1/sessions/%s/delete", a.base, id), nil)
	resp, err := a.hc.Do(req)
	if err != nil {
		logf("af-qos: release for call %s failed: %v", callID, err)
		return
	}
	resp.Body.Close()
	logf("af-qos: MC QoS released call=%s afSession=%s (%d)", callID, id, resp.StatusCode)
}
