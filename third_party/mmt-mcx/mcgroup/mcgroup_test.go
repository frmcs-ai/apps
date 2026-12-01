// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcgroup

import (
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// TestFunctionalAliasResolution — a bound alias (§9A) resolves to its
// holder; rebinding moves it; a plain service ID passes through.
func TestFunctionalAliasResolution(t *testing.T) {
	r := New()
	fa := mcxid.FunctionalAlias("sip:driver.train4711@rail.example")
	drv1 := mcxid.MCServiceID("sip:cab.unit.101@rail.example")
	drv2 := mcxid.MCServiceID("sip:cab.unit.202@rail.example")

	// Unbound alias passes through unchanged.
	if svc, resolved := r.Resolve(string(fa)); resolved || svc != mcxid.MCServiceID(fa) {
		t.Fatalf("unbound Resolve = (%s,%v), want passthrough", svc, resolved)
	}

	r.BindAlias(fa, drv1)
	if svc, resolved := r.Resolve(string(fa)); !resolved || svc != drv1 {
		t.Fatalf("bound Resolve = (%s,%v), want %s,true", svc, resolved, drv1)
	}

	// Role handover: the alias now points at a different cab unit.
	r.BindAlias(fa, drv2)
	if svc, _ := r.Resolve(string(fa)); svc != drv2 {
		t.Fatalf("after rebind Resolve = %s, want %s", svc, drv2)
	}

	// A concrete service ID is never rewritten.
	if svc, resolved := r.Resolve(string(drv1)); resolved || svc != drv1 {
		t.Fatalf("service-id Resolve = (%s,%v), want passthrough", svc, resolved)
	}

	r.UnbindAlias(fa)
	if _, resolved := r.Resolve(string(fa)); resolved {
		t.Fatalf("Resolve after unbind must not resolve")
	}
}

// TestAffiliation — a group with members enforces membership; an
// un-provisioned group stays open (§9).
func TestAffiliation(t *testing.T) {
	r := New()
	fire := mcxid.MCServiceGroupID("sip:group.fire@rail.example")
	police := mcxid.MCServiceGroupID("sip:group.police@rail.example")
	u1 := mcxid.MCServiceID("sip:unit.101@rail.example")
	u2 := mcxid.MCServiceID("sip:unit.202@rail.example")

	// No affiliations yet ⇒ every group open (point-to-point / un-provisioned).
	if !r.IsAffiliated(u1, fire) {
		t.Fatalf("un-provisioned group must be open")
	}

	r.Affiliate(u1, fire)
	if !r.IsAffiliated(u1, fire) {
		t.Fatalf("affiliated member must pass")
	}
	// fire now has members ⇒ non-member u2 is rejected.
	if r.IsAffiliated(u2, fire) {
		t.Fatalf("non-member must be rejected once the group has members")
	}
	// police still has no members ⇒ open.
	if !r.IsAffiliated(u2, police) {
		t.Fatalf("police group with no members must stay open")
	}

	r.Deaffiliate(u1, fire)
	if !r.IsAffiliated(u2, fire) {
		t.Fatalf("emptied group must reopen")
	}
}

// TestDeterministicMembershipAndAliases covers the reverse lookups used by
// regroup notifications and status determination.
func TestDeterministicMembershipAndAliases(t *testing.T) {
	r := New()
	g := mcxid.MCServiceGroupID("sip:group.ops@rail.example")
	u1 := mcxid.MCServiceID("sip:unit.101@rail.example")
	u2 := mcxid.MCServiceID("sip:unit.202@rail.example")
	r.Affiliate(u2, g)
	r.Affiliate(u1, g)
	members := r.Members(g)
	if len(members) != 2 || members[0] != u1 || members[1] != u2 {
		t.Fatalf("Members = %v, want [%s %s]", members, u1, u2)
	}
	r.BindAlias("sip:z-driver@rail.example", u1)
	r.BindAlias("sip:a-driver@rail.example", u1)
	aliases := r.AliasesFor(u1)
	if len(aliases) != 2 || aliases[0] != "sip:a-driver@rail.example" || aliases[1] != "sip:z-driver@rail.example" {
		t.Fatalf("AliasesFor = %v", aliases)
	}
}
