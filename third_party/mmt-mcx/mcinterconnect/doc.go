// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcinterconnect models interconnection and migration between
// two 3GPP mission-critical systems: 3GPP TS 23.280 clause 5.2.9
// (migration), clause 5.2.10 (interconnection), clause 10.2.7 (group
// configuration for interconnection), clause 10.2.4.4 (group regroup
// rules), clause 10.8.3.2 (affiliation to a group defined in a partner
// MC system) and clause 10.6.3 (migration service authorization), with
// the security preconditions of TS 33.180 clause 5.2.7 (multiple
// security domains) and clause 11.1 (interconnection security).
//
// This is the gap recorded as section 1.5 of the public-safety feature
// register (docs/PS-FEATURE-GAPS-2026-09-07.md): "Interconnection and
// migration between MC systems (TS 23.280) — ABSENT. No
// interconnection server, no migration procedure." The register makes
// the point sharply: the digital twin already models
// ps11-multiagency-interop with eleven talkgroups from six agencies
// including two land-mobile-radio patches, while the stack could
// neither interconnect two MC systems nor patch talkgroups. This
// package closes the modelling half of that gap and nothing else; see
// "What a deployment still cannot do" below.
//
// # How this differs from mciwf
//
// mciwf is the interworking function toward a legacy land-mobile-radio
// system (TS 23.283): one side of it is not a 3GPP MC system at all,
// and identities have to be derived for LMR users and talkgroups. This
// package is the other case entirely — both sides are 3GPP MC systems,
// each with its own MC system identity (TS 23.280 clause 8.1.4), its
// own security domain (TS 33.180 clause 5.2.8.1.2) and its own users,
// and the questions are which system is authoritative for what, and
// what has actually been agreed and established between them. Nothing
// here maps an identity to a radio ID, and nothing in mciwf knows what
// a partner MC system is. A deployment that bridges an MC system both
// to a P25 patch and to a neighbouring MC system needs both packages.
//
// # The model
//
// A Registry is one MC system's own view: its identity, its security
// domain, the partner systems it has declared, the groups it knows,
// the live patches and the migrations it is a party to. Everything is
// stated from that system's point of view, which is why a procedure
// that spans two systems has a primary-side method and a partner-side
// method rather than one method with a role flag.
//
//   - Partner systems (partner.go). A partner is declared with its MC
//     system identity, its security domain, whether it requires
//     topology hiding (TS 23.280 clause 5.2.10.7) and the migration
//     agreement in force (clause 5.2.9.1: migration between two MC
//     systems is bilateral or unilateral by business agreement). It
//     becomes usable only after Establish succeeds, which requires IP
//     connectivity (clause 5.2.10.2) and the partner's KMS certificate
//     (TS 33.180 clause 5.2.7.3: to encrypt to an entity in another
//     security domain the sender looks up that domain's KMS
//     certificate; without it there is nothing to encrypt to). A
//     partner whose certificate has not been obtained is refused by
//     name, because that is the case that otherwise fails silently at
//     the first group-keyed transmission across the boundary rather
//     than at configuration time.
//
//   - Groups (group.go). Every group has a home MC system. The home
//     system is authoritative for the group's membership and for its
//     keying (TS 23.280 clause 10.2.7.1: the group management server
//     in the primary MC system of the group provides the configuration
//     to the partner, and may withhold parts of it; clause 5.2.10.5:
//     the group home MC system provides the controlling function for
//     group calls in that group; TS 33.180 clause 11.1.2.2: the GMK is
//     transferred from the primary GMS to the partner GMS, which then
//     distributes it onward). This package therefore refuses a
//     membership change or a GMK transfer attempted by a system that
//     is not the group's home, and a partner user's affiliation is
//     authorised against the home's member list, never against a list
//     the partner supplies.
//
//   - Patches (patch.go). "Patch" is the public-safety word; 3GPP's
//     construct is group regroup — temporary group formation, TS 23.280
//     clause 10.2.4, with the rules of clause 10.2.4.4. Loop
//     prevention is taken from those rules (a group already regrouped
//     into a temporary group cannot be regrouped again, and a
//     temporary group cannot itself be regrouped) and made structural:
//     a group belongs to at most one live patch, and fan-out is
//     computed per transmission rather than per hop, so a relay that
//     re-injects delivered traffic receives an empty delivery set
//     instead of a second copy. See Deliver.
//
//   - Migration (migration.go). A user whose primary MC system is A
//     obtaining service from partner system B: TS 23.280 clause
//     10.6.3, the four information flows of clause 10.6.3.2 and the
//     fourteen-step procedure of clause 10.6.3.3.1. The primary
//     retains the user profile (clause 10.1.4.4), retains the right to
//     de-authorise the migration at any time (clause 10.6.3.2.3) and
//     holds the mapping between the two MC service IDs (clause
//     10.6.3.3.1 step 7). Communication redirection applies only after
//     service authorization completes at the partner (clause
//     10.6.3.3.1 NOTE 3), so RedirectTarget refuses before that.
//
// # No silent defaults
//
// Nothing in this package substitutes a value for one that was not
// configured. There is no default partner, no default lifetime, no
// default clock, no implied trust and no "unknown means allowed".
// Every refusal is a *Fault carrying a Reason that names the missing
// or violated thing, and Reason is itself an error so a caller can
// distinguish refusals with errors.Is rather than by matching strings.
// Where a rule comes from a clause the Fault says which clause; where
// this package chose a rule because the specification leaves the
// criterion open, the Fault says "operational practice" instead of
// citing something that does not say it.
//
// # What is NOT modelled
//
// This package is state and decisions. It defines no wire protocol,
// and it deliberately stops short of encoding one rather than
// inventing a plausible-looking encoding that no peer would accept:
//
//   - No transport at all. There is no MCX-1 reference point, no SIP-3
//     or HTTP-3 interface, no MC gateway server, no interconnection
//     signalling proxy, no inter-domain SPK and no topology hiding
//     (TS 33.180 clause 11.1.3). A partner may be declared as
//     requiring topology hiding, and this package then refuses to
//     establish it without a gateway address, but it hides nothing
//     itself: no address is rewritten anywhere.
//
//   - No encoding of the information flows. The tables of TS 23.280
//     clauses 10.6.3.2.1 to 10.6.3.2.4 and the group-configuration
//     exchange of clause 10.2.7 are modelled as Go structs carrying
//     the mandatory information elements. They are not marshalled to
//     any on-the-wire representation, and TS 23.280 is a stage-2
//     document that does not define one.
//
//   - No key material moves. RecordGMKTransfer records that the
//     inter-GMS GMK transfer of TS 33.180 clause 11.1.2.2 has happened;
//     it does not perform it. Nothing here builds the Group Key
//     Transport payload encrypted to the partner GMS's identity. That
//     is mcgms's machinery, and mcgms today keys members within one
//     system only.
//
//   - No KMS certificate is validated cryptographically. A recorded
//     certificate is checked for the things a configuration error gets
//     wrong — that its KmsUri is the partner's declared security
//     domain, that it is an External rather than a Root certificate
//     (TS 33.180 D.3.2.2), that it is not marked revoked and that it
//     is inside its validity window. Its XML signature is not
//     verified, its ECCSI and SAKKE parameters are not checked, and no
//     certificate is fetched: the caller obtains it (kmsmsg parses the
//     KmsCertCache, kmsrun serves it) and hands it in.
//
//   - No KMS redirect responses (TS 33.180 clause 5.2.8). A partner
//     whose security domain is unacceptable is refused at declaration
//     time; there is no negotiation of an acceptable (initiator KMS,
//     receiver KMS) pair at call time.
//
//   - No identity management. The access tokens of TS 33.180 clause
//     5.1.5 and the Element for Authenticating Requests of clause 9.6
//     are not issued, carried or verified. Migration authorisation
//     here is the stage-2 decision of TS 23.280 clause 10.6.3.3.1
//     steps 2 and 6, not the token validation those steps also do.
//
//   - No media. Deliver returns the set of groups a transmission must
//     reach. Nothing in this package carries RTP, floor control or SDS
//     to them; that remains mcxsip, media and the MC service servers.
//
//   - No off-network interconnection, and no PLMN or SIP-core
//     provisioning (TS 23.280 clauses 5.2.9.2 and 5.2.9.3 are bearer
//     and business provisioning, not application state).
//
//   - No recording. TS 23.280 clause 5.2.9.1 notes that a migrated
//     user's media may need to be routed home for recording and then
//     puts recording out of scope; register section 1.4 records the
//     absence of any evidentiary recording in this estate. Nothing
//     here changes that.
//
// # What a deployment still cannot do
//
// With this package alone a deployment still cannot interconnect two
// MC systems. No plane mounts it, no server speaks it to a peer, and
// two real systems remain unable to exchange a single interconnection
// message. What it can do is hold the state and make the decisions
// correctly once a transport exists, and refuse — by name, at
// configuration time — the trust and authority errors that would
// otherwise surface as silent failures in the field.
package mcinterconnect
