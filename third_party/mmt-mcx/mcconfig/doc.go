// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcconfig implements MC service configuration management
// (3GPP TS 24.484) as a document service, and the constituent-group
// half of MC group management (3GPP TS 24.481 clause 7.2) that
// mcgms deliberately leaves unmodelled ("Group document ... as far
// as key management needs it" — mcgms.Group carries only members and
// a media-protection flag, nothing about supported services, group
// type or pre-configured regroup targets).
//
// Before this package, the only "configuration document" this estate
// had was a local JSON subset of a user profile read for one
// authorisation decision (mcxsip/mcpttsrv/services.go, citing
// TS 24.484 clause 8.3.2.7 informally). That is a call-time
// stand-in, not a provisioning surface: nothing can create, retrieve,
// update, delete or be notified of a real configuration document.
// This package is that surface.
//
// # Documents
//
// Four document types are modelled as real Go structs with XML
// marshalling — not as an opaque JSON or byte-slice blob — scoped to
// the elements that matter operationally rather than the full
// several-hundred-element schemas TS 24.484/24.481 define:
//
//   - ServiceConfigDocument (TS 24.484 clause 8.4, AUID
//     "org.3gpp.mcptt.service-config"): the domain-wide minimum alias
//     length, the three mandatory resource-priority bindings
//     (emergency / imminent-peril / normal, IETF RFC 8101) and the
//     functional-alias catalogue (max simultaneous activations,
//     takeover).
//   - UserProfileDocument (TS 24.484 clause 8.3, AUID
//     "org.3gpp.mcptt.user-profile"): the identity and alias
//     bindings, the MC services the user is authorised for, the
//     ruleset actions this estate actually consumes (private call,
//     ambient listening, regroup, broadcast — the same authorisations
//     mcxsip/mcpttsrv/services.go reads from JSON today), emergency /
//     imminent-peril / emergency-alert authorisation, and the
//     on-network / off-network group memberships with their relative
//     presentation priority (clause 8.3.2.7, corresponding to
//     TS 24.483 clauses 5.2.48B7 / 5.2.53B).
//   - UEConfigDocument (TS 24.484 clause 8.2, AUID
//     "org.3gpp.mcptt.ue-config"): per-UE simultaneous call/
//     transmission limits, the prioritised group list
//     (group-priority-hierarchy, clause 8.2.2.6: an integer in
//     [0,7]), and the on-network relay parameters.
//   - GroupConfigDocument (TS 24.481 clause 7.2, AUID
//     "org.openmobilealliance.groups" per clause 7.2.3 citing
//     OMA-TS-XDM_Group-V1_1_1, documents addressed by a group ID
//     under the global tree's "byGroupID" subdirectory per clause
//     7.2.10.2): the group's supported MC services (the
//     <supported-services> enabler list, clause 7.2.2), its members,
//     its on-network group priority (clause 7.2.4.2 priorityType,
//     [0,255]), and its constituent-group list (the
//     <constituent-MCPTT-group-IDs> of an <on-network-temporary>
//     element, clause 7.2.4.2) so that pre-configured regroup targets
//     can be defined ahead of time instead of read ad hoc from
//     incoming XML. This document is the group-configuration
//     counterpart to mcgms.Group, not a replacement for it: mcgms
//     still owns GMK distribution; this package owns everything else
//     TS 24.481 clause 7.2 puts in the group document.
//
// # What of XCAP (RFC 4825) this package implements
//
// TS 24.484 clause 6.3 builds configuration management directly on
// XCAP. Implemented, against a document addressed by its AUID and
// selector (Server, Store):
//
//   - Retrieve a document (RFC 4825 §7.1 / TS 24.484 clause 6.3.3):
//     HTTP GET of the whole document.
//   - Retrieve a named subset: HTTP GET of "<selector>/~~/<part>"
//     where <part> is one of a fixed, per-document-type list of
//     top-level components (e.g. a user profile's "aliases" or
//     "on-network", a group's "members" or "supported-services").
//     The returned bytes are the literal XML of that sub-element as
//     it appears inside the whole document.
//   - Create or replace a document (RFC 4825 §7.2 / TS 24.484 clause
//     6.3.2, 6.3.4): HTTP PUT, validated before it is stored.
//   - Delete a document (RFC 4825 §7.3 / TS 24.484 clause 6.3.5):
//     HTTP DELETE.
//   - Entity-tag versioning and conditional PUT (RFC 4825 §8): every
//     stored document carries a monotonically increasing version
//     served as an ETag header; PUT with an If-Match header that does
//     not match the stored version is refused 412 (Precondition
//     Failed) so a client can tell whether its copy is current before
//     it overwrites someone else's change.
//   - XCAP error responses (RFC 4825 §11): a missing document is
//     <xcap-error><not-found phrase="..."/></xcap-error> with HTTP
//     404; a document that fails validation is
//     <xcap-error><constraint-failure phrase="..."/></xcap-error>
//     with HTTP 409, using the same "phrase" wording TS 24.484's own
//     validation-constraint clauses (8.2.2.6, 8.3.2.6, 8.4.2.6) quote
//     verbatim for their conflict responses.
//
// Deliberately NOT implemented, because this estate has no consumer
// for it yet and building it unverified would be worse than refusing
// it explicitly:
//
//   - The general XCAP node-selector / attribute-selector / namespace-
//     binding grammar (RFC 4825 §6.3; TS 24.484 clauses 6.3.6–6.3.12:
//     element and attribute creation/deletion/fetching, namespace
//     binding fetching). Only whole-document and named-subset GET/PUT
//     are implemented — see "Retrieve a named subset" above.
//   - The xcap-caps discovery document (RFC 4825 §8) and XCAP root
//     auto-discovery. A consumer supplies the XCAP root and document
//     selectors directly, the same way mcgms.Config.XCAPRoot is
//     supplied directly rather than discovered.
//   - The resource-lists subscription-proxy fetch of multiple
//     documents in one SUBSCRIBE (TS 24.484 clause 6.3.13.2.2 (b)).
//     mcgms already implements exactly this machinery (ParseResourceList,
//     MarshalXCAPDiff) for its own GKTP document; a consumer that
//     needs it for configuration documents should reuse those helpers
//     against this package's documents rather than have it rebuilt
//     here.
//
// # Change notification
//
// TS 24.484 clause 6.3.13 notifies a change to a configuration
// document exactly the way mcgms notifies a GKTP change: a SIP
// SUBSCRIBE to the document's XCAP selector, answered with SIP NOTIFY
// carrying an application/xcap-diff+xml body (IETF RFC 5875). That
// path needs a SIP transport and is NOT built in this package, which
// is HTTP-only; a product plane that needs the literal SIP path
// should mount mcgms's SUBSCRIBE/NOTIFY plumbing (its Server,
// mcdata.Transport and the mcxsip runners) beside this package the
// same way it already does for GKTP, addressing this package's
// documents instead of mcgms.Document.
//
// What this package builds instead is an HTTP notification seam:
// Server.Subscribe registers a callback URL against a document
// selector, and every successful PUT or DELETE delivers an HTTP POST
// of the new document body (or, for a deletion, an empty body with a
// Deleted header) to every callback registered for that selector, so
// a client learns of a change instead of polling. It is a seam, not a
// claim of spec conformance: the wire format is this package's own,
// not RFC 5875's xcap-diff-over-SIP-NOTIFY.
//
// # No silent defaults
//
// Every refusal in this package — a missing document, a malformed
// document, a priority outside its range, a profile authorising a
// service its group does not support, a regroup naming an unknown
// constituent group, a stale conditional write — is returned as an
// explicit, named fault (Fault) with a message that says what is
// wrong. Nothing here substitutes a default for an absent or invalid
// value.
package mcconfig
