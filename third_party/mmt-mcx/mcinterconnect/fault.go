// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcinterconnect

import "fmt"

// Reason names one refusal. It is itself an error so that a caller can
// tell refusals apart with errors.Is(err, ReasonX) instead of matching
// on message text, which is the only thing an operator-facing message
// is free to change.
type Reason string

// Error makes Reason usable as the target of errors.Is.
func (r Reason) Error() string { return string(r) }

// Refusals raised while configuring the registry itself.
const (
	// ReasonNotConfigured is returned by New when a required Config
	// field is absent. There is no default for any of them: a registry
	// with no clock, no identity, no security domain, no affiliation
	// limit or no stated cross-system patch policy would have to invent
	// one of those to answer a question, and inventing it is what this
	// package exists to avoid.
	ReasonNotConfigured Reason = "registry-not-configured"
	// ReasonInvalidIdentity is an MC service / group / system identity
	// that fails the URI validation of TS 23.280 clause 8.1.
	ReasonInvalidIdentity Reason = "invalid-mc-identity"
)

// Refusals about a partner MC system (partner.go).
const (
	ReasonPartnerUnknown         Reason = "partner-system-unknown"
	ReasonPartnerAlreadyDeclared Reason = "partner-system-already-declared"
	// ReasonPartnerIncomplete: the declaration is missing something the
	// interconnection cannot proceed without (a security domain, a
	// gateway address when the partner requires topology hiding, a
	// stated migration agreement).
	ReasonPartnerIncomplete Reason = "partner-system-declaration-incomplete"
	// ReasonSecurityDomainNotDistinct: the partner declares the same
	// KMS URI as this system. TS 33.180 clause 5.2.8.1.2 makes KMS URI,
	// logical KMS and security domain one-to-one, and TS 23.280 clause
	// 5.2.10.1 defines interconnection as reaching a system in a
	// different trust domain, so this declaration describes something
	// that is not an interconnection.
	ReasonSecurityDomainNotDistinct Reason = "partner-security-domain-not-distinct"
	// ReasonNoIPConnectivity: TS 23.280 clause 5.2.10.2 requires IP
	// connectivity between interconnecting MC systems.
	ReasonNoIPConnectivity Reason = "partner-ip-connectivity-not-recorded"
	// ReasonKMSCertificateAbsent: the partner's KMS certificate has not
	// been obtained. This is the refusal that matters most, because
	// without it every group-keyed transmission across the boundary
	// fails at the point of use instead of at configuration.
	ReasonKMSCertificateAbsent   Reason = "partner-kms-certificate-absent"
	ReasonKMSCertificateMismatch Reason = "partner-kms-certificate-uri-mismatch"
	ReasonKMSCertificateRole     Reason = "partner-kms-certificate-not-external"
	ReasonKMSCertificateRevoked  Reason = "partner-kms-certificate-revoked"
	ReasonKMSCertificateExpired  Reason = "partner-kms-certificate-outside-validity"
	// ReasonPartnerNotEstablished: the partner is declared but Establish
	// has not succeeded, so nothing may be shared with it.
	ReasonPartnerNotEstablished Reason = "partner-system-not-established"
)

