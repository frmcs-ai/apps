// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// iwf.go — the MCPTT server's side of LMR interworking (3GPP TS 23.283
// 10.3.3.2 step 3: when a group call starts on an interworking group
// that has members homed in the IWF, "an individual IWF group call
// request is sent to the IWF for each affiliated LMR user"; TS 29.379
// 6.6.2.2: the request terminated to the IWF carries the server's SDP
// offer, the IWF answers with its speech + floor media). Deployment is
// explicit: -" + cfg.Prefix + "-iwf-psi and -" + cfg.Prefix + "-iwf-addr name the IWF, -" + cfg.Prefix + "-iwf-groups
// the interworking groups; without them nothing is interworked and the
// status says "not deployed". The IWF's answered speech address becomes
// the media server's forward target for the call (the IWF leg carries
// the group's audio to the LMR system); one interworked call at a time
// is forwarded — the media server has one forward, stated on /status.
package mcpttsrv

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcptt"
	"github.com/makemytechnology/mmt-mcx/sdp"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

type iwfLeg struct {
	CallID    string    `json:"call_id"`
	Group     string    `json:"group"`
	Caller    string    `json:"caller"`
	State     string    `json:"state"` // inviting | established | refused | released
	Status    int       `json:"status,omitempty"`
	MediaAddr string    `json:"media_addr,omitempty"`
	At        time.Time `json:"at"`
	localTag  string
	remoteTag string
	cseq      int
}

type iwfHook struct {
	psi    string
	addr   *net.UDPAddr
	groups map[string]bool
	mu     sync.Mutex
	legs   map[string]*iwfLeg // by the IWF-leg Call-ID
	byCall map[string]string  // group call Call-ID → IWF-leg Call-ID
	stats  map[string]int
}

var iwfHookRef *iwfHook

func newIWFHook() (*iwfHook, error) {
	if cfg.IWF.PSI == "" {
		return nil, nil
	}
	if cfg.IWF.Addr == "" || cfg.IWF.Groups == "" {
		return nil, fmt.Errorf("iwf: -" + cfg.Prefix + "-iwf-addr and -" + cfg.Prefix + "-iwf-groups are required with -" + cfg.Prefix + "-iwf-psi")
	}
	a, err := net.ResolveUDPAddr("udp", cfg.IWF.Addr)
	if err != nil {
		return nil, fmt.Errorf("iwf: -"+cfg.Prefix+"-iwf-addr: %w", err)
	}
	h := &iwfHook{psi: cfg.IWF.PSI, addr: a, groups: map[string]bool{}, legs: map[string]*iwfLeg{}, byCall: map[string]string{}, stats: map[string]int{}}
	for _, g := range strings.Split(cfg.IWF.Groups, ",") {
		if g = strings.TrimSpace(g); g != "" {
			h.groups[g] = true
		}
	}
	return h, nil
}

// interworking reports whether a group has IWF-homed members.
func (h *iwfHook) interworking(group string) bool { return h != nil && h.groups[group] }

// originated reports whether a request's From is the IWF's own PSI, i.e.
// the call came from the LMR side through the IWF (TS 29.379 10.1.3.1.1).
func (h *iwfHook) originated(fromURI string) bool { return h != nil && fromURI == h.psi }

// groupCallStarted sends the IWF group call request (INVITE) for a
// group call established on an interworking group: mcptt-info with
// <session-type> prearranged, <mcptt-request-uri> the group,
// <mcptt-calling-user-id> the originator; the server's SDP offer.
func (h *iwfHook) groupCallStarted(rt callResponder, groupCallID, group, caller, offer string) {
	if h == nil || !h.groups[group] {
		return
	}
	h.mu.Lock()
	if _, dup := h.byCall[groupCallID]; dup {
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	info := &mcptt.Info{SessionType: mcptt.SessionPrearranged, RequestURI: group, CallingUserID: caller}
	infoXML, err := info.Marshal()
	if err != nil {
		return
	}
	ct, body, err := mcptt.JoinBodies([]mcptt.Part{{ContentType: mcptt.MIMEInfo, Data: infoXML}, {ContentType: mcptt.MIMESDP, Data: []byte(offer)}}, "mcptt-iwf")
	if err != nil {
		return
	}
	callID := "iwf-" + safeToken(groupCallID) + "@" + cfg.LocalIP
	leg := &iwfLeg{CallID: callID, Group: group, Caller: caller, State: "inviting", At: time.Now().UTC(), localTag: safeToken("srviwf" + groupCallID), cseq: 1}
	h.mu.Lock()
	h.legs[callID] = leg
	h.byCall[groupCallID] = callID
	h.stats["invites"]++
	h.mu.Unlock()
	req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "INVITE", RequestURI: h.psi}
	req.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bK%s", cfg.LocalIP, cfg.SIPPort, leg.localTag))
	req.SetHeader("Max-Forwards", "70")
	req.SetHeader("From", "<"+cfg.ServiceURI+">;tag="+leg.localTag)
	req.SetHeader("To", "<"+h.psi+">")
	req.SetHeader("Call-ID", callID)
	req.SetHeader("CSeq", "1 INVITE")
	req.SetHeader("Contact", fmt.Sprintf("<%s>;%s;isfocus", cfg.ServiceURI, mcptt.FeatureTagMCPTT))
	req.SetHeader("P-Asserted-Identity", "<"+cfg.ServiceURI+">")
	req.SetHeader("P-Asserted-Service", mcptt.ICSI)
	req.SetHeader("Content-Type", ct)
	req.Body = string(body)
	req.SetHeader("Content-Length", strconv.Itoa(len(body)))
	rt.sendRequest(req, h.addr)
}

