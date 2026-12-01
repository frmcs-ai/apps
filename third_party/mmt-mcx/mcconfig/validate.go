// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import "fmt"

// This file holds the validation that needs more than one document to
// answer — the checks Store.Get can supply and a lone Validate()
// method cannot. Every check here returns a *Fault naming exactly
// what is wrong, per the package's "no silent defaults" rule (doc.go).

// ValidateGroupConfig applies GroupConfigDocument.Validate() and then
// the one rule that needs the store: every constituent group named in
// a regroup target (ConstituentGroupIDs) must already be a registered
// group configuration document. A regroup naming a constituent group
// nobody has provisioned is refused, not created speculatively.
func ValidateGroupConfig(store *Store, d *GroupConfigDocument) error {
	if err := d.Validate(); err != nil {
		return err
	}
	for _, c := range d.ConstituentGroupIDs {
		if _, err := store.GetGroup(c); err != nil {
			return ConstraintFailure(fmt.Sprintf("group %q names %q as a constituent group, but %q is not a registered group configuration document (TS 24.481 §7.2.4.2 constituent-MCPTT-group-IDs)", d.GroupID, c, c))
		}
	}
	return nil
}

// ValidateUserProfileGroups applies UserProfileDocument.Validate()
// and then the rule that needs the store: every group the profile
// lists (on-network or off-network) must exist, and the profile must
// be authorised for at least one MC service that group's
// configuration actually supports (TS 24.481 §7.2.2 <supported-services>).
// A profile that authorises MCData but joins a group configured for
// MCPTT only is refused, naming the mismatch — this is the check
// house rule 5 calls for: "a profile authorising a service the group
// configuration does not support".
func ValidateUserProfileGroups(store *Store, d *UserProfileDocument) error {
	if err := d.Validate(); err != nil {
		return err
	}
	// A profile authorised for no service at all is legitimate on its
	// own (a fully restricted profile); it only becomes a fault below
	// once it also joins a group, since it could never use it.
	all := append(append([]GroupMembership{}, d.OnNetworkGroups...), d.OffNetworkGroups...)
	for _, m := range all {
		g, err := store.GetGroup(m.GroupID)
		if err != nil {
			return ConstraintFailure(fmt.Sprintf("user profile %s lists group %q, which is not a registered group configuration document", d.XUIURI, m.GroupID))
		}
		if len(d.AuthorizedServices) == 0 {
			return ConstraintFailure(fmt.Sprintf("user profile %s joins group %q but authorises no MC service at all, so it can never use it (TS 24.481 §7.2.2 supported-services)", d.XUIURI, m.GroupID))
		}
		if !intersects(d.AuthorizedServices, g.SupportedServices) {
			return ConstraintFailure(fmt.Sprintf("user profile %s authorises %v but group %q's configuration supports only %v (TS 24.481 §7.2.2 supported-services)", d.XUIURI, d.AuthorizedServices, m.GroupID, g.SupportedServices))
		}
	}
	return nil
}

func intersects(a, b []string) bool {
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	for _, y := range b {
		if set[y] {
			return true
		}
	}
	return false
}
