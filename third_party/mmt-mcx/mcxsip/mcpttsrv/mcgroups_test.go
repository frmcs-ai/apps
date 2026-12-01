// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

const (
	testSubAppVoice SubApp = "voice"
	testSubAppREC   SubApp = "rec"
)

func testPolicy() Policy {
	return Policy{
		Classify: func(string) SubApp { return testSubAppVoice },
		Priority: func(s SubApp) int {
			if s == testSubAppREC {
				return priorityEmergency
			}
			return priorityNormal
		},
		MandatoryAccept:   func(s SubApp) bool { return s == testSubAppREC },
		AffiliationBypass: func(s SubApp) bool { return s == testSubAppREC },
	}
}

func TestAdmit(t *testing.T) {
	cfg = &Config{Policy: testPolicy()}
	r := mcgroup.New()
	fa := "sip:driver.4711@rail"
	cab := "sip:cab.101@rail"
	fire := "sip:group.fire@rail"
	r.BindAlias(mcxid.FunctionalAlias(fa), mcxid.MCServiceID(cab))
	r.Affiliate(mcxid.MCServiceID(cab), mcxid.MCServiceGroupID(fire))

	// Functional alias resolves to the cab unit for a voice group call
	// the caller is affiliated to → admitted.
	caller, ok := admit(r, testSubAppVoice, fa, fire)
	if !ok || caller != cab {
		t.Fatalf("admit(alias, affiliated) = (%s,%v), want (%s,true)", caller, ok, cab)
	}

	// Non-affiliated caller into the fire group → rejected.
	if _, ok := admit(r, testSubAppVoice, "sip:cab.999@rail", fire); ok {
		t.Fatalf("non-affiliated caller must be rejected for the group call")
	}

	// Emergency (REC) bypasses the affiliation gate.
	if _, ok := admit(r, testSubAppREC, "sip:cab.999@rail", fire); !ok {
		t.Fatalf("REC must bypass the affiliation gate (FRS §10.11)")
	}

	// nil registry (feature off) admits everything with pass-through.
	if caller, ok := admit(nil, testSubAppVoice, fa, fire); !ok || caller != fa {
		t.Fatalf("nil registry admit = (%s,%v), want passthrough", caller, ok)
	}
}
