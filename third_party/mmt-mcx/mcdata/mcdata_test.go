// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcdata

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

var (
	at   = time.Date(2026, 9, 3, 12, 34, 56, 0, time.UTC)
	conv = ID{0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x47, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x00}
	msg  = ID{0xa1, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0x47, 0xa8, 0x89, 0xaa, 0xab, 0xac, 0xad, 0xae, 0xaf, 0xb0}
)

// TestSDSSignalling_WirePins pins the octet layout of TS 24.282
// Table 15.1.2.1-1 with the IE encodings of §15.2: message type 0x01,
// 5-octet Date and time, two 16-octet UUIDs, then the type-3 TV
// InReplyTo (0x21), type-1 TV disposition (8- nibble) and TLV-E sender
// ID (0x51 with a two-octet length).
func TestSDSSignalling_WirePins(t *testing.T) {
	reply := msg
	dr := DispositionDeliveryAndRead
	m := &SDSSignalling{DateTime: at, ConversationID: conv, MessageID: msg, InReplyTo: &reply, DispositionRequest: &dr, SenderUserID: "sip:a@ps"}
	b, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	want := "01" + "00" + hex.EncodeToString(mustDT(at)) + hex.EncodeToString(conv[:]) + hex.EncodeToString(msg[:]) +
		"21" + hex.EncodeToString(msg[:]) + "83" + "51" + "0008" + hex.EncodeToString([]byte("sip:a@ps"))
	// Date and time is 5 octets: the leading "00" above is the top octet.
	want = "01" + hex.EncodeToString(mustDT(at)) + hex.EncodeToString(conv[:]) + hex.EncodeToString(msg[:]) +
		"21" + hex.EncodeToString(msg[:]) + "83" + "51" + "0008" + hex.EncodeToString([]byte("sip:a@ps"))
	if hex.EncodeToString(b) != want {
		t.Fatalf("wire\n%s\nwant\n%s", hex.EncodeToString(b), want)
	}
	back, err := DecodeSDSSignalling(b)
	if err != nil {
		t.Fatal(err)
	}
	if !back.DateTime.Equal(at) || back.ConversationID != conv || back.MessageID != msg || *back.InReplyTo != msg ||
		*back.DispositionRequest != DispositionDeliveryAndRead || back.SenderUserID != "sip:a@ps" || back.Protected || back.Authenticated {
		t.Fatalf("round trip: %+v", back)
	}
	// Protection bits (§15.2.2 bits 7/8).
	m.Protected, m.Authenticated = true, true
	b, _ = m.Encode()
	if b[0] != 0xC1 {
		t.Fatalf("protected+authenticated message type = %#02x, want 0xC1", b[0])
	}
}

func mustDT(t time.Time) []byte {
	b, err := encodeDateTime(t)
	if err != nil {
		panic(err)
	}
	return b
}

