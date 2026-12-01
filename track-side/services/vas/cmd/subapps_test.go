// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcxsip/mcpttsrv"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

func TestClassifyCategory(t *testing.T) {
	cases := []struct {
		in   tsapp.CommunicationCategory
		want SubApp
	}{
		{"mcx-voice-rec", SubAppREC},
		{"mcx-voice-emergency", SubAppREC},
		{"mcx-voice-shunting", SubAppShunting},
		{"mcx-voice-safety", SubAppSafetyDevice},
		{"mcx-voice-safety-device", SubAppSafetyDevice},
		{"mcx-voice-group", SubAppVoice},
		{"mcx-voice-private", SubAppVoice},
		{"something-weird", SubAppVoice}, // default
	}
	for _, tc := range cases {
		t.Run(string(tc.in), func(t *testing.T) {
			if got := classifyCategory(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClassifySIPResourcePriority(t *testing.T) {
	if classifySIPResourcePriority("mcpttgroup.emergency") != SubAppREC {
		t.Fatal("emergency → REC")
	}
	if classifySIPResourcePriority("mcpttgroup.shunting") != SubAppShunting {
		t.Fatal("shunting → SubAppShunting")
	}
	if classifySIPResourcePriority("mcptt-safety-device") != SubAppSafetyDevice {
		t.Fatal("safety → SubAppSafetyDevice")
	}
	if classifySIPResourcePriority("mcpttgroup.normal") != SubAppVoice {
		t.Fatal("normal → SubAppVoice")
	}
}

func TestSubAppPriority(t *testing.T) {
	if subAppPriority(SubAppREC) != mcpttsrv.PriorityEmergency {
		t.Fatal("REC must be emergency priority")
	}
	if subAppPriority(SubAppSafetyDevice) != mcpttsrv.PriorityEmergency {
		t.Fatal("Safety Device must be emergency priority")
	}
	if subAppPriority(SubAppShunting) != mcpttsrv.PriorityImminent {
		t.Fatal("Shunting must be imminent-peril priority")
	}
	if subAppPriority(SubAppVoice) != mcpttsrv.PriorityNormal {
		t.Fatal("Voice must be normal priority")
	}
}

func TestSubAppAdmit_MandatoryAccept(t *testing.T) {
	// Spec-required mandatory admits.
	if !subAppAdmit(SubAppREC) {
		t.Fatal("REC must be mandatory-accept (FRS §10.11.1.1)")
	}
	if !subAppAdmit(SubAppSafetyDevice) {
		t.Fatal("Safety Device must be mandatory-accept")
	}
}
