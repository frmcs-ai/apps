// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// TS 24.379 Release 19 selected on-network profile for the server participating
// MCPTT function. IMS registration, inter-domain routing, user-profile
// authorization and TS 24.380 media-plane internals remain delegated.
package mcpttsrv

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
	sdpwire "github.com/makemytechnology/mmt-mcx/sdp"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

const (
	ts24379Version = "3GPP TS 24.379 V19.6.0 Release 19"
	ts24379Profile = "FRMCS-TS24379-R19-SELECTED-1"
	mcpttICSI      = "urn:urn-7:3gpp-service.ims.icsi.mcptt"
	maxSIPExpires  = "4294967295"
)

type preEstablishedSession struct {
	CallID      string `json:"callId"`
	SessionURI  string `json:"sessionUri"`
	MCPTTUser   string `json:"mcpttUser"`
	State       string `json:"state"`
	SDPVersion  int    `json:"sdpVersion"`
	Established string `json:"establishedAt"`
	Modified    string `json:"modifiedAt,omitempty"`
	Released    string `json:"releasedAt,omitempty"`
}

type emergencyAlert struct {
	Group      string `json:"group"`
	Originator string `json:"originator"`
	ClientID   string `json:"clientId"`
	Active     bool   `json:"active"`
	UpdatedAt  string `json:"updatedAt"`
}

type regroupState struct {
	TemporaryGroup     string   `json:"temporaryGroup"`
	PreconfiguredGroup string   `json:"preconfiguredGroup"`
	ConstituentGroups  []string `json:"constituentGroups,omitempty"`
	Users              []string `json:"users,omitempty"`
	State              string   `json:"state"`
	UpdatedAt          string   `json:"updatedAt"`
}

type profileEvent struct {
	Sequence  uint64         `json:"sequence"`
	Time      string         `json:"time"`
	Procedure string         `json:"procedure"`
	Action    string         `json:"action"`
	Details   map[string]any `json:"details,omitempty"`
}

type profileController struct {
	mu              sync.Mutex
	groups          *mcgroup.Registry
	serviceURI      string
	resourceSharing bool
	sessions        map[string]*preEstablishedSession
	alerts          map[string]*emergencyAlert
	regroups        map[string]*regroupState
	groupEmergency  map[string]bool
	events          []profileEvent
	sequence        uint64
}

func newProfileController(groups *mcgroup.Registry, serviceURI string, resourceSharing bool) *profileController {
	return &profileController{
		groups: groups, serviceURI: serviceURI, resourceSharing: resourceSharing,
		sessions:       map[string]*preEstablishedSession{},
		alerts:         map[string]*emergencyAlert{},
		regroups:       map[string]*regroupState{},
		groupEmergency: map[string]bool{},
	}
}

func (p *profileController) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/status") {
			http.Error(w, "{\"error\":\"GET /mcptt/status only\"}", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.Snapshot())
	})
}

func (p *profileController) Snapshot() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	sessions := make([]preEstablishedSession, 0, len(p.sessions))
	for _, item := range p.sessions {
		sessions = append(sessions, *item)
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].CallID < sessions[j].CallID })
	alerts := make([]emergencyAlert, 0, len(p.alerts))
	for _, item := range p.alerts {
		alerts = append(alerts, *item)
	}
	sort.Slice(alerts, func(i, j int) bool {
		if alerts[i].Group == alerts[j].Group {
			return alerts[i].Originator < alerts[j].Originator
		}
		return alerts[i].Group < alerts[j].Group
	})
	regroups := make([]regroupState, 0, len(p.regroups))
	for _, item := range p.regroups {
		copy := *item
		copy.ConstituentGroups = append([]string(nil), item.ConstituentGroups...)
		copy.Users = append([]string(nil), item.Users...)
		regroups = append(regroups, copy)
	}
	sort.Slice(regroups, func(i, j int) bool { return regroups[i].TemporaryGroup < regroups[j].TemporaryGroup })
	return map[string]any{
		"profileId":              ts24379Profile,
		"specVersion":            ts24379Version,
		"serviceUri":             p.serviceURI,
		"resourceSharing":        p.resourceSharing,
		"preEstablishedSessions": sessions,
		"emergencyAlerts":        alerts,
		"regroups":               regroups,
		"events":                 append([]profileEvent(nil), p.events...),
	}
}

