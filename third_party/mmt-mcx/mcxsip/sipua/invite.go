// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sipua

import (
	"crypto/rand"
	"fmt"
	"github.com/makemytechnology/mmt-mcx/sdp"
	"net"
	"strconv"
	"time"

	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

// InviteParams describes a single outbound call.
type InviteParams struct {
	// RemoteURI is the callee (e.g. "sip:rec-responder@frmcs.example.com").
	RemoteURI string
	// DestIP is the IP address to send UDP to — normally the
	// destApplicationIPAddress returned in the OB_APP session's
	// openSessionFinalAnswerNotif Success (FFFIS §9.11.1.9.2).
	DestIP net.IP
	// Priority controls the Resource-Priority header per TS 24.379.
	Priority Priority
	// Subject, if set, is placed in the SIP Subject header for HMI
	// / log readability. Optional.
	Subject string
	// MediaIP / MediaPort describe the local RTP endpoint the caller
	// will receive audio on. When MediaPort > 0 the INVITE carries an
	// SDP offer (RFC 3264) for one AMR-WB audio stream (TS 26.171 /
	// MCPTT), so the answerer can steer port-exact QoS at the SDF
	// level. MediaPort 0 keeps the legacy bodyless delayed-offer
	// INVITE. MediaIP defaults to Config.LocalHost when nil.
	MediaIP   net.IP
	MediaPort int
	// KeyMgmt, when set, is the MIKEY-SAKKE I_MESSAGE carried as a
	// session-level a=key-mgmt:mikey attribute of the SDP offer
	// (TS 24.379 §6.2.1 item 4, RFC 4567 §3.1). It requires an offer
	// (MediaPort > 0); a bodyless INVITE cannot carry it.
	KeyMgmt []byte
	// Body / ContentType, when set, carry a caller-built body (for
	// example the multipart of an MCVideo INVITE: mcvideo-info,
	// resource list and the TS 24.281 §6.2.1 SDP offer) instead of the
	// audio offer built from MediaPort.
	Body        []byte
	ContentType string
	// Headers are added verbatim (Accept-Contact, P-Preferred-Service,
	// Answer-Mode, …); ContactParams is appended to the Contact URI's
	// angle brackets (feature tags, RFC 3840).
	Headers       map[string][]string
	ContactParams string
	// NoResourcePriority omits the MCPTT Resource-Priority header
	// (TS 24.379 §6.2.8 is MCPTT-specific; MCVideo INVITEs do not carry it).
	NoResourcePriority bool
}

// Invite sends an INVITE and returns the tracked dialog's Call-ID.
// The response (provisional / 200 / error) arrives asynchronously on
// the UAC's dispatch; callers poll Snapshot or register their own
// hook via /status to observe state.
func (u *UAC) Invite(p InviteParams) (callID string, err error) {
	if p.RemoteURI == "" {
		return "", fmt.Errorf("sipua: RemoteURI required")
	}
	if p.DestIP == nil {
		return "", fmt.Errorf("sipua: DestIP required")
	}
	if len(p.KeyMgmt) > 0 && p.MediaPort <= 0 {
		return "", fmt.Errorf("sipua: KeyMgmt requires an SDP offer (MediaPort > 0)")
	}
	localTag := randTag()
	callID = randCallID()

	dlg := sipstack.NewDialog(callID, u.cfg.LocalURI, p.RemoteURI, localTag)
	u.dm.Add(dlg)

	destAddr := &net.UDPAddr{IP: p.DestIP, Port: u.cfg.IMSSipPort}

	req := buildInvite(u.cfg, callID, localTag, p)
	if req == nil {
		return "", fmt.Errorf("sipua: cannot build INVITE offer with the supplied key management data")
	}
	// Track before sending: a loopback/edge IMS can return a 100/200 response
	// before SendMessage returns. Registering afterward loses that response
	// and leaves the dialog stuck in its initial state.
	u.mu.Lock()
	u.dialogs[callID] = &trackedDialog{
		dlg:       dlg,
		destAddr:  destAddr,
		remoteURI: p.RemoteURI,
		priority:  p.Priority,
		StartedAt: time.Now().UTC(),
	}
	u.mu.Unlock()
	if err := u.tr.SendMessage(req, destAddr); err != nil {
		u.mu.Lock()
		delete(u.dialogs, callID)
		u.mu.Unlock()
		return "", fmt.Errorf("sipua: send INVITE: %w", err)
	}
	return callID, nil
}

// Bye terminates an active call identified by call-ID.
func (u *UAC) Bye(callID string) error {
	u.mu.Lock()
	d, ok := u.dialogs[callID]
	u.mu.Unlock()
	if !ok {
		return fmt.Errorf("sipua: unknown callID %q", callID)
	}
	bye := d.dlg.CreateRequest("BYE")
	if bye == nil {
		return fmt.Errorf("sipua: dialog in state %s cannot BYE", d.dlg.State())
	}
	if err := u.tr.SendMessage(bye, d.destAddr); err != nil {
		return err
	}
	d.dlg.Terminate()
	u.mu.Lock()
	delete(u.dialogs, callID)
	u.mu.Unlock()
	return nil
}

// buildInvite constructs the INVITE message with the minimum set of
// headers required by RFC 3261 §8.1.1 + the MCPTT Resource-Priority
// header (TS 24.379 §6.2.8).
func buildInvite(cfg Config, callID, localTag string, p InviteParams) *sipstack.SipRequest {
	req := &sipstack.SipRequest{
		Method:     "INVITE",
		RequestURI: p.RemoteURI,
	}
	req.Headers = make(map[string][]string)
	via := fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bK%s",
		cfg.LocalHost, cfg.LocalPort, randBranch())
	req.SetHeader("Via", via)
	req.SetHeader("Max-Forwards", "70")
	req.SetHeader("From", fmt.Sprintf("<%s>;tag=%s", cfg.LocalURI, localTag))
	req.SetHeader("To", fmt.Sprintf("<%s>", p.RemoteURI))
	req.SetHeader("Call-ID", callID)
	req.SetHeader("CSeq", "1 INVITE")
	req.SetHeader("Contact", fmt.Sprintf("<sip:%s@%s:%d>%s",
		userOnly(cfg.LocalURI), cfg.LocalHost, cfg.LocalPort, p.ContactParams))
	req.SetHeader("User-Agent", cfg.UserAgent)
	if !p.NoResourcePriority {
		req.SetHeader("Resource-Priority", p.Priority.ResourcePriorityTag())
	}
	if p.Subject != "" {
		req.SetHeader("Subject", p.Subject)
	}
	for name, vals := range p.Headers {
		for _, v := range vals {
			req.AddHeader(name, v, false)
		}
	}
	if len(p.Body) > 0 {
		req.SetHeader("Content-Type", p.ContentType)
		req.Body = string(p.Body)
		req.SetHeader("Content-Length", strconv.Itoa(len(p.Body)))
		return req
	}
	// SDP offer (RFC 3264 §5) when a media port is provided — one
	// AMR-WB audio stream so the answerer (VAS) can bind port-exact
	// QoS. Absent ⇒ legacy bodyless delayed-offer INVITE.
	if p.MediaPort > 0 {
		mediaIP := p.MediaIP
		if mediaIP == nil {
			mediaIP = net.ParseIP(cfg.LocalHost)
		}
		var session []sdp.Attribute
		if len(p.KeyMgmt) > 0 {
			attr, err := sdp.KeyMgmtMikey(p.KeyMgmt)
			if err != nil {
				return nil
			}
			session = append(session, attr)
		}
		offer := buildAudioOffer(userOnly(cfg.LocalURI), mediaIP, p.MediaPort, session)
		req.SetHeader("Content-Type", "application/sdp")
		req.Body = string(offer)
		req.SetHeader("Content-Length", strconv.Itoa(len(offer)))
	} else {
		req.SetHeader("Content-Length", "0")
	}
	return req
}

