// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sipua

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/sdp"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

// Priority is the TS 24.379 §6.2.8 MCPTT priority inferred from the
// Resource-Priority header we emit. Values mirror the MCPTT server's
// classifier so a round-trip call is scored consistently on both
// sides.
type Priority int

const (
	PriorityNormal        Priority = 1 // routine voice
	PriorityImminentPeril Priority = 3 // IMPEC
	PriorityEmergency     Priority = 5 // REC, DSD
)

// ResourcePriorityTag returns the SIP Resource-Priority header value
// carried on an INVITE per TS 24.379 §6.2.8 Table 6.2.8-1:
//
//	"mcpr.100" routine
//	"mcpr.300" imminent peril
//	"mcpr.500" emergency
func (p Priority) ResourcePriorityTag() string {
	switch p {
	case PriorityEmergency:
		return "mcpr.500"
	case PriorityImminentPeril:
		return "mcpr.300"
	default:
		return "mcpr.100"
	}
}

// Config configures a UAC.
type Config struct {
	// LocalURI is the UE's own SIP URI (e.g. "sip:rec-onboard-01@frmcs.example.com").
	LocalURI string
	// LocalHost is the UE's local IP for Via/Contact headers and for
	// binding the UDP socket. A port of 0 asks the OS to pick one.
	LocalHost string
	// LocalPort — if 0, the OS picks an ephemeral UDP port.
	LocalPort int
	// IMSSipPort is the SIP port on the remote peer (defaults to 5060
	// per RFC 3261 §19.1.2 when zero).
	IMSSipPort int
	// UserAgent string advertised in the User-Agent header.
	UserAgent string
}

// UAC is a SIP User-Agent Client wrapping a single UDP socket. Each
// VAS sub-app owns one UAC for the lifetime of the service.
type UAC struct {
	cfg Config
	tr  *sipstack.SipTransport
	dm  *sipstack.DialogManager

	mu      sync.RWMutex
	dialogs map[string]*trackedDialog // callID → dialog
	seen    int
	// onRemoteBye runs after a BYE from the peer terminated a dialog
	// (TS 24.379 6.3.3.1.5 server release; RFC 3261 15.1.2).
	onRemoteBye func(callID string)
	remoteByes  int
}

type trackedDialog struct {
	dlg        *sipstack.SipDialog
	destAddr   *net.UDPAddr
	remoteURI  string
	priority   Priority
	StartedAt  time.Time
	LastStatus int
	LastReason string
	MediaIP    string
	MediaPort  int
	Codec      string
	// AnswerContentType / AnswerBody hold the 2xx body verbatim for
	// callers whose SDP is not the audio-only form (MCVideo).
	AnswerContentType string
	AnswerBody        string
	// ReleasedBy names who ended the dialog: "local" (Bye) or "remote"
	// (a BYE received from the server, TS 24.379 6.3.3.1.5).
	ReleasedBy string
}

// OnRemoteBye registers the hook run when the peer releases a dialog
// with a BYE (after the 200 OK has been sent).
func (u *UAC) OnRemoteBye(fn func(callID string)) {
	u.mu.Lock()
	u.onRemoteBye = fn
	u.mu.Unlock()
}

// handleRequest answers in-dialog requests from the peer. A BYE for a
// known dialog is answered 200 OK and terminates the dialog (RFC 3261
// 15.1.2; TS 24.379 6.2.x client release on server BYE); a BYE for an
// unknown dialog is answered 481 (RFC 3261 12.2.2). Other methods are
// not expected in UAC-only mode and are answered 501.
func (u *UAC) handleRequest(req *sipstack.SipRequest, addr *net.UDPAddr) {
	callID := req.GetHeader("Call-ID")
	resp := &sipstack.SipResponse{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}}
	for _, h := range []string{"Via", "From", "To", "Call-ID", "CSeq"} {
		if v := req.GetHeader(h); v != "" {
			resp.SetHeader(h, v)
		}
	}
	resp.SetHeader("Content-Length", "0")
	if req.Method != "BYE" {
		resp.StatusCode, resp.Reason = 501, "Not Implemented"
		_ = u.tr.SendMessage(resp, addr)
		return
	}
	u.mu.Lock()
	d, ok := u.dialogs[callID]
	if ok {
		d.ReleasedBy = "remote"
		u.remoteByes++
	}
	fn := u.onRemoteBye
	u.mu.Unlock()
	if !ok {
		resp.StatusCode, resp.Reason = 481, "Call/Transaction Does Not Exist"
		_ = u.tr.SendMessage(resp, addr)
		return
	}
	resp.StatusCode, resp.Reason = 200, "OK"
	_ = u.tr.SendMessage(resp, addr)
	d.dlg.Terminate()
	if fn != nil {
		fn(callID)
	}
}

// NewUAC binds a UDP socket and spins up dispatch.
func NewUAC(cfg Config) (*UAC, error) {
	if cfg.UserAgent == "" {
		cfg.UserAgent = "mmt-studio-onboard-sipua/1.0"
	}
	if cfg.IMSSipPort == 0 {
		cfg.IMSSipPort = 5060
	}
	u := &UAC{
		cfg:     cfg,
		dm:      sipstack.NewDialogManager(),
		dialogs: make(map[string]*trackedDialog),
	}
	u.tr = sipstack.NewSipTransport(cfg.LocalHost, cfg.LocalPort, u.dispatch)
	if err := u.tr.Start(); err != nil {
		return nil, fmt.Errorf("sipua: transport start: %w", err)
	}
	return u, nil
}