func (p *profileController) recordLocked(procedure, action string, details map[string]any) {
	p.sequence++
	p.events = append(p.events, profileEvent{
		Sequence:  p.sequence,
		Time:      time.Now().UTC().Format(time.RFC3339Nano),
		Procedure: procedure,
		Action:    action,
		Details:   details,
	})
	if len(p.events) > 512 {
		p.events = append([]profileEvent(nil), p.events[len(p.events)-512:]...)
	}
}

func (p *profileController) Handle(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) bool {
	switch req.Method {
	case "INVITE":
		// Clause 8 pre-established session: addressed to the PSI without
		// an mcptt-info <session-type>. Private / ambient listening calls
		// are addressed to the same PSI (11.1.1.2.1.1 item 1) and carry
		// one; they belong to the call path (services.go).
		if req.RequestURI != p.serviceURI || isServiceInvite(req) {
			return false
		}
		p.handlePreEstablishedInvite(rt, req, addr)
		return true
	case "UPDATE":
		if p.hasSession(req.GetHeader("Call-ID")) {
			p.handlePreEstablishedUpdate(rt, req, addr)
			return true
		}
	case "BYE":
		if p.hasSession(req.GetHeader("Call-ID")) {
			p.handlePreEstablishedRelease(rt, req, addr)
			return true
		}
	case "PUBLISH":
		p.handlePublish(rt, req, addr)
		return true
	case "SUBSCRIBE":
		p.handleSubscribe(rt, req, addr)
		return true
	case "MESSAGE":
		p.handleMessage(rt, req, addr)
		return true
	}
	return false
}

func (p *profileController) hasSession(callID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.sessions[callID]
	return ok
}

func (p *profileController) handlePreEstablishedInvite(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) {
	if !p.resourceSharing {
		respondDetailed(rt, req, addr, 403, "Forbidden", "", map[string]string{
			"Warning": "399 " + cfg.WarnAgent + " \"100 function not allowed due to pre-established session not supported\"",
		})
		return
	}
	if !validMCPTTFeatureHeaders(req) {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", map[string]string{
			"Warning": "399 " + cfg.WarnAgent + " \"missing MCPTT feature/ICSI headers\"",
		})
		return
	}
	answer, ok := preEstablishedAnswer(req.GetHeader("Content-Type"), req.Body, cfg.LocalIP, cfg.RTPPort)
	if !ok {
		respondDetailed(rt, req, addr, 488, "Not Acceptable Here", "", nil)
		return
	}
	callID := req.GetHeader("Call-ID")
	if callID == "" {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	sessionURI := p.serviceURI + ";session=" + safeToken(callID)
	p.mu.Lock()
	p.sessions[callID] = &preEstablishedSession{
		CallID:      callID,
		SessionURI:  sessionURI,
		MCPTTUser:   extractURI(req.GetHeader("From")),
		State:       "established",
		SDPVersion:  1,
		Established: time.Now().UTC().Format(time.RFC3339Nano),
	}
	p.recordLocked("clause-8", "pre-established-session-established", map[string]any{
		"callId": callID, "sessionUri": sessionURI,
	})
	p.mu.Unlock()
	respondDetailed(rt, req, addr, 200, "OK", answer, map[string]string{
		"Contact":             "<" + sessionURI + ">",
		"P-Asserted-Identity": "<" + p.serviceURI + ">",
		"Supported":           "norefersub,timer",
		"Resource-Share": "media-sharing;origin=\"session-initiator\";timestamp=\"" +
			strconv.FormatInt(time.Now().Unix(), 10) + "\";rules=\"new-sharing-key sendrecv\"",
		"Session-Expires": "1800;refresher=uac",
	})
}

