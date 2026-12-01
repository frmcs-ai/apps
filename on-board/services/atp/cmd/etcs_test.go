// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset026"
)

func testLoopAnnouncement(t *testing.T, loopID uint16) subset026.Packet {
	t.Helper()
	body := subset026.NewPacketBody()
	body.Fields = map[string]uint64{
		"Q_SCALE": 1, "NID_LOOP": uint64(loopID), "D_LOOP": 100,
		"L_LOOP": 50, "Q_LOOPDIR": 1, "Q_SSCODE": 3,
	}
	packet, err := subset026.NewSemanticPacket(subset026.TrackToTrain, 134, 1, body)
	if err != nil {
		t.Fatal(err)
	}
	return packet
}

func postUserData(t *testing.T, handler http.Handler, raw []byte, bits int) *httptest.ResponseRecorder {
	t.Helper()
	requestBody, err := json.Marshal(etcsUserDataRequest{
		TelegramB64: base64.StdEncoding.EncodeToString(raw), Bits: bits,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestETCSBaliseAnnouncementThenLoopProcessing(t *testing.T) {
	runtime := newETCSRuntime()
	telegram := subset026.BaliseTelegram{
		Header: subset026.BaliseHeader{
			QUpDown: 1, MVersion: 0x30, QMedia: 0, NPig: 0, NTotal: 0,
			MMCount: 7, NIDCountry: 88, NIDBG: 900, QLink: true,
		},
		Packets: []subset026.Packet{testLoopAnnouncement(t, 55)},
	}
	raw, bits, err := telegram.MarshalBits()
	if err != nil {
		t.Fatal(err)
	}
	response := postUserData(t, etcsBaliseHandler(runtime), raw, bits)
	if response.Code != http.StatusOK {
		t.Fatalf("balise response %d: %s", response.Code, response.Body.String())
	}

	gradient, err := subset026.NewMinimalPacket(subset026.TrackToTrain, 21, 1)
	if err != nil {
		t.Fatal(err)
	}
	loop := subset026.LoopMessage{
		Header: subset026.LoopHeader{
			QUpDown: 1, MVersion: 0x30, QMedia: 1, NIDCountry: 88, NIDLoop: 55,
		},
		Packets: []subset026.Packet{gradient},
	}
	raw, bits, err = loop.MarshalBits()
	if err != nil {
		t.Fatal(err)
	}
	response = postUserData(t, etcsLoopHandler(runtime), raw, bits)
	if response.Code != http.StatusOK {
		t.Fatalf("loop response %d: %s", response.Code, response.Body.String())
	}
	state := runtime.Snapshot()
	if state["balise_groups"] != uint64(1) || state["loop_messages"] != uint64(1) {
		t.Fatalf("ETCS counters: %#v", state)
	}
	reference := state["reference_state"].(*subset026.ReferenceEngine)
	if reference.LastBalise == nil || reference.LastLoop == nil || reference.LastLoop.NIDLoop != 55 {
		t.Fatalf("ETCS reference state: %#v", reference)
	}
}

func TestETCSUnannouncedLoopFailsTransactionally(t *testing.T) {
	runtime := newETCSRuntime()
	gradient, err := subset026.NewMinimalPacket(subset026.TrackToTrain, 21, 1)
	if err != nil {
		t.Fatal(err)
	}
	loop := subset026.LoopMessage{
		Header: subset026.LoopHeader{
			QUpDown: 1, MVersion: 0x30, QMedia: 1, NIDCountry: 88, NIDLoop: 99,
		},
		Packets: []subset026.Packet{gradient},
	}
	if err := runtime.ApplyLoop(loop); err == nil {
		t.Fatal("unannounced Euroloop was accepted")
	}
	state := runtime.Snapshot()
	reference := state["reference_state"].(*subset026.ReferenceEngine)
	if reference.LastLoop != nil || state["loop_messages"] != uint64(0) ||
		state["semantic_errors"] != uint64(1) {
		t.Fatalf("rejected loop changed state: %#v", state)
	}
}