// Close tears down the transport.
func (u *UAC) Close() { u.tr.Stop() }

// Snapshot returns a JSON-serialisable view of the UAC's current
// dialogs. Called by the service's /status extra hook.
// ActiveMedia returns the first dialog that has negotiated a remote
// audio endpoint (RFC 3264 answer parsed): the address the media
// engine should send RTP to. ok=false means no call is up or the
// peer chose the pre-established/delayed path.
func (u *UAC) ActiveMedia() (ip string, port int, codec string, ok bool) {
	_, ip, port, codec, ok = u.ActiveCall()
	return
}

// CallStatus reports the last response of one dialog and, for a 2xx,
// its body — the way an MCVideo caller learns the SDP answer.
func (u *UAC) CallStatus(callID string) (status int, reason, contentType, body string, ok bool) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	d, ok := u.dialogs[callID]
	if !ok {
		return 0, "", "", "", false
	}
	return d.LastStatus, d.LastReason, d.AnswerContentType, d.AnswerBody, true
}

// ActiveCall is ActiveMedia with the dialog's Call-ID, so the media
// engine can look up the key material established for that call.
func (u *UAC) ActiveCall() (callID, ip string, port int, codec string, ok bool) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	for cid, d := range u.dialogs {
		if d.MediaIP != "" && d.MediaPort > 0 {
			return cid, d.MediaIP, d.MediaPort, d.Codec, true
		}
	}
	return "", "", 0, "", false
}

func (u *UAC) Snapshot() map[string]any {
	u.mu.RLock()
	defer u.mu.RUnlock()
	dlgs := make([]map[string]any, 0, len(u.dialogs))
	for cid, d := range u.dialogs {
		dlgs = append(dlgs, map[string]any{
			"call_id":     cid,
			"remote":      d.remoteURI,
			"priority":    d.priority,
			"state":       d.dlg.State().String(),
			"last_status": d.LastStatus,
			"last_reason": d.LastReason,
			"media_ip":    d.MediaIP,
			"media_port":  d.MediaPort,
			"codec":       d.Codec,
			"started_at":  d.StartedAt.Format(time.RFC3339),
			"released_by": d.ReleasedBy,
		})
	}
	return map[string]any{
		"sip_ua": map[string]any{
			"local_uri":     u.cfg.LocalURI,
			"dialog_count":  len(u.dialogs),
			"received_msgs": u.seen,
			"remote_byes":   u.remoteByes,
			"dialogs":       dlgs,
		},
	}
}

// dispatch is the SipTransport Handler — parses responses and drives
// the matching dialog. Requests (re-INVITE etc) are not expected in
// UAC-only mode and are logged + ignored.
func (u *UAC) dispatch(msg any, addr *net.UDPAddr) {
	u.mu.Lock()
	u.seen++
	u.mu.Unlock()

	if req, isReq := msg.(*sipstack.SipRequest); isReq {
		u.handleRequest(req, addr)
		return
	}
	resp, ok := msg.(*sipstack.SipResponse)
	if !ok {
		return
	}
	callID := resp.GetHeader("Call-ID")
	if callID == "" {
		return
	}
	// Record response status/reason under the UAC lock so Snapshot
	// can read them without a data race. The dialog FSM transitions
	// that follow are independently synchronised inside SipDialog.
	u.mu.Lock()
	d, ok := u.dialogs[callID]
	if ok {
		d.LastStatus = resp.StatusCode
		d.LastReason = resp.Reason
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			d.MediaIP, d.MediaPort, d.Codec = parseAudioAnswer(
				resp.GetHeader("Content-Type"), resp.Body)
			d.AnswerContentType, d.AnswerBody = resp.GetHeader("Content-Type"), resp.Body
		}
	}
	u.mu.Unlock()
	if !ok {
		return
	}
	switch {
	case resp.StatusCode >= 100 && resp.StatusCode < 200:
		d.dlg.OnProvisional(resp)
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		d.dlg.On2xx(resp)
		// UAC must ACK the 2xx final response (RFC 3261 §13.2.2.4).
		ack := d.dlg.CreateRequest("ACK")
		if ack != nil {
			_ = u.tr.SendMessage(ack, d.destAddr)
		}
	default:
		d.dlg.OnError(resp)
	}
}

// parseAudioAnswer extracts the negotiated remote media endpoint and codec
// from the successful RFC 3264 answer. Empty values mean the peer selected
// a pre-established/delayed media path or returned an invalid answer.
func parseAudioAnswer(contentType, body string) (string, int, string) {
	if !strings.Contains(strings.ToLower(contentType), "application/sdp") || body == "" {
		return "", 0, ""
	}
	answer, err := sdp.Parse([]byte(body))
	if err != nil {
		return "", 0, ""
	}
	for _, media := range answer.Media {
		if media.Type != "audio" || media.Port == 0 {
			continue
		}
		ip := ""
		if media.Connection != nil {
			ip = media.Connection.Address
		} else if answer.Connection != nil {
			ip = answer.Connection.Address
		}
		codec := ""
		if maps := media.Rtpmaps(); len(maps) > 0 {
			codec = maps[0].Encoding
		}
		return ip, media.Port, codec
	}
	return "", 0, ""
}