// Refusals about groups and affiliation (group.go).
const (
	ReasonGroupUnknown        Reason = "group-unknown"
	ReasonGroupAlreadyDefined Reason = "group-already-defined"
	// ReasonNotGroupHome: the operation is one only the group's home MC
	// system may perform (TS 23.280 clause 10.2.7.1, clause 5.2.10.5).
	ReasonNotGroupHome Reason = "not-the-group-home-mc-system"
	// ReasonGroupNotShared: the group has not been shared with that
	// partner system under TS 23.280 clause 10.2.7.
	ReasonGroupNotShared Reason = "group-not-shared-with-partner-system"
	// ReasonGroupDisabled: TS 23.280 clause 10.8.3.2.2 step 5 — the
	// partner MC service server checks the group is not disabled before
	// it stores an affiliation.
	ReasonGroupDisabled Reason = "group-disabled-by-group-policy"
	// ReasonGMKNotTransferred: TS 33.180 clause 11.1.2.2 — a group
	// spanning two MC systems needs the GMK transferred from the
	// primary GMS to the partner GMS before the partner GMS can key
	// anyone.
	ReasonGMKNotTransferred Reason = "gmk-not-transferred-to-partner-gms"
	// ReasonNotAMember: the affiliating user is not in the membership
	// the home system holds. TS 23.280 clause 10.8.3.2.2 step 2 checks
	// the user profile, step 5 checks the group policy; both lists live
	// with the home system.
	ReasonNotAMember Reason = "user-not-a-member-of-the-group"
	// ReasonAffiliationLimit: the N2 limit on simultaneous affiliations
	// (TS 23.280 clause 10.8.3.2.2 step 2).
	ReasonAffiliationLimit Reason = "affiliation-limit-n2-reached"
	// ReasonServingSystemUnknown: the system said to be serving the
	// affiliating user is neither this system nor an established
	// partner.
	ReasonServingSystemUnknown Reason = "serving-mc-system-unknown"
	ReasonNotAffiliated        Reason = "user-not-affiliated-to-the-group"
)

// Refusals about talkgroup patches (patch.go).
const (
	ReasonPatchUnknown       Reason = "patch-unknown"
	ReasonPatchAlreadyExists Reason = "patch-already-exists"
	// ReasonPatchTooFewGroups: a patch joins two or more groups. One
	// group is not a patch.
	ReasonPatchTooFewGroups   Reason = "patch-needs-at-least-two-groups"
	ReasonPatchDuplicateGroup Reason = "patch-names-the-same-group-twice"
	// ReasonPatchGroupAlreadyPatched: TS 23.280 clause 10.2.4.4 — the
	// groups to be regrouped must not already be regrouped into another
	// temporary group. This is what keeps two patches from forming a
	// cycle through a shared group.
	ReasonPatchGroupAlreadyPatched Reason = "group-already-in-a-live-patch"
	// ReasonPatchGroupIsTemporary: TS 23.280 clause 10.2.4.4 — none of
	// the groups to be regrouped may themselves be temporary groups.
	ReasonPatchGroupIsTemporary Reason = "group-is-itself-a-patch-temporary-group"
	// ReasonPatchOwnerMissing: no default owner. A patch nobody owns is
	// a patch nobody can tear down.
	ReasonPatchOwnerMissing Reason = "patch-owner-not-stated"
	// ReasonPatchLifetimeMissing: no default lifetime. A patch that
	// never expires outlives the incident it was made for.
	ReasonPatchLifetimeMissing Reason = "patch-lifetime-not-stated"
	// ReasonPatchControllerNotEligible: TS 23.280 clause 10.2.4.4 — the
	// controlling MC service server of the temporary group must be the
	// controlling server of at least one of the groups being regrouped.
	ReasonPatchControllerNotEligible Reason = "patch-controller-not-eligible"
	// ReasonPatchCrossSystemNotAllowed: TS 23.280 clause 10.2.4.4 makes
	// a temporary group spanning MC systems conditional on the policy of
	// the MC system allowing it. That policy is stated in Config, never
	// assumed.
	ReasonPatchCrossSystemNotAllowed Reason = "cross-system-patch-not-allowed-by-policy"
	ReasonPatchExpired               Reason = "patch-expired"
	ReasonNotPatchOwner              Reason = "not-the-patch-owner"
	ReasonGroupNotInPatch            Reason = "group-not-in-any-live-patch"
	// ReasonTransmissionIDMissing: Deliver needs the caller's own
	// identifier for the transmission, because that identifier is what
	// makes the fan-out idempotent and therefore loop-free.
	ReasonTransmissionIDMissing Reason = "transmission-id-not-supplied"
)

