// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcptt

import (
	"strings"
	"testing"
)

func TestInfo_RoundTrip(t *testing.T) {
	tr := true
	in := &Info{SessionType: SessionPrivate, RequestURI: "sip:dispatcher@rail.example", ClientID: "urn:uuid:cab-1", BroadcastInd: nil, AnyExt: "<call-to-functional-alias-ind>false</call-to-functional-alias-ind>"}
	b, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`<mcpttinfo xmlns="urn:3gpp:ns:mcpttInfo:1.0">`, "<session-type>private</session-type>", "<mcptt-request-uri>sip:dispatcher@rail.example</mcptt-request-uri>", "<anyExt><call-to-functional-alias-ind>false</call-to-functional-alias-ind></anyExt>"} {
		if !strings.Contains(s, want) {
			t.Fatalf("marshal lacks %s:\n%s", want, s)
		}
	}
	if strings.Contains(s, "broadcast-ind") {
		t.Fatal("absent broadcast-ind must not be rendered (Annex F.1 item 11)")
	}
	out, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if out.SessionType != SessionPrivate || out.RequestURI != in.RequestURI || out.ClientID != in.ClientID || out.Broadcast() || out.AnyExt != in.AnyExt {
		t.Fatalf("parsed %+v", out)
	}
	amb := &Info{SessionType: SessionAmbientListening, AmbientListeningType: AmbientLocalInit, BroadcastInd: &tr}
	b, _ = amb.Marshal()
	out, err = Parse(b)
	if err != nil || out.AmbientListeningType != AmbientLocalInit || !out.Broadcast() {
		t.Fatalf("ambient parse %+v %v", out, err)
	}
	if _, err := (&Info{SessionType: "video"}).Marshal(); err == nil {
		t.Fatal("unknown session-type must be refused")
	}
	if _, err := Parse([]byte(`<mcpttinfo xmlns="urn:x"><mcptt-Params/></mcpttinfo>`)); err == nil {
		t.Fatal("wrong namespace must be refused")
	}
	if _, err := Parse([]byte(`<mcpttinfo xmlns="urn:3gpp:ns:mcpttInfo:1.0"><mcptt-Params><broadcast-ind>yes</broadcast-ind></mcptt-Params></mcpttinfo>`)); err == nil {
		t.Fatal("non-boolean broadcast-ind must be refused")
	}
}

func TestResourceListAndBodies(t *testing.T) {
	rl, err := MarshalResourceList([]string{"sip:dispatcher@rail.example"})
	if err != nil {
		t.Fatal(err)
	}
	uris, err := ParseResourceList(rl)
	if err != nil || len(uris) != 1 || uris[0] != "sip:dispatcher@rail.example" {
		t.Fatalf("resource list %v %v", uris, err)
	}
	info, _ := (&Info{SessionType: SessionPrivate}).Marshal()
	ct, body, err := JoinBodies([]Part{{ContentType: MIMEInfo, Data: info}, {ContentType: MIMEResourceLists, Data: rl}, {ContentType: MIMESDP, Data: []byte("v=0\r\n")}}, "b1")
	if err != nil || !strings.HasPrefix(ct, "multipart/mixed") {
		t.Fatalf("join %q %v", ct, err)
	}
	parts, err := SplitBodies(ct, body)
	if err != nil || len(parts) != 3 {
		t.Fatalf("split %d %v", len(parts), err)
	}
	sdp, ok := FindPart(parts, MIMESDP)
	if !ok || string(sdp) != "v=0\r\n" {
		t.Fatalf("sdp part %q %v", sdp, ok)
	}
	single, err := SplitBodies("application/sdp", []byte("v=0"))
	if err != nil || len(single) != 1 || single[0].ContentType != MIMESDP {
		t.Fatalf("single %v %v", single, err)
	}
	if WarningText(Warn145CalledPartyUndetermined, "") != "145 unable to determine called party" {
		t.Fatal(WarningText(Warn145CalledPartyUndetermined, ""))
	}
	if WarningText(Warn100FunctionNotAllowed, "chat not supported") != "100 function not allowed due to chat not supported" {
		t.Fatal(WarningText(Warn100FunctionNotAllowed, "chat not supported"))
	}
}
