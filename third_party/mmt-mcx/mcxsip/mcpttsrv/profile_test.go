// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package mcpttsrv

import (
	"strings"
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
)

func TestPreEstablishedAnswerRequiresAMRWBAndICE(t *testing.T) {
	offer := "v=0\r\n" +
		"o=cab 1 1 IN IP4 127.0.0.1\r\n" +
		"s=MCPTT\r\n" +
		"c=IN IP4 127.0.0.1\r\n" +
		"t=0 0\r\n" +
		"m=audio 41000 RTP/AVP 97\r\n" +
		"a=rtpmap:97 AMR-WB/16000\r\n" +
		"a=fmtp:97 octet-align=1\r\n" +
		"a=ice-ufrag:cab\r\n" +
		"a=ice-pwd:cab-radio-r19-profile\r\n" +
		"a=candidate:1 1 UDP 2130706431 127.0.0.1 41000 typ host\r\n" +
		"a=sendrecv\r\n"
	answer, ok := preEstablishedAnswer("application/sdp", offer, "127.0.0.1", 42000)
	if !ok {
		t.Fatal("valid AMR-WB plus ICE offer was rejected")
	}
	for _, want := range []string{"AMR-WB/16000", "a=ice-lite", "a=ice-ufrag:frmcsvas", "a=candidate:"} {
		if !strings.Contains(answer, want) {
			t.Fatalf("answer lacks %q:\n%s", want, answer)
		}
	}
	if _, ok := preEstablishedAnswer("application/sdp", strings.ReplaceAll(offer, "a=candidate:", "a=x-candidate:"), "127.0.0.1", 42000); ok {
		t.Fatal("offer without an ICE candidate must be rejected")
	}
}

func TestProfileXMLAndMIMEInspection(t *testing.T) {
	boundary := "frmcs-test"
	body := "--" + boundary + "\r\nContent-Type: application/vnd.3gpp.mcptt-info+xml\r\n\r\n" +
		"<mcpttinfo><mcptt-Params><mcptt-request-uri>sip:cab@rail</mcptt-request-uri></mcptt-Params></mcpttinfo>\r\n" +
		"--" + boundary + "\r\nContent-Type: application/pidf+xml\r\n\r\n" +
		"<presence entity=\"sip:cab@rail\"><tuple><status><affiliation group=\"sip:ops@rail\"/></status></tuple></presence>\r\n" +
		"--" + boundary + "--\r\n"
	parts, err := decodeMIME("multipart/mixed;boundary="+boundary, body)
	if err != nil {
		t.Fatal(err)
	}
	info, err := inspectXML(firstPart(parts, "application/vnd.3gpp.mcptt-info+xml"))
	if err != nil || info.firstText("mcptt-request-uri") != "sip:cab@rail" {
		t.Fatalf("info = %#v, err=%v", info, err)
	}
	pidf, err := inspectXML(firstPart(parts, "application/pidf+xml"))
	if err != nil {
		t.Fatal(err)
	}
	groups := pidf.attrValues("affiliation", "group")
	if len(groups) != 1 || groups[0] != "sip:ops@rail" {
		t.Fatalf("groups = %v", groups)
	}
}

func TestProfileSnapshotDeclaresReleaseAndScope(t *testing.T) {
	profile := newProfileController(mcgroup.New(), "sip:mcptt@rail", true)
	status := profile.Snapshot()
	if status["profileId"] != ts24379Profile || status["specVersion"] != ts24379Version {
		t.Fatalf("unexpected profile declaration: %#v", status)
	}
}