// Refusals about migration (migration.go).
const (
	// ReasonMigrationNotProvisioned: this system is the user's primary
	// and no permitted-partner list has been provisioned for that user.
	// TS 23.280 clause 5.2.9.1 puts that list in the user profile; an
	// absent list is not an empty list, and neither one permits
	// anything.
	ReasonMigrationNotProvisioned Reason = "migration-not-provisioned-for-user"
	// ReasonMigrationNotPermitted: TS 23.280 clause 10.6.3.3.1 step 6 —
	// the primary MC service server verifies migration to that partner
	// is permitted for that user with that profile.
	ReasonMigrationNotPermitted Reason = "migration-to-that-partner-not-permitted"
	// ReasonMigrationProfileIndexUnknown: the MC service user profile
	// index is a mandatory information element of the migration service
	// authorization request (TS 23.280 table 10.6.3.2.1-1) and must
	// name a profile this system provisioned.
	ReasonMigrationProfileIndexUnknown Reason = "migration-user-profile-index-unknown"
	// ReasonMigrantNotExpected: the partner-side initial authorization
	// check of TS 23.280 clause 10.6.3.3.1 step 2. The clause's NOTE 2
	// puts the criteria out of scope and offers a pre-configured list of
	// expected users as an example; this package uses exactly that.
	ReasonMigrantNotExpected Reason = "migrant-not-expected-by-this-partner-system"
	// ReasonMigrationRefusedByPrimary: the migration service
	// authorization response carried a failure Result (TS 23.280 table
	// 10.6.3.2.2-1).
	ReasonMigrationRefusedByPrimary Reason = "migration-refused-by-primary-mc-system"
	ReasonMigrationUnknown          Reason = "no-migration-recorded-for-that-user"
	// ReasonMigrationNotServiceAuthorised: TS 23.280 clause 10.6.3.3.1
	// NOTE 3 — the stored mapping is used for communication redirection
	// only after MC service authorization completes at the partner
	// system (steps 13 and 14).
	ReasonMigrationNotServiceAuthorised Reason = "migration-service-authorization-not-complete"
	// ReasonNotPrimarySystem: an operation reserved to the user's
	// primary MC system, attempted by a system that is not it.
	ReasonNotPrimarySystem Reason = "not-the-primary-mc-system-of-the-user"
	// ReasonNotAddressedToThisSystem: an information flow that names
	// some other MC system as its destination. Acting on it anyway is
	// how a request meant for a third system gets answered by the wrong
	// one.
	ReasonNotAddressedToThisSystem Reason = "request-not-addressed-to-this-mc-system"
	// ReasonIdentityMismatch: the two MC service IDs in a migration
	// information flow do not match the pair already recorded
	// (TS 23.280 table 10.6.3.2.2-1 NOTE: the response carries the same
	// IDs the request did).
	ReasonIdentityMismatch Reason = "migration-mc-service-id-mismatch"
)

// Fault is a refusal. Reason says which refusal it is, Detail says
// which concrete thing was missing or wrong, and Basis says where the
// rule comes from.
type Fault struct {
	Reason Reason
	Detail string
	// Basis is the specification clause the rule comes from, or the
	// literal words "operational practice" where this package chose the
	// rule because the specification leaves the criterion open. It is
	// never a clause that does not say the thing.
	Basis string
}

func (f *Fault) Error() string {
	if f.Basis == "" {
		return fmt.Sprintf("mcinterconnect: %s: %s", f.Reason, f.Detail)
	}
	return fmt.Sprintf("mcinterconnect: %s: %s (%s)", f.Reason, f.Detail, f.Basis)
}

// Unwrap exposes the Reason so errors.Is(err, ReasonX) works.
func (f *Fault) Unwrap() error { return f.Reason }

// refuse builds a Fault. basis is a clause citation or the words
// "operational practice".
func refuse(r Reason, basis, format string, args ...any) *Fault {
	return &Fault{Reason: r, Detail: fmt.Sprintf(format, args...), Basis: basis}
}