// AudioOffer builds the one-stream AMR-WB SDP offer the UAC would
// send for MediaPort, with the optional MIKEY-SAKKE I_MESSAGE as the
// session-level a=key-mgmt:mikey attribute (TS 24.379 §6.2.1 item 4,
// RFC 4567 §3.1), for callers that wrap it in a multipart body.
func (u *UAC) AudioOffer(mediaIP net.IP, mediaPort int, keyMgmt []byte) ([]byte, error) {
	if mediaPort <= 0 {
		return nil, fmt.Errorf("sipua: AudioOffer needs a media port")
	}
	if mediaIP == nil {
		mediaIP = net.ParseIP(u.cfg.LocalHost)
	}
	var session []sdp.Attribute
	if len(keyMgmt) > 0 {
		attr, err := sdp.KeyMgmtMikey(keyMgmt)
		if err != nil {
			return nil, err
		}
		session = append(session, attr)
	}
	return buildAudioOffer(userOnly(u.cfg.LocalURI), mediaIP, mediaPort, session), nil
}

// userOnly returns the user part of "sip:user@host" or the whole
// string if no "@".
func userOnly(uri string) string {
	// strip scheme
	if i := indexOf(uri, ":"); i >= 0 {
		uri = uri[i+1:]
	}
	if i := indexOf(uri, "@"); i >= 0 {
		return uri[:i]
	}
	return uri
}

func indexOf(s, sep string) int {
	for i := 0; i+len(sep) <= len(s); i++ {
		if s[i:i+len(sep)] == sep {
			return i
		}
	}
	return -1
}

// randTag / randBranch / randCallID — 8/12/16-hex tokens. Good enough
// for dialog uniqueness in a single-UE scope.
func randTag() string    { return randHex(8) }
func randBranch() string { return randHex(12) }
func randCallID() string { return randHex(16) + "@ob" }

func randHex(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := rand.Read(b); err != nil {
		// Extremely unlikely. Fallback to deterministic counter.
		return "deadbeef"
	}
	out := make([]byte, n)
	const hexd = "0123456789abcdef"
	for i := range out {
		nibble := b[i/2] >> uint(4*(1-(i%2))) & 0x0F
		out[i] = hexd[nibble]
	}
	return string(out)
}
