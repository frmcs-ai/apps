// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// catalogue.go — the railway side of MC QoS invocation: each VAS
// sub-app is bound to its FRMCS Application Catalogue entry, the single
// source of truth for the MC service type and the QoS priority the
// core derives (TS 23.501 §5.7.2.2 ARP → TS 29.514 §5.6.3.4
// ReservPriority). The shared mount calls these hooks when it invokes
// the AF for an admitted call.
package main

import (
	"github.com/makemytechnology/mmt-mcx/mcqos"
	"github.com/makemytechnology/mmt-mcx/mcxsip/mcpttsrv"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcscat"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsqos"
)

// vasCatalog is the FRMCS Application Catalogue.
var vasCatalog = frmcscat.Default()

// catalogIDFor maps a VAS sub-app to its FRMCS CommunicationCategory
// in the catalogue.
func catalogIDFor(sub mcpttsrv.SubApp) string {
	switch sub {
	case SubAppREC:
		return "uic.rec"
	case SubAppSafetyDevice:
		return "uic.safety-device"
	case SubAppShunting:
		return "uic.shunting"
	default:
		return "uic.voice"
	}
}

// catalogAppFor returns the catalogue entry for a sub-app.
func catalogAppFor(sub mcpttsrv.SubApp) frmcscat.App {
	app, _ := vasCatalog.ByID(catalogIDFor(sub))
	return app
}

// resPrioFor is the sub-app's ReservPriority, derived from its
// catalogue entry's ARP: REC/Safety → PRIO_16 (ARP 1), Shunting →
// PRIO_14 (ARP 3), Voice → PRIO_10 (ARP 7); "" when the entry is out
// of range (reported, not clamped).
func resPrioFor(sub mcpttsrv.SubApp) string {
	p, err := catalogAppFor(sub).ResPrio()
	if err != nil {
		return "" // a catalogue error is reported by the AF request path, never clamped
	}
	return p
}

// forSubApp fills the MC service type and ReservPriority of the
// sub-app's catalogue entry into the AF request (frmcsqos → the
// catalogue-neutral mcqos.Binding).
func forSubApp(sub mcpttsrv.SubApp, base mcqos.Request) (mcqos.Request, error) {
	return frmcsqos.ForApp(catalogAppFor(sub), base)
}

// railwayPolicy is the admission policy of the four FIS Figure 2
// sub-apps: REC and the safety device are mandatory-accept (FRS
// §10.11.1.1, §5.1) and bypass the §9 affiliation gate.
func railwayPolicy() mcpttsrv.Policy {
	return mcpttsrv.Policy{
		Classify:          classifySIPResourcePriority,
		Priority:          subAppPriority,
		MandatoryAccept:   func(s mcpttsrv.SubApp) bool { return subAppAdmit(s) && (s == SubAppREC || s == SubAppSafetyDevice) },
		AffiliationBypass: func(s mcpttsrv.SubApp) bool { return s == SubAppREC || s == SubAppSafetyDevice },
	}
}
