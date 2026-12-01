// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset026"
)

// ETCSRuntime applies complete inputs transactionally to the deterministic
// Subset-026 reference engine. It is an integration/interoperability surface,
// not a SIL EVC or a substitute for odometry and braking supervision.
type ETCSRuntime struct {
	mu        sync.RWMutex
	engine    *subset026.ReferenceEngine
	assembler *subset026.BaliseGroupAssembler

	radioMessages    uint64
	baliseTelegrams  uint64
	baliseGroups     uint64
	loopMessages     uint64
	semanticErrors   uint64
	lastSemanticTime time.Time
	lastError        string
}

func newETCSRuntime() *ETCSRuntime {
	return &ETCSRuntime{
		engine:    subset026.NewReferenceEngine(),
		assembler: subset026.NewBaliseGroupAssembler(),
	}
}

func (e *ETCSRuntime) failLocked(err error) error {
	e.semanticErrors++
	e.lastSemanticTime = time.Now().UTC()
	e.lastError = err.Error()
	return err
}

func (e *ETCSRuntime) commitLocked(next *subset026.ReferenceEngine) {
	e.engine = next
	e.lastSemanticTime = time.Now().UTC()
	e.lastError = ""
}

func (e *ETCSRuntime) ApplyRadio(message subset026.Message) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := e.engine.Clone()
	for _, packet := range message.Packets {
		if err := next.ApplyPacket(packet, subset026.MediaRBC); err != nil {
			return e.failLocked(fmt.Errorf("radio message %d packet %d: %w", message.ID, packet.ID, err))
		}
	}
	e.commitLocked(next)
	e.radioMessages++
	return nil
}

func (e *ETCSRuntime) ApplyBalise(telegram subset026.BaliseTelegram) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	group, err := e.assembler.Add(telegram)
	if err != nil {
		return false, e.failLocked(err)
	}
	e.baliseTelegrams++
	if group == nil {
		e.lastSemanticTime = time.Now().UTC()
		e.lastError = ""
		return false, nil
	}
	next := e.engine.Clone()
	if err := next.ApplyBaliseGroup(*group); err != nil {
		return false, e.failLocked(err)
	}
	e.commitLocked(next)
	e.baliseGroups++
	return true, nil
}

func (e *ETCSRuntime) ApplyLoop(message subset026.LoopMessage) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := e.engine.Clone()
	if err := next.ApplyLoopMessage(message); err != nil {
		return e.failLocked(err)
	}
	e.commitLocked(next)
	e.loopMessages++
	return nil
}

func (e *ETCSRuntime) Snapshot() map[string]any {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return map[string]any{
		"profile":            "SUBSET-026-B4-reference-non-vital",
		"sil_certified":      false,
		"radio_messages":     e.radioMessages,
		"balise_telegrams":   e.baliseTelegrams,
		"balise_groups":      e.baliseGroups,
		"loop_messages":      e.loopMessages,
		"semantic_errors":    e.semanticErrors,
		"last_semantic_time": e.lastSemanticTime.Format(time.RFC3339Nano),
		"last_error":         e.lastError,
		"reference_state":    e.engine.Clone(),
	}
}

type etcsUserDataRequest struct {
	TelegramB64 string `json:"telegram_b64"`
	Bits        int    `json:"bits"`
}

func decodeETCSUserDataRequest(w http.ResponseWriter, r *http.Request) ([]byte, int, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body etcsUserDataRequest
	if err := decoder.Decode(&body); err != nil {
		return nil, 0, err
	}
	raw, err := base64Decode(body.TelegramB64)
	if err != nil {
		return nil, 0, fmt.Errorf("telegram_b64: %w", err)
	}
	if body.Bits <= 0 || body.Bits > len(raw)*8 {
		return nil, 0, fmt.Errorf("bits must be 1..%d", len(raw)*8)
	}
	return raw, body.Bits, nil
}

func etcsBaliseHandler(runtime *ETCSRuntime) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		raw, bits, err := decodeETCSUserDataRequest(w, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		telegram, err := subset026.DecodeBaliseTelegram(raw, bits)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		complete, err := runtime.ApplyBalise(telegram)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accepted": true, "group_complete": complete,
			"nid_c": telegram.Header.NIDCountry, "nid_bg": telegram.Header.NIDBG,
			"n_pig": telegram.Header.NPig, "n_total": telegram.Header.NTotal,
		})
	})
}

func etcsLoopHandler(runtime *ETCSRuntime) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		raw, bits, err := decodeETCSUserDataRequest(w, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		message, err := subset026.DecodeLoopMessage(raw, bits)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := runtime.ApplyLoop(message); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accepted": true, "nid_c": message.Header.NIDCountry,
			"nid_loop": message.Header.NIDLoop,
		})
	})
}
