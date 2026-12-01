// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// services.go — the client side of the optional MCPTT services of
// 3GPP TS 24.379 (private call 11.1.2 / 11.1.1.2.1.1, ambient listening
// 11.1.6.2.1.1, broadcast group call 6.2.8.2): the INVITE carries the
// application/vnd.3gpp.mcptt-info+xml body, the application/resource-
// lists+xml body naming the invited user, the g.3gpp.mcptt and
// g.3gpp.icsi-ref feature tags in Contact, the two Accept-Contact
// header fields, the ICSI in P-Preferred-Service, the Answer-Mode
// (private) or Priv-Answer-Mode Auto (ambient), with the SDP offer
// (and its MIKEY-SAKKE I_MESSAGE) as the last body part.
package mcpttcli

import (
	"errors"
	"fmt"
	"net"

	"github.com/makemytechnology/mmt-mcx/mcptt"
	"github.com/makemytechnology/mmt-mcx/mcxsip/sipua"
)

// participatingPSI is the public service identity of the participating
// MCPTT function that private and ambient listening calls are
// addressed to (TS 24.379 11.1.1.2.1.1 item 1).

// ValidateCallKind checks the /call request fields.
func ValidateCallKind(kind, answerMode string) error {
	switch kind {
	case "":
		if answerMode != "" {
			return errors.New("answer_mode applies to kind private only")
		}
		return nil
	case "private":
		switch answerMode {
		case "", mcptt.AnswerModeAuto, mcptt.AnswerModeManual:
			return nil
		}
		return errors.New("answer_mode must be Auto or Manual (RFC 5373; TS 24.379 11.1.1.2.1.1 item 14)")
	case "ambient-listening", "broadcast":
		if answerMode != "" {
			return errors.New("answer_mode applies to kind private only")
		}
		return nil
	}
	return errors.New("kind must be private, ambient-listening or broadcast")
}

// ComposeServiceInvite fills the INVITE parameters for the requested
// optional service: bodies, headers, Contact feature tags and the
// Request-URI (the participating function's PSI for private and
// ambient listening calls).
func ComposeServiceInvite(ua *sipua.UAC, params *sipua.InviteParams, recipient, kind, answerMode string, mediaIP net.IP, mediaPort int, keyMgmt []byte) error {
	offer, err := ua.AudioOffer(mediaIP, mediaPort, keyMgmt)
	if err != nil {
		return err
	}
	headers := map[string][]string{
		"Accept-Contact":      {mcptt.AcceptContactMCPTT, mcptt.AcceptContactICSI},
		"P-Preferred-Service": {mcptt.ICSI},
	}
	var info *mcptt.Info
	var parts []mcptt.Part
	switch kind {
	case "private":
		info = &mcptt.Info{SessionType: mcptt.SessionPrivate}
		rl, err := mcptt.MarshalResourceList([]string{recipient})
		if err != nil {
			return err
		}
		parts = append(parts, mcptt.Part{ContentType: mcptt.MIMEResourceLists, Data: rl})
		if answerMode != "" {
			headers["Answer-Mode"] = []string{answerMode}
		}
		params.RemoteURI = cfg.ParticipatingPSI
	case "ambient-listening":
		// Locally initiated: this client is the listened-to user and the
		// invited user listens (11.1.6.2.1.1 items 7-9, 14).
		info = &mcptt.Info{SessionType: mcptt.SessionAmbientListening, AmbientListeningType: mcptt.AmbientLocalInit}
		rl, err := mcptt.MarshalResourceList([]string{recipient})
		if err != nil {
			return err
		}
		parts = append(parts, mcptt.Part{ContentType: mcptt.MIMEResourceLists, Data: rl})
		headers["Priv-Answer-Mode"] = []string{mcptt.AnswerModeAuto}
		params.RemoteURI = cfg.ParticipatingPSI
	case "broadcast":
		t := true
		info = &mcptt.Info{SessionType: mcptt.SessionPrearranged, RequestURI: recipient, BroadcastInd: &t}
	default:
		return fmt.Errorf("unknown call kind %q", kind)
	}
	if params.RemoteURI == "" {
		return errors.New("-" + cfg.Prefix + "-participating-psi is required for private and ambient listening calls (11.1.1.2.1.1 item 1)")
	}
	infoXML, err := info.Marshal()
	if err != nil {
		return err
	}
	parts = append([]mcptt.Part{{ContentType: mcptt.MIMEInfo, Data: infoXML}}, parts...)
	parts = append(parts, mcptt.Part{ContentType: mcptt.MIMESDP, Data: offer})
	ct, body, err := mcptt.JoinBodies(parts, "mcptt-"+kind)
	if err != nil {
		return err
	}
	params.Body, params.ContentType, params.Headers = body, ct, headers
	params.ContactParams = mcptt.ContactFeatureParams
	params.KeyMgmt = nil // carried inside the SDP part of the body
	return nil
}