// TestDataPayload_RoundTripAndLimits — Payload IE = 0x78, two-octet
// length covering the content-type octet plus data; Number of
// payloads counts clear and protected payloads.
func TestDataPayload_RoundTripAndLimits(t *testing.T) {
	m := &DataPayload{Payloads: []Payload{{ContentText, []byte("Unit 42 on scene")}, {ContentLocation, []byte{1, 2, 3, 4, 5, 6}}}, ProtectedPayloads: [][]byte{{0xde, 0xad}}}
	b, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != TypeDataPayload || b[1] != 3 {
		t.Fatalf("header % x", b[:2])
	}
	// First TLV-E after the protected one: 0x78, len 17, type 1, text.
	i := bytes.Index(b, []byte{0x78, 0x00, 17, 0x01})
	if i < 0 || string(b[i+4:i+4+16]) != "Unit 42 on scene" {
		t.Fatalf("payload IE not found in % x", b)
	}
	back, err := DecodeDataPayload(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Payloads) != 2 || len(back.ProtectedPayloads) != 1 || back.Payloads[0].ContentType != ContentText || string(back.Payloads[0].Data) != "Unit 42 on scene" {
		t.Fatalf("round trip: %+v", back)
	}
	bad := []struct {
		name string
		m    DataPayload
		want string
	}{
		{"no payloads", DataPayload{}, "1..255"},
		{"reserved content type", DataPayload{Payloads: []Payload{{ContentType(11), []byte{1}}}}, "reserved"},
		{"location wrong size", DataPayload{Payloads: []Payload{{ContentLocation, []byte{1, 2}}}}, "LOCATION payload"},
		{"coded text too short", DataPayload{Payloads: []Payload{{ContentCodedText, []byte{1}}}}, "MIBenum"},
	}
	for _, c := range bad {
		if _, err := c.m.Encode(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}
	// Number-of-payloads mismatch on decode.
	tampered := append([]byte(nil), b...)
	tampered[1] = 2
	if _, err := DecodeDataPayload(tampered); err == nil || !strings.Contains(err.Error(), "Number of payloads") {
		t.Fatalf("count mismatch must be refused: %v", err)
	}
}

func TestSDSNotification_RoundTrip(t *testing.T) {
	app := uint8(1)
	m := &SDSNotification{Type: NotifyDelivered, DateTime: at, ConversationID: conv, MessageID: msg, ApplicationID: &app, SenderUserID: "sip:b@ps"}
	b, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != TypeSDSNotification || b[1] != uint8(NotifyDelivered) {
		t.Fatalf("header % x", b[:2])
	}
	back, err := DecodeSDSNotification(b)
	if err != nil || back.Type != NotifyDelivered || *back.ApplicationID != 1 || back.SenderUserID != "sip:b@ps" || back.MessageID != msg {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	if _, err := (&SDSNotification{Type: DispositionNotification(9), DateTime: at, ConversationID: conv, MessageID: msg}).Encode(); err == nil {
		t.Fatal("reserved notification type must be refused")
	}
}

// TestDecode_Rejections — truncation, duplicate IEs, unknown IEIs,
// reserved values and wrong message types are all explicit refusals.
func TestDecode_Rejections(t *testing.T) {
	dr := DispositionDelivery
	good, _ := (&SDSSignalling{DateTime: at, ConversationID: conv, MessageID: msg, DispositionRequest: &dr}).Encode()
	cases := []struct {
		name string
		b    []byte
		want string
	}{
		{"truncated", good[:20], "truncated"},
		{"wrong type", append([]byte{TypeDataPayload}, good[1:]...), "not SDS SIGNALLING PAYLOAD"},
		{"duplicate disposition", append(append([]byte(nil), good...), 0x81), "more than once"},
		{"reserved disposition", append(append([]byte(nil), good[:len(good)-1]...), 0x8F), "reserved"},
		{"unknown IEI", append(append([]byte(nil), good...), 0x33, 0x00), "not defined"},
		{"empty", nil, "truncated"},
	}
	for _, c := range cases {
		if _, err := DecodeSDSSignalling(c.b); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want containing %q", c.name, err, c.want)
		}
	}
}

func TestNewID_IsVersion4(t *testing.T) {
	id, err := NewID(nil)
	if err != nil {
		t.Fatal(err)
	}
	if id[6]>>4 != 4 || id[8]>>6 != 2 {
		t.Fatalf("not an RFC 9562 version-4 UUID: %s", id)
	}
	if len(id.String()) != 36 {
		t.Fatalf("string form %q", id.String())
	}
}

func TestInfoAndResourceList(t *testing.T) {
	prio := uint(3)
	i := &Info{Params: &Params{RequestType: RequestOneToOneSDS, ClientID: &Content{String: "urn:uuid:client-1"}, AnyExt: &AnyExt{UserRequestedPriority: &prio}}}
	b, err := i.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`xmlns="urn:3gpp:ns:mcdataInfo:1.0"`)) || !bytes.Contains(b, []byte("<request-type>one-to-one-sds</request-type>")) {
		t.Fatalf("xml: %s", b)
	}
	back, err := ParseInfo(b)
	if err != nil || back.Params.RequestType != RequestOneToOneSDS || *back.Params.AnyExt.UserRequestedPriority != 3 {
		t.Fatalf("parse: %+v %v", back, err)
	}
	if _, err := ParseInfo([]byte(`<foo/>`)); err == nil {
		t.Fatal("wrong root must be refused")
	}
	rl, _ := MarshalResourceList("sip:dispatch@ps")
	uris, err := ParseResourceList(rl)
	if err != nil || len(uris) != 1 || uris[0] != "sip:dispatch@ps" {
		t.Fatalf("resource list: %v %v", uris, err)
	}
}

// TestBodies_MultipartRoundTrip — the SIP MESSAGE carries the three
// mandatory bodies (plus the resource list) as multipart/mixed and
// comes back identically; missing bodies are the §9.2.2.4.2 "199"
// refusal.
func TestBodies_MultipartRoundTrip(t *testing.T) {
	sig, _ := (&SDSSignalling{DateTime: at, ConversationID: conv, MessageID: msg}).Encode()
	pl, _ := (&DataPayload{Payloads: []Payload{{ContentText, []byte("hello")}}}).Encode()
	info, _ := (&Info{Params: &Params{RequestType: RequestOneToOneSDS}}).Marshal()
	rl, _ := MarshalResourceList("sip:b@ps")
	bodies := Bodies{Info: info, Signalling: sig, Payload: pl, ResourceList: rl}
	ct, body, err := bodies.Encode("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ct, "multipart/mixed; boundary=") {
		t.Fatalf("content type %q", ct)
	}
	back, err := Decode(ct, body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back.Signalling, sig) || !bytes.Equal(back.Payload, pl) || !bytes.Equal(back.Info, info) || !bytes.Equal(back.ResourceList, rl) {
		t.Fatal("bodies did not round-trip")
	}
	if err := (Bodies{Info: info, Signalling: sig}).Validate(); err == nil || !strings.Contains(err.Error(), "199") {
		t.Fatalf("missing payload must be the 199 refusal: %v", err)
	}
	if _, err := Decode("text/plain", []byte("x")); err == nil {
		t.Fatal("foreign body type must be refused")
	}
	h := ClientHeaders()
	if len(h["Accept-Contact"]) != 2 || !HasSDSFeature(h["Accept-Contact"]) || h["P-Preferred-Service"][0] != ICSISDS {
		t.Fatalf("client headers: %v", h)
	}
}
