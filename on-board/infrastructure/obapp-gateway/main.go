// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Production OB_APP reference gateway. It exposes the ERA FFFIS-7950 v1.0
// message API used by independent gateway conformance procedures and the
// resource-oriented v0.1 API used by the current railway applications.
package main

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type streamEvent struct {
	Name  string
	Body  any
	Close bool
}

type registration struct {
	Category string
	StaticID string
	Mode     string
}

type session struct {
	ID            string         `json:"sessionId"`
	Status        string         `json:"sessionStatus"`
	Originator    string         `json:"sessionOriginator"`
	Category      any            `json:"communicationCategory"`
	LocalAppIP    string         `json:"localAppIPAddress"`
	RemoteAddress string         `json:"remoteAddress"`
	Extra         map[string]any `json:"-"`
}

type gateway struct {
	mu sync.RWMutex

	opened        map[string]bool
	registered    map[string]registration
	streams       map[string]chan streamEvent
	sessions      map[string]map[string]*session
	subscriptions map[string]map[string]bool

	legacyRegs     map[string]json.RawMessage
	legacyStreams  map[string]chan streamEvent
	legacySessions map[string]json.RawMessage

	destIP string
}

func newGateway(destIP string) *gateway {
	return &gateway{
		opened:         make(map[string]bool),
		registered:     make(map[string]registration),
		streams:        make(map[string]chan streamEvent),
		sessions:       make(map[string]map[string]*session),
		subscriptions:  make(map[string]map[string]bool),
		legacyRegs:     make(map[string]json.RawMessage),
		legacyStreams:  make(map[string]chan streamEvent),
		legacySessions: make(map[string]json.RawMessage),
		destIP:         destIP,
	}
}

func uuid() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func readObject(r *http.Request) (map[string]any, error) {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		return nil, err
	}
	if body == nil {
		return nil, errors.New("JSON object required")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("single JSON object required")
	}
	return body, nil
}

func bodyString(body map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := body[key].(string); ok {
			return value
		}
	}
	return ""
}

func (g *gateway) push(appID string, event streamEvent) bool {
	g.mu.RLock()
	ch := g.streams[appID]
	g.mu.RUnlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- event:
		return true
	default:
		return false
	}
}

func writeSSE(w http.ResponseWriter, event streamEvent) error {
	data, err := json.Marshal(event.Body)
	if err != nil {
		return err
	}
	if event.Name != "" {
		if _, err = fmt.Fprintf(w, "event: %s\n", event.Name); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", data)
	return err
}

func (g *gateway) eventStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	appID := uuid()
	ch := make(chan streamEvent, 32)
	g.mu.Lock()
	g.opened[appID] = true
	g.streams[appID] = ch
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		if g.streams[appID] == ch {
			delete(g.streams, appID)
		}
		g.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = writeSSE(w, streamEvent{
		Name: "FRMCS_EVENT_STREAM_OPENING_ON-BOARD_FRMCS_ANSWER",
		Body: map[string]any{
			"messageName": "FRMCS_EVENT_STREAM_OPENING_ON-BOARD_FRMCS_ANSWER",
			"appOBId":     appID,
		},
	})
	flusher.Flush()

	keepalive := time.NewTicker(30 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case event := <-ch:
			if err := writeSSE(w, event); err != nil {
				return
			}
			flusher.Flush()
			if event.Close {
				return
			}
		case <-keepalive.C:
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (g *gateway) requireRegistration(w http.ResponseWriter, body map[string]any) (string, bool) {
	appID := bodyString(body, "appOBId")
	g.mu.RLock()
	_, ok := g.registered[appID]
	g.mu.RUnlock()
	if appID == "" || !ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"reqStatus": "notRegistered", "error": "local registration required"})
		return "", false
	}
	return appID, true
}

