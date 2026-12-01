// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package mcpttsrv

import (
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

func (p *profileController) handlePublish(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) {
	if !hasMCPTTService(req) || !strings.EqualFold(req.GetHeader("Event"), "presence") {
		respondDetailed(rt, req, addr, 403, "Forbidden", "", nil)
		return
	}
	parts, err := decodeMIME(req.GetHeader("Content-Type"), req.Body)
	if err != nil {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	infoDoc, err1 := inspectXML(firstPart(parts, "application/vnd.3gpp.mcptt-info+xml"))
	presence, err2 := inspectXML(firstPart(parts, "application/pidf+xml"))
	if err1 != nil || err2 != nil {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	user := infoDoc.firstText("mcptt-request-uri")
	entity := presence.firstAttr("presence", "entity")
	if user == "" {
		user = entity
	}
	if user == "" || (entity != "" && entity != user) {
		respondDetailed(rt, req, addr, 403, "Forbidden", "", nil)
		return
	}
	expires := req.GetHeader("Expires")
	if expires == "" {
		expires = maxSIPExpires
	}
	if expires != "0" && expires != maxSIPExpires {
		respondDetailed(rt, req, addr, 423, "Interval Too Brief", "", map[string]string{
			"Min-Expires": maxSIPExpires,
		})
		return
	}
	affiliations := presence.attrValues("affiliation", "group")
	aliases := presence.attrValues("functionalAlias", "functionalAliasID")
	p.mu.Lock()
	switch {
	case len(affiliations) > 0:
		for _, group := range affiliations {
			if expires == "0" {
				p.groups.Deaffiliate(mcxid.MCServiceID(user), mcxid.MCServiceGroupID(group))
			} else {
				p.groups.Affiliate(mcxid.MCServiceID(user), mcxid.MCServiceGroupID(group))
			}
		}
		action := "affiliated"
		if expires == "0" {
			action = "de-affiliated"
		}
		p.recordLocked("clause-9", action, map[string]any{
			"mcpttId": user, "groups": affiliations,
		})
	case len(aliases) > 0:
		for _, alias := range aliases {
			if expires == "0" {
				holder, resolved := p.groups.Resolve(alias)
				if resolved && holder == mcxid.MCServiceID(user) {
					p.groups.UnbindAlias(mcxid.FunctionalAlias(alias))
				}
			} else {
				p.groups.BindAlias(mcxid.FunctionalAlias(alias), mcxid.MCServiceID(user))
			}
		}
		action := "functional-alias-activated"
		if expires == "0" {
			action = "functional-alias-deactivated"
		}
		p.recordLocked("clause-9A", action, map[string]any{
			"mcpttId": user, "aliases": aliases,
		})
	default:
		p.mu.Unlock()
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	p.mu.Unlock()
	respondDetailed(rt, req, addr, 200, "OK", "", map[string]string{"Expires": expires})
}

func (p *profileController) handleSubscribe(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) {
	if !hasMCPTTService(req) || !strings.EqualFold(req.GetHeader("Event"), "presence") {
		respondDetailed(rt, req, addr, 489, "Bad Event", "", nil)
		return
	}
	parts, err := decodeMIME(req.GetHeader("Content-Type"), req.Body)
	if err != nil {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	infoDoc, err := inspectXML(firstPart(parts, "application/vnd.3gpp.mcptt-info+xml"))
	if err != nil {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	target := infoDoc.firstText("mcptt-request-uri")
	requestType := infoDoc.firstText("request-type")
	if requestType == "" {
		requestType = infoDoc.firstText("req-type")
	}
	if target == "" {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	expires := req.GetHeader("Expires")
	if expires == "" {
		expires = "0"
	}
	aliasQuery := strings.Contains(strings.ToLower(requestType), "alias")
	body := p.affiliationPIDF(target)
	if aliasQuery {
		body = p.aliasPIDF(target)
	}
	respondDetailed(rt, req, addr, 200, "OK", "", map[string]string{"Expires": expires})
	p.sendNotification(rt, req, addr, body, expires)
	p.mu.Lock()
	p.recordLocked("clauses-9-and-9A", "status-notified", map[string]any{
		"target": target, "functionalAlias": aliasQuery,
	})
	p.mu.Unlock()
}

func (p *profileController) affiliationPIDF(user string) string {
	groups := p.groups.Groups(mcxid.MCServiceID(user))
	var body strings.Builder
	fmt.Fprintf(&body, "<?xml version=\"1.0\"?><presence xmlns=\"urn:ietf:params:xml:ns:pidf\" xmlns:mcptt=\"urn:3gpp:ns:mcpttPresInfo:1.0\" entity=\"%s\"><tuple id=\"mcptt-status\"><status>", xmlEscape(user))
	for _, group := range groups {
		fmt.Fprintf(&body, "<mcptt:affiliation group=\"%s\" status=\"affiliated\"/>", xmlEscape(string(group)))
	}
	body.WriteString("</status></tuple></presence>")
	return body.String()
}

func (p *profileController) aliasPIDF(user string) string {
	aliases := p.groups.AliasesFor(mcxid.MCServiceID(user))
	var body strings.Builder
	fmt.Fprintf(&body, "<?xml version=\"1.0\"?><presence xmlns=\"urn:ietf:params:xml:ns:pidf\" xmlns:fa=\"urn:3gpp:ns:mcpttPresInfoFA:1.0\" entity=\"%s\"><tuple id=\"mcptt-status\"><status>", xmlEscape(user))
	for _, alias := range aliases {
		fmt.Fprintf(&body, "<fa:functionalAlias functionalAliasID=\"%s\" status=\"activated\"/>", xmlEscape(string(alias)))
	}
	body.WriteString("</status></tuple></presence>")
	return body.String()
}

func (p *profileController) handleMessage(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr) {
	if !hasMCPTTService(req) {
		respondDetailed(rt, req, addr, 403, "Forbidden", "", nil)
		return
	}
	parts, err := decodeMIME(req.GetHeader("Content-Type"), req.Body)
	if err != nil {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	if regroup := firstPart(parts, "application/vnd.3gpp.mcptt-regroup+xml"); len(regroup) > 0 {
		p.handleRegroup(rt, req, addr, regroup)
		return
	}
	infoDoc, err := inspectXML(firstPart(parts, "application/vnd.3gpp.mcptt-info+xml"))
	if err != nil || infoDoc.firstText("alert-ind") == "" {
		respondDetailed(rt, req, addr, 415, "Unsupported Media Type", "", nil)
		return
	}
	p.handleEmergencyAlert(rt, req, addr, infoDoc)
}

func (p *profileController) handleEmergencyAlert(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr, doc xmlInspection) {
	group := doc.firstText("mcptt-request-uri")
	clientID := doc.firstText("mcptt-client-id")
	alertValue := strings.EqualFold(doc.firstText("alert-ind"), "true")
	originator := extractURI(req.GetHeader("P-Asserted-Identity"))
	if originator == "" {
		originator = extractURI(req.GetHeader("From"))
	}
	if iwfHookRef != nil && originator == iwfHookRef.psi && doc.firstText("mcptt-calling-user-id") != "" {
		// From the IWF on behalf of a user homed in it (TS 29.379 12.1.1
		// items 8 and 10): the originator is <mcptt-calling-user-id>, the
		// P-Asserted-Identity is the IWF's PSI and there is no MCPTT client
		// (the LMR terminal is identified through the IWF instead).
		originator = doc.firstText("mcptt-calling-user-id")
		if clientID == "" {
			clientID = "iwf:" + iwfHookRef.psi
		}
		rt.Log.Printf("SIP MESSAGE emergency alert from the IWF on behalf of %s", originator)
	}
	if group == "" || originator == "" || clientID == "" {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	p.mu.Lock()
	key := alertKey(group, originator)
	if alertValue {
		p.groups.Affiliate(mcxid.MCServiceID(originator), mcxid.MCServiceGroupID(group))
		p.alerts[key] = &emergencyAlert{
			Group:      group,
			Originator: originator,
			ClientID:   clientID,
			Active:     true,
			UpdatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		}
		p.groupEmergency[group] = true
		p.recordLocked("clause-12.1.1.1", "emergency-alert-initiated", map[string]any{
			"group": group, "originator": originator, "implicitAffiliation": true,
		})
	} else {
		cancelOrigin := doc.firstText("originated-by")
		if cancelOrigin == "" {
			cancelOrigin = originator
		}
		if alert := p.alerts[alertKey(group, cancelOrigin)]; alert != nil {
			alert.Active = false
			alert.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
		active := false
		for _, alert := range p.alerts {
			if alert.Group == group && alert.Active {
				active = true
				break
			}
		}
		p.groupEmergency[group] = active
		p.recordLocked("clause-12.1.1.2", "emergency-alert-cancelled", map[string]any{
			"group": group, "originator": cancelOrigin,
		})
	}
	p.mu.Unlock()
	respondDetailed(rt, req, addr, 200, "OK", "", nil)
	ack := fmt.Sprintf("<?xml version=\"1.0\"?><mcpttinfo xmlns=\"urn:3gpp:ns:mcpttInfo:1.0\"><mcptt-Params><mcptt-request-uri>%s</mcptt-request-uri><mcptt-client-id>%s</mcptt-client-id><alert-ind>%t</alert-ind><alert-ind-rcvd>true</alert-ind-rcvd></mcptt-Params></mcpttinfo>", xmlEscape(group), xmlEscape(clientID), alertValue)
	p.sendOutOfDialog(rt, req, addr, "MESSAGE", "application/vnd.3gpp.mcptt-info+xml", ack, nil)
}

func (p *profileController) handleRegroup(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr, body []byte) {
	doc, err := inspectXML(body)
	if err != nil {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	action := strings.ToLower(doc.firstText("regroup-action"))
	temporary := doc.firstText("mcptt-regroup-uri")
	preconfigured := doc.firstText("preconfigured-group")
	constituents := uniqueStrings(doc.textValues("group"))
	users := uniqueStrings(doc.textValues("user"))
	if temporary == "" || (action != "create" && action != "remove") {
		respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
		return
	}
	p.mu.Lock()
	switch action {
	case "create":
		if preconfigured == "" || (len(constituents) == 0) == (len(users) == 0) {
			p.mu.Unlock()
			respondDetailed(rt, req, addr, 400, "Bad Request", "", nil)
			return
		}
		if old := p.regroups[temporary]; old != nil && old.State == "active" {
			p.mu.Unlock()
			respondDetailed(rt, req, addr, 409, "Conflict", "", nil)
			return
		}
		memberSet := map[string]bool{}
		for _, user := range users {
			memberSet[user] = true
		}
		for _, group := range constituents {
			for _, member := range p.groups.Members(mcxid.MCServiceGroupID(group)) {
				memberSet[string(member)] = true
			}
		}
		users = users[:0]
		for user := range memberSet {
			users = append(users, user)
		}
		sort.Strings(users)
		for _, user := range users {
			p.groups.Affiliate(mcxid.MCServiceID(user), mcxid.MCServiceGroupID(temporary))
		}
		p.regroups[temporary] = &regroupState{
			TemporaryGroup:     temporary,
			PreconfiguredGroup: preconfigured,
			ConstituentGroups:  constituents,
			Users:              append([]string(nil), users...),
			State:              "active",
			UpdatedAt:          time.Now().UTC().Format(time.RFC3339Nano),
		}
		p.recordLocked("clause-16", "regroup-created", map[string]any{
			"temporaryGroup":    temporary,
			"users":             len(users),
			"constituentGroups": constituents,
		})
	case "remove":
		state := p.regroups[temporary]
		if state == nil || state.State != "active" {
			p.mu.Unlock()
			respondDetailed(rt, req, addr, 404, "Not Found", "", nil)
			return
		}
		if p.groupEmergency[temporary] {
			p.mu.Unlock()
			respondDetailed(rt, req, addr, 403, "Forbidden", "", map[string]string{
				"Warning": "399 " + cfg.WarnAgent + " \"169 user is not authorised to remove regroup in an emergency\"",
			})
			return
		}
		for _, user := range state.Users {
			p.groups.Deaffiliate(mcxid.MCServiceID(user), mcxid.MCServiceGroupID(temporary))
		}
		state.State = "removed"
		state.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		p.recordLocked("clause-16", "regroup-removed", map[string]any{
			"temporaryGroup": temporary,
		})
	}
	p.mu.Unlock()
	respondDetailed(rt, req, addr, 200, "OK", "", nil)
	p.sendOutOfDialog(rt, req, addr, "MESSAGE", "application/vnd.3gpp.mcptt-regroup+xml", string(body), nil)
}

func (p *profileController) sendNotification(rt *Runtime, req *sipstack.SipRequest, addr *net.UDPAddr, body, expires string) {
	state := "terminated;reason=timeout"
	if expires != "0" {
		state = "active;expires=" + expires
	}
	p.sendOutOfDialog(rt, req, addr, "NOTIFY", "application/pidf+xml", body, map[string]string{
		"Event":              "presence",
		"Subscription-State": state,
	})
}

func (p *profileController) sendOutOfDialog(rt *Runtime, incoming *sipstack.SipRequest, addr *net.UDPAddr, method, contentType, body string, extra map[string]string) {
	request := &sipstack.SipRequest{
		SipMessage: sipstack.SipMessage{Headers: map[string][]string{}, Body: body},
		Method:     method,
		RequestURI: extractURI(incoming.GetHeader("From")),
	}
	request.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bKprofile%s", cfg.SIPHost, cfg.SIPPort, safeToken(incoming.GetHeader("Call-ID"))))
	request.SetHeader("Max-Forwards", "70")
	request.SetHeader("From", "<"+p.serviceURI+">;tag=srv")
	request.SetHeader("To", incoming.GetHeader("From"))
	request.SetHeader("Call-ID", incoming.GetHeader("Call-ID"))
	request.SetHeader("CSeq", "1 "+method)
	request.SetHeader("Contact", "<"+p.serviceURI+">;+g.3gpp.mcptt")
	request.SetHeader("P-Asserted-Service", mcpttICSI)
	request.SetHeader("Content-Type", contentType)
	request.SetHeader("Content-Length", strconv.Itoa(len(body)))
	for key, value := range extra {
		request.SetHeader(key, value)
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		rt.Log.Printf("TS24.379 %s dial: %v", method, err)
		return
	}
	defer conn.Close()
	if _, err := conn.Write(request.Serialize()); err != nil {
		rt.Log.Printf("TS24.379 %s send: %v", method, err)
	}
}

func hasMCPTTService(req *sipstack.SipRequest) bool {
	return strings.Contains(req.GetHeader("P-Asserted-Service"), mcpttICSI) ||
		strings.Contains(req.GetHeader("P-Preferred-Service"), mcpttICSI)
}