// onResponse handles the IWF's answer to the INVITE (TS 29.379 6.6.2.2).
func (h *iwfHook) onResponse(rt callResponder, resp *sipstack.SipResponse, from *net.UDPAddr, logf func(string, ...any)) bool {
	if h == nil {
		return false
	}
	callID := resp.GetHeader("Call-ID")
	h.mu.Lock()
	leg := h.legs[callID]
	h.mu.Unlock()
	if leg == nil {
		return false
	}
	leg.Status = resp.StatusCode
	if tag := headerParam(resp.GetHeader("To"), "tag"); tag != "" {
		leg.remoteTag = tag
	}
	if !strings.HasSuffix(strings.TrimSpace(resp.GetHeader("CSeq")), " INVITE") {
		// a response to the BYE (or anything else) only confirms the
		// dialog's end (RFC 3261 15.1.1); the leg was released when sent
		logf("IWF leg %s: %d %s to %s", callID, resp.StatusCode, resp.Reason, resp.GetHeader("CSeq"))
		return true
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		ack := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "ACK", RequestURI: h.psi}
		ack.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bKack%s", cfg.LocalIP, cfg.SIPPort, leg.localTag))
		ack.SetHeader("From", resp.GetHeader("From"))
		ack.SetHeader("To", resp.GetHeader("To"))
		ack.SetHeader("Call-ID", callID)
		ack.SetHeader("CSeq", "1 ACK")
		ack.SetHeader("Content-Length", "0")
		rt.sendRequest(ack, from)
		leg.State = "established"
		if media := answerAudioAddr(resp.Body); media != "" {
			leg.MediaAddr = media
			if voiceMedia == nil {
				logf("IWF leg %s: no media server (RTP port 0): LMR speech at %s is not forwarded", callID, media)
			} else if err := voiceMedia.SetForward(media); err != nil {
				logf("IWF leg %s: media forward to %s: %v", callID, media, err)
			}
		}
		h.mu.Lock()
		h.stats["established"]++
		h.mu.Unlock()
		logf("IWF leg %s established for group %s (LMR speech at %s)", callID, leg.Group, leg.MediaAddr)
	case resp.StatusCode >= 300:
		leg.State = "refused"
		h.mu.Lock()
		h.stats["refused"]++
		h.mu.Unlock()
		logf("IWF leg %s refused: %d %s %s", callID, resp.StatusCode, resp.Reason, resp.GetHeader("Warning"))
	}
	return true
}

// groupCallReleased ends the IWF leg of a released group call (BYE
// toward the IWF, 6.6.2.1.3 mirrored) and clears the media forward.
func (h *iwfHook) groupCallReleased(rt callResponder, groupCallID string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	callID, ok := h.byCall[groupCallID]
	leg := h.legs[callID]
	delete(h.byCall, groupCallID)
	h.mu.Unlock()
	if !ok || leg == nil || leg.State != "established" {
		return
	}
	leg.cseq++
	req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "BYE", RequestURI: h.psi}
	req.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bKbye%s%d", cfg.LocalIP, cfg.SIPPort, leg.localTag, leg.cseq))
	req.SetHeader("Max-Forwards", "70")
	req.SetHeader("From", "<"+cfg.ServiceURI+">;tag="+leg.localTag)
	to := "<" + h.psi + ">"
	if leg.remoteTag != "" {
		to += ";tag=" + leg.remoteTag
	}
	req.SetHeader("To", to)
	req.SetHeader("Call-ID", callID)
	req.SetHeader("CSeq", strconv.Itoa(leg.cseq)+" BYE")
	req.SetHeader("P-Asserted-Identity", "<"+cfg.ServiceURI+">")
	req.SetHeader("Content-Length", "0")
	rt.sendRequest(req, h.addr)
	leg.State = "released"
	if voiceMedia != nil {
		_ = voiceMedia.SetForward("")
	}
	h.mu.Lock()
	h.stats["released"]++
	h.mu.Unlock()
}

// answerAudioAddr reads the IWF's answered speech address.
func answerAudioAddr(body string) string {
	s, err := sdp.Parse([]byte(body))
	if err != nil {
		return ""
	}
	for _, m := range s.Media {
		if m.Type == "audio" && m.Port > 0 {
			ip := mediaIP(s, m)
			if ip == "" {
				return ""
			}
			return net.JoinHostPort(ip, strconv.Itoa(m.Port))
		}
	}
	return ""
}

// Snapshot is the /status view.
func (h *iwfHook) Snapshot() map[string]any {
	if h == nil {
		return map[string]any{"deployed": false}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	legs := make([]iwfLeg, 0, len(h.legs))
	for _, l := range h.legs {
		legs = append(legs, *l)
	}
	groups := make([]string, 0, len(h.groups))
	for g := range h.groups {
		groups = append(groups, g)
	}
	out := map[string]any{"deployed": true, "psi": h.psi, "addr": h.addr.String(), "groups": groups, "legs": legs, "media_forward": "one interworked call forwarded at a time (single media forward)"}
	for k, v := range h.stats {
		out[k] = v
	}
	return out
}