func (g *gateway) registration(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if bodyString(body, "messageName") != "FRMCS_LOCAL_REGISTRATION_APPLICATION_REQUEST" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown messageName"})
		return
	}
	appID := bodyString(body, "appOBId")
	category := bodyString(body, "appCategory", "applicationCategory")
	staticID := bodyString(body, "staticId", "applicationStaticId")
	if appID == "" || category == "" || staticID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "appOBId, appCategory and staticId required"})
		return
	}
	g.mu.Lock()
	opened := g.opened[appID] && g.streams[appID] != nil
	if opened {
		g.registered[appID] = registration{Category: category, StaticID: staticID,
			Mode: bodyString(body, "couplingMode")}
		g.sessions[appID] = make(map[string]*session)
		g.subscriptions[appID] = make(map[string]bool)
	}
	g.mu.Unlock()
	if !opened {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "event stream opening required"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messageName":      "FRMCS_LOCAL_REGISTRATION_ON-BOARD_FRMCS_ANSWER",
		"reqStatus":        "registered",
		"selectedObAppVer": "1.0",
	})
}

func (g *gateway) sessionStart(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r)
	if err != nil || bodyString(body, "messageName") != "FRMCS_SESSION_START_APPLICATION_REQUEST" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid session-start JSON required"})
		return
	}
	appID, ok := g.requireRegistration(w, body)
	if !ok {
		return
	}
	sid := uuid()
	s := &session{ID: sid, Status: "inProgress", Originator: "localApplication",
		Category:   body["communicationCategory"],
		LocalAppIP: bodyString(body, "localAppIPAddress")}
	if recipients, ok := body["recipientList"].([]any); ok && len(recipients) > 0 {
		if recipient, ok := recipients[0].(map[string]any); ok {
			s.RemoteAddress = bodyString(recipient, "remoteAddress")
			if s.Category == nil {
				s.Category = recipient["communicationCategory"]
			}
		}
	}
	g.mu.Lock()
	g.sessions[appID][sid] = s
	g.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"messageName": "FRMCS_SESSION_START_ON-BOARD_FRMCS_FIRST_ANSWER",
		"reqStatus":   "inProgress", "sessionId": sid,
	})
	time.AfterFunc(25*time.Millisecond, func() {
		g.mu.Lock()
		if current := g.sessions[appID][sid]; current != nil {
			current.Status = "established"
		}
		g.mu.Unlock()
		g.push(appID, streamEvent{
			Name: "FRMCS_SESSION_START_ON-BOARD_FRMCS_FINAL_ANSWER",
			Body: map[string]any{
				"messageName":             "FRMCS_SESSION_START_ON-BOARD_FRMCS_FINAL_ANSWER",
				"reqStatus":               "established",
				"sessionId":               sid,
				"localDestFRMCSIPAddress": g.destIP,
			},
		})
	})
}

func (g *gateway) sessionStatus(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r)
	if err != nil || bodyString(body, "messageName") != "FRMCS_SESSION_STATUS_APPLICATION_REQUEST" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid session-status JSON required"})
		return
	}
	appID, ok := g.requireRegistration(w, body)
	if !ok {
		return
	}
	g.mu.RLock()
	active := make([]*session, 0, len(g.sessions[appID]))
	for _, s := range g.sessions[appID] {
		active = append(active, s)
	}
	g.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"messageName": "FRMCS_SESSION_STATUS_ON-BOARD_FRMCS_ANSWER",
		"reqStatus":   "accepted", "activeSessionList": active,
	})
}

func (g *gateway) auxiliarySubscribe(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r)
	if err != nil || bodyString(body, "messageName") != "FRMCS_AUXILIARY_FUNCTION_SUBSCRIPTION_APPLICATION_REQUEST" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid subscription JSON required"})
		return
	}
	appID, ok := g.requireRegistration(w, body)
	if !ok {
		return
	}
	category := "communicationStatus"
	g.mu.Lock()
	g.subscriptions[appID][category] = true
	g.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"messageName": "FRMCS_AUXILIARY_FUNCTION_SUBSCRIPTION_ON-BOARD_FRMCS_ANSWER",
		"reqStatus":   "accepted",
		"auxFunctionStatList": []any{map[string]any{
			"auxiliaryFunctionCategory": category, "auxFunctionSubStatus": "active"}},
	})
	time.AfterFunc(25*time.Millisecond, func() { g.notifyAux(appID) })
}