func (p *profileController) handlePreEstablishedUpdate(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) {
	answer, ok := preEstablishedAnswer(req.GetHeader("Content-Type"), req.Body, cfg.LocalIP, cfg.RTPPort)
	if !ok {
		respondDetailed(rt, req, addr, 488, "Not Acceptable Here", "", nil)
		return
	}
	callID := req.GetHeader("Call-ID")
	p.mu.Lock()
	session := p.sessions[callID]
	if session == nil || session.State != "established" {
		p.mu.Unlock()
		respondDetailed(rt, req, addr, 481, "Call/Transaction Does Not Exist", "", nil)
		return
	}
	session.SDPVersion++
	session.Modified = time.Now().UTC().Format(time.RFC3339Nano)
	sessionURI := session.SessionURI
	p.recordLocked("clause-8.3", "pre-established-session-modified", map[string]any{
		"callId": callID, "sdpVersion": session.SDPVersion,
	})
	p.mu.Unlock()
	respondDetailed(rt, req, addr, 200, "OK", answer, map[string]string{"Contact": "<" + sessionURI + ">"})
}

func (p *profileController) handlePreEstablishedRelease(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) {
	callID := req.GetHeader("Call-ID")
	p.mu.Lock()
	session := p.sessions[callID]
	if session == nil {
		p.mu.Unlock()
		respondDetailed(rt, req, addr, 481, "Call/Transaction Does Not Exist", "", nil)
		return
	}
	session.State = "released"
	session.Released = time.Now().UTC().Format(time.RFC3339Nano)
	p.recordLocked("clause-8.4", "pre-established-session-released", map[string]any{"callId": callID})
	p.mu.Unlock()
	respondDetailed(rt, req, addr, 200, "OK", "", nil)
}

func validMCPTTFeatureHeaders(req *sipstack.SipRequest) bool {
	if !strings.Contains(req.GetHeader("Contact"), "g.3gpp.mcptt") ||
		!strings.Contains(req.GetHeader("P-Preferred-Service"), mcpttICSI) {
		return false
	}
	accept := strings.Join(req.GetHeaderValues("Accept-Contact"), ",")
	return strings.Contains(accept, "g.3gpp.mcptt") &&
		strings.Contains(accept, "g.3gpp.icsi-ref") &&
		strings.Contains(strings.ToLower(req.GetHeader("Supported")), "timer")
}

func preEstablishedAnswer(contentType, body, localIP string, localPort int) (string, bool) {
	if !strings.Contains(strings.ToLower(contentType), "application/sdp") {
		return "", false
	}
	offer, err := sdpwire.Parse([]byte(body))
	if err != nil {
		return "", false
	}
	haveCodec, haveUfrag, havePwd, haveCandidate := false, false, false, false
	for _, attr := range offer.Attributes {
		if attr.Key == "ice-ufrag" {
			haveUfrag = true
		}
		if attr.Key == "ice-pwd" {
			havePwd = true
		}
	}
	for _, media := range offer.Media {
		for _, codec := range media.Rtpmaps() {
			if strings.EqualFold(codec.Encoding, "AMR-WB") {
				haveCodec = true
			}
		}
		for _, attr := range media.Attributes {
			switch attr.Key {
			case "ice-ufrag":
				haveUfrag = true
			case "ice-pwd":
				havePwd = true
			case "candidate":
				haveCandidate = true
			}
		}
	}
	if !(haveCodec && haveUfrag && havePwd && haveCandidate) {
		return "", false
	}
	answer := buildAnswer(body, localIP, localPort)
	parsed, err := sdpwire.Parse([]byte(answer))
	if err != nil || len(parsed.Media) == 0 || parsed.Media[0].Port == 0 {
		return "", false
	}
	parsed.Attributes = append(parsed.Attributes, sdpwire.Attribute{Key: "ice-lite"})
	parsed.Media[0].Attributes = append(parsed.Media[0].Attributes,
		sdpwire.Attribute{Key: "ice-ufrag", Value: "frmcsvas"},
		sdpwire.Attribute{Key: "ice-pwd", Value: "frmcsvas-r19-selected-profile"},
		sdpwire.Attribute{Key: "candidate", Value: fmt.Sprintf("1 1 UDP 2130706431 %s %d typ host", localIP, localPort)},
		sdpwire.Attribute{Key: "end-of-candidates"})
	return string(sdpwire.Marshal(parsed)), true
}
