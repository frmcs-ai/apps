// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"strings"

	"github.com/makemytechnology/mmt-mcx/mcxsip/mcpttsrv"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

// SubApp (the shared mount's mcpttsrv.SubApp) names the four blue-pill voice applications hosted by the
// trackside VAS per UIC FRMCS FIS Figure 2. Each has its own
// CommunicationCategory space on the TS_APP side and its own
// admission policy in the SIP listener.
type SubApp = mcpttsrv.SubApp

const (
	// SubAppREC — Railway Emergency Communication (UIC FRS §10.11,
	// 3GPP TS 24.379 §6.2.8.1 emergency group call). Mandatory-
	// accept, always elevated priority, always granted floor.
	SubAppREC SubApp = "rec"

	// SubAppVoice — generic train-to-ground + group voice (FRS §10.2,
	// §10.3, §10.4, §10.5). Normal floor priority, per-user policy.
	SubAppVoice SubApp = "voice"

	// SubAppShunting — shunting voice communication (FRS §10.8).
	// Area-scoped — accept only from participants inside the
	// shunting area the operator owns.
	SubAppShunting SubApp = "shunting"

	// SubAppSafetyDevice — voice to the driver's safety device
	// (FRS §5.1 "Driver Safety Device" + §11.34). Automated
	// origination, emergency-class priority.
	SubAppSafetyDevice SubApp = "safety-device"
)

// classifyCategory maps a CommunicationCategory to its SubApp. Uses
// a prefix match so operators can extend the string without changing
// this code (e.g. "mcx-voice-rec.route42" still classifies as REC).
func classifyCategory(cat tsapp.CommunicationCategory) SubApp {
	s := strings.ToLower(string(cat))
	switch {
	case strings.Contains(s, "rec"), strings.Contains(s, "emergency"):
		return SubAppREC
	case strings.Contains(s, "shunting"):
		return SubAppShunting
	case strings.Contains(s, "safety"), strings.Contains(s, "safety-device"):
		return SubAppSafetyDevice
	case strings.Contains(s, "voice"), strings.Contains(s, "group"), strings.Contains(s, "private"):
		return SubAppVoice
	}
	return SubAppVoice // conservative default
}

// classifySIPResourcePriority maps the SIP Resource-Priority header
// value to a SubApp. TS 24.379 §6.2.8.1.2 table: "mcpttgroup.emergency",
// "mcpttprivate.emergency", "mcpttgroup.immineperil", etc.
func classifySIPResourcePriority(rp string) SubApp {
	s := strings.ToLower(rp)
	switch {
	case strings.Contains(s, "emergency"):
		return SubAppREC
	case strings.Contains(s, "shunting"):
		return SubAppShunting
	case strings.Contains(s, "safety"):
		return SubAppSafetyDevice
	}
	return SubAppVoice
}

// subAppPriority is the floor priority assigned when a request
// arrives for a given SubApp.
func subAppPriority(s SubApp) int {
	switch s {
	case SubAppREC, SubAppSafetyDevice:
		return mcpttsrv.PriorityEmergency
	case SubAppShunting:
		return mcpttsrv.PriorityImminent
	case SubAppVoice:
		return mcpttsrv.PriorityNormal
	}
	return mcpttsrv.PriorityNormal
}

// subAppAdmit returns true if a request for this SubApp should be
// accepted (granted floor or queued). Per spec §10.11.1.1, REC must
// always be accepted; per §5.1 the Safety Device overrides normal
// policy. VOICE and SHUNTING follow the floor controller's decision.
func subAppAdmit(s SubApp) bool {
	switch s {
	case SubAppREC, SubAppSafetyDevice:
		return true
	}
	return true // floor controller decides the actual grant
}

// DefaultCategories is the starting comma-separated list of
// CommunicationCategory values accepted on the TS_APP side. Operators
// extend or narrow it via -vas-accept-category. One category per
// SubApp (REC / Voice / Shunting / Safety-Device) covering the
// harmonised UIC / 3GPP strings plus the MMT-Studio defaults.
const DefaultCategories = "mcx-voice-rec," +
	"mcx-voice-group,mcx-voice-private," +
	"mcx-voice-shunting," +
	"mcx-voice-safety"