func (g *gateway) notifyAux(appID string) bool {
	g.mu.RLock()
	subscribed := g.subscriptions[appID]["communicationStatus"]
	g.mu.RUnlock()
	if !subscribed {
		return false
	}
	return g.push(appID, streamEvent{
		Name: "FRMCS_AUXILIARY_FUNCTION_ON-BOARD_FRMCS_NOTIFICATION",
		Body: map[string]any{
			"messageName":      "FRMCS_AUXILIARY_FUNCTION_ON-BOARD_FRMCS_NOTIFICATION",
			"auxFunctionName":  "communicationStatus",
			"auxFunctionValue": map[string]string{"commStatValue": "available"},
		},
	})
}

func (g *gateway) auxiliaryUnsubscribe(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r)
	if err != nil || bodyString(body, "messageName") != "FRMCS_AUXILIARY_FUNCTION_UNSUBSCRIPTION_APPLICATION_REQUEST" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid unsubscription JSON required"})
		return
	}
	appID, ok := g.requireRegistration(w, body)
	if !ok {
		return
	}
	g.mu.Lock()
	delete(g.subscriptions[appID], "communicationStatus")
	g.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"messageName": "FRMCS_AUXILIARY_FUNCTION_UNSUBSCRIPTION_ON-BOARD_FRMCS_ANSWER",
		"reqStatus":   "accepted",
		"auxFunctionUnsubStatList": []any{map[string]any{
			"auxiliaryFunctionCategory": "communicationStatus",
			"auxFunctionUnsubStatus":    "successfullyUnsubscribed"}},
	})
}

func (g *gateway) incomingAnswer(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r)
	if err != nil || bodyString(body, "messageName") != "FRMCS_INCOMING_SESSION_START_APPLICATION_ANSWER" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid incoming-session answer required"})
		return
	}
	sid := bodyString(body, "sessionId")
	g.mu.Lock()
	found := false
	for _, sessions := range g.sessions {
		if sessions[sid] != nil {
			sessions[sid].Status = "established"
			found = true
		}
	}
	g.mu.Unlock()
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown session"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (g *gateway) sessionEnd(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r)
	if err != nil || bodyString(body, "messageName") != "FRMCS_SESSION_END_APPLICATION_REQUEST" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid session-end JSON required"})
		return
	}
	appID, ok := g.requireRegistration(w, body)
	if !ok {
		return
	}
	sid := bodyString(body, "sessionId")
	g.mu.Lock()
	_, found := g.sessions[appID][sid]
	delete(g.sessions[appID], sid)
	g.mu.Unlock()
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown session"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messageName": "FRMCS_SESSION_END_ON-BOARD_FRMCS_ANSWER",
		"reqStatus":   "accepted",
	})
}

func (g *gateway) deregistration(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r)
	if err != nil || bodyString(body, "messageName") != "FRMCS_LOCAL_DEREGISTRATION_APPLICATION_REQUEST" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid deregistration JSON required"})
		return
	}
	appID, ok := g.requireRegistration(w, body)
	if !ok {
		return
	}
	g.mu.Lock()
	delete(g.registered, appID)
	delete(g.sessions, appID)
	delete(g.subscriptions, appID)
	g.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"messageName": "FRMCS_LOCAL_DEREGISTRATION_ON-BOARD_FRMCS_ANSWER",
		"reqStatus":   "accepted",
	})
	g.push(appID, streamEvent{
		Name: "FRMCS_EVENT_STREAM_CLOSING_ON-BOARD_FRMCS_NOTIFICATION",
		Body: map[string]any{
			"messageName": "FRMCS_EVENT_STREAM_CLOSING_ON-BOARD_FRMCS_NOTIFICATION"},
		Close: true,
	})
}

