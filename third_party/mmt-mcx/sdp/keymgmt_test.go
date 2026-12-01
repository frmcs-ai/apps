// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdp

import (
	"bytes"
	"strings"
	"testing"
)

func TestKeyMgmt_RoundTripAndLevels(t *testing.T) {
	msg := []byte{1, 26, 5, 1, 0xde, 0xad, 0xbe, 0xef}
	a, err := KeyMgmtMikey(msg)
	if err != nil {
		t.Fatal(err)
	}
	if a.Key != "key-mgmt" || !strings.HasPrefix(a.Value, "mikey ") {
		t.Fatalf("attribute = %+v", a)
	}
	km, err := ParseKeyMgmt(a.Value)
	if err != nil || km.Protocol != "mikey" || !bytes.Equal(km.Data, msg) {
		t.Fatalf("parse = %+v, %v", km, err)
	}
	// RFC 4567 §3.1: one optional leading space is allowed.
	if km2, err := ParseKeyMgmt(" " + a.Value); err != nil || !bytes.Equal(km2.Data, msg) {
		t.Fatalf("leading space form: %v", err)
	}

	s := &Session{
		Attributes: []Attribute{a},
		Media:      []MediaDesc{{Type: "audio"}, {Type: "video", Attributes: []Attribute{{Key: "key-mgmt", Value: "mikey AQID"}}}},
	}
	got, err := FindKeyMgmt(s, 0)
	if err != nil || len(got) != 1 || !bytes.Equal(got[0].Data, msg) {
		t.Fatalf("audio inherits the session-level attribute: %v %v", got, err)
	}
	got, err = FindKeyMgmt(s, 1)
	if err != nil || len(got) != 1 || !bytes.Equal(got[0].Data, []byte{1, 2, 3}) {
		t.Fatalf("video media-level attribute must override: %v %v", got, err)
	}
	if got, _ := FindKeyMgmt(&Session{}, 0); len(got) != 0 {
		t.Fatal("no attribute ⇒ no key management")
	}
}

func TestKeyMgmt_Rejections(t *testing.T) {
	for _, bad := range []string{"", "mikey", "mikey ", " mikey", "mikey not*base64", "mikey AQID extra", "  mikey AQID"} {
		if _, err := ParseKeyMgmt(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
	if _, err := KeyMgmtMikey(nil); err == nil {
		t.Fatal("empty message must be rejected")
	}
}