func (g *gateway) routeV1(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	if r.Method == http.MethodGet && path == "/obapp/v1/eventstream" {
		g.eventStream(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	switch path {
	case "/obapp/v1/registration":
		g.registration(w, r)
	case "/obapp/v1/session-start":
		g.sessionStart(w, r)
	case "/obapp/v1/session-status":
		g.sessionStatus(w, r)
	case "/obapp/v1/auxiliary/subscribe":
		g.auxiliarySubscribe(w, r)
	case "/obapp/v1/auxiliary/unsubscribe":
		g.auxiliaryUnsubscribe(w, r)
	case "/obapp/v1/incoming-answer":
		g.incomingAnswer(w, r)
	case "/obapp/v1/session-end":
		g.sessionEnd(w, r)
	case "/obapp/v1/deregistration":
		g.deregistration(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown OB_APP feature"})
	}
}

// routeLegacy provides the resource-oriented v0.1 surface consumed by the
// current Go railway applications. Keeping it in this independent gateway
// makes the DUT useful beyond its v1.0 compatibility conformance profile.
func (g *gateway) routeLegacy(w http.ResponseWriter, r *http.Request) {
	base := "/obapp/v0.1"
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/obapp/versions":
		writeJSON(w, http.StatusOK, map[string]any{
			"supportedVersionsList": []string{"v0.1"}})
	case r.Method == http.MethodPost && path == base+"/registrations":
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil || !json.Valid(body) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad JSON"})
			return
		}
		did := uuid()
		g.mu.Lock()
		g.legacyRegs[did] = append(json.RawMessage(nil), body...)
		g.mu.Unlock()
		w.Header().Set("Location", base+"/registrations/"+did)
		writeJSON(w, http.StatusCreated, map[string]string{"dynamicId": did})
	case r.Method == http.MethodDelete && strings.HasPrefix(path, base+"/registrations/"):
		did := strings.TrimPrefix(path, base+"/registrations/")
		g.mu.Lock()
		delete(g.legacyRegs, did)
		ch := g.legacyStreams[did]
		delete(g.legacyStreams, did)
		g.mu.Unlock()
		if ch != nil {
			close(ch)
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && strings.HasPrefix(path, base+"/notifications/") && strings.HasSuffix(path, "/events"):
		did := strings.TrimSuffix(strings.TrimPrefix(path, base+"/notifications/"), "/events")
		g.legacyEventStream(w, r, did)
	case r.Method == http.MethodPost && strings.HasPrefix(path, base+"/sessions/"):
		did := strings.TrimPrefix(path, base+"/sessions/")
		g.mu.RLock()
		_, ok := g.legacyRegs[did]
		g.mu.RUnlock()
		if !ok {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "unregistered"})
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil || !json.Valid(body) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad JSON"})
			return
		}
		sid := uuid()
		g.mu.Lock()
		g.legacySessions[sid] = append(json.RawMessage(nil), body...)
		g.mu.Unlock()
		writeJSON(w, http.StatusCreated, map[string]string{"sessionId": sid})
		time.AfterFunc(25*time.Millisecond, func() {
			g.pushLegacy(did, map[string]any{
				"openSessionFinalAnswerNotif": map[string]any{
					"success": map[string]any{
						"sessionId":                sid,
						"nextHopIPAddress":         map[string]string{"v4": g.destIP},
						"destApplicationIPAddress": map[string]string{"v4": g.destIP},
					},
				},
			})
		})
	case r.Method == http.MethodGet && strings.HasPrefix(path, base+"/sessions/"):
		rest := strings.TrimPrefix(path, base+"/sessions/")
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) == 1 {
			writeJSON(w, http.StatusOK, []any{})
			return
		}
		g.mu.RLock()
		_, ok := g.legacySessions[parts[1]]
		g.mu.RUnlock()
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown session"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"sessionOriginator":        "localApplication",
			"communicationCategory":    "ext.reference",
			"remoteId":                 "frmcs:reference",
			"nextHopIPAddress":         map[string]string{"v4": g.destIP},
			"destApplicationIPAddress": map[string]string{"v4": g.destIP},
		})
	case r.Method == http.MethodDelete && strings.HasPrefix(path, base+"/sessions/"):
		rest := strings.TrimPrefix(path, base+"/sessions/")
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "session required"})
			return
		}
		g.mu.Lock()
		delete(g.legacySessions, parts[1])
		g.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPut && strings.HasPrefix(path, base+"/sessions/"):
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

func (g *gateway) legacyEventStream(w http.ResponseWriter, r *http.Request, did string) {
	g.mu.RLock()
	_, ok := g.legacyRegs[did]
	g.mu.RUnlock()
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "unregistered"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch := make(chan streamEvent, 32)
	g.mu.Lock()
	g.legacyStreams[did] = ch
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		if g.legacyStreams[did] == ch {
			delete(g.legacyStreams, did)
		}
		g.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	for {
		select {
		case event, open := <-ch:
			if !open {
				return
			}
			if err := writeSSE(w, event); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (g *gateway) pushLegacy(did string, body any) bool {
	g.mu.RLock()
	ch := g.legacyStreams[did]
	g.mu.RUnlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- streamEvent{Body: body}:
		return true
	default:
		return false
	}
}

func (g *gateway) route(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/obapp/v1") {
		g.routeV1(w, r)
		return
	}
	g.routeLegacy(w, r)
}

func (g *gateway) control(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	body, err := readObject(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	appID := bodyString(body, "appOBId")
	g.mu.RLock()
	_, registered := g.registered[appID]
	g.mu.RUnlock()
	if !registered {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "registered appOBId required"})
		return
	}
	switch r.URL.Path {
	case "/incoming/start":
		sid := uuid()
		s := &session{ID: sid, Status: "inProgress", Originator: "remoteApplication",
			Category:      body["communicationCategory"],
			RemoteAddress: bodyString(body, "remoteAddress")}
		g.mu.Lock()
		g.sessions[appID][sid] = s
		g.mu.Unlock()
		g.push(appID, streamEvent{
			Name: "FRMCS_INCOMING_SESSION_START_ON-BOARD_FRMCS_REQUEST",
			Body: map[string]any{
				"messageName":   "FRMCS_INCOMING_SESSION_START_ON-BOARD_FRMCS_REQUEST",
				"remoteAddress": s.RemoteAddress, "communicationCategory": s.Category,
				"sessionId": sid, "localDestFRMCSIPAddress": g.destIP,
			},
		})
		writeJSON(w, http.StatusCreated, map[string]string{"sessionId": sid})
	case "/incoming/end":
		sid := bodyString(body, "sessionId")
		g.mu.Lock()
		_, found := g.sessions[appID][sid]
		delete(g.sessions[appID], sid)
		g.mu.Unlock()
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown session"})
			return
		}
		g.push(appID, streamEvent{
			Name: "FRMCS_INCOMING_SESSION_END_ON-BOARD_FRMCS_NOTIFICATION",
			Body: map[string]any{
				"messageName": "FRMCS_INCOMING_SESSION_END_ON-BOARD_FRMCS_NOTIFICATION",
				"sessionId":   sid,
			},
		})
		w.WriteHeader(http.StatusNoContent)
	case "/aux/notify":
		if !g.notifyAux(appID) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "not subscribed"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown control action"})
	}
}

func loadClientCAs(path string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("client CA contained no certificates")
	}
	return pool, nil
}

func main() {
	listen := flag.String("listen", "127.0.0.1:9443", "OB_APP TLS listen address")
	control := flag.String("control", "127.0.0.1:9080", "loopback test/control address")
	cert := flag.String("server-cert", "", "server certificate PEM")
	key := flag.String("server-key", "", "server private key PEM")
	clientCA := flag.String("client-ca", "", "trusted client CA PEM")
	destIP := flag.String("dest-ip", "127.0.0.1", "user-plane destination address")
	flag.Parse()
	if *cert == "" || *key == "" || *clientCA == "" {
		log.Fatal("-server-cert, -server-key and -client-ca are required")
	}
	pool, err := loadClientCAs(*clientCA)
	if err != nil {
		log.Fatalf("client CA: %v", err)
	}
	g := newGateway(*destIP)
	tlsServer := &http.Server{
		Addr:    *listen,
		Handler: http.HandlerFunc(g.route),
		TLSConfig: &tls.Config{
			ClientCAs:  pool,
			ClientAuth: tls.RequireAndVerifyClientCert,
			MinVersion: tls.VersionTLS13,
			NextProtos: []string{"h2", "http/1.1"},
		},
		ReadHeaderTimeout: 10 * time.Second,
	}
	controlServer := &http.Server{
		Addr:              *control,
		Handler:           http.HandlerFunc(g.control),
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 2)
	go func() {
		log.Printf("OB_APP control listening on http://%s", *control)
		errCh <- controlServer.ListenAndServe()
	}()
	go func() {
		log.Printf("OB_APP gateway listening on https://%s (TLS 1.3, h2)", *listen)
		errCh <- tlsServer.ListenAndServeTLS(*cert, *key)
	}()
	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
