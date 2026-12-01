// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcrecord is the evidentiary-recording primitive for
// mission-critical traffic: a description of what happened on an MC
// service, appended to a hash-chained, append-only log so that a
// later reader can tell whether the log has been altered, together
// with a retention policy that says when each class of record is due
// for disposition and a tombstone that records the disposition inside
// the same chain.
//
// It closes the library half of gap §1.4 ("Evidentiary recording,
// retention and chain of custody") of the public-safety feature
// register, docs/PS-FEATURE-GAPS-2026-09-07.md, which found that no
// call recording, evidentiary store or retention policy existed
// anywhere in the estate.
//
// # What this package does NOT do
//
// State this first, because the gap this package closes is narrower
// than the words "evidentiary recording" suggest.
//
//   - It does not capture media. Nothing in this estate captures RTP.
//     There is no recorder, no tap on the media path, no container
//     writer. A Record carries at most a MediaReference — a URI, a
//     SHA-256 of the referenced object and its length — to media that
//     some other component captured and stored. If no such component
//     exists, every record this package holds is metadata about a
//     session whose audio, video or text was never retained.
//
//   - It does not make a recording admissible. Register §1.4 records
//     the compounding problem: the public-safety video path carries
//     clear RTP and does not declare that in /status (audit findings
//     PSF-11 and XP-02). Media lifted off a clear-RTP path has no
//     cryptographic binding to its source, so a recording made from
//     it is not admissible-grade whatever this package does with the
//     digest afterwards. Record.AdmissibilityCaveats reports that
//     condition rather than hiding it; the package does not refuse
//     such a record, because refusing it would only mean the
//     recording is not written down.
//
//   - The chain is unkeyed. Each entry's digest covers its
//     predecessor's digest (SHA-256), so removing or altering an
//     entry in the middle is detectable by re-walking the chain. It
//     is not a signature: anyone able to rewrite the whole log can
//     recompute every digest and produce a self-consistent forgery.
//     Tamper-evidence therefore depends on the head digest being
//     witnessed somewhere the same party does not control — a
//     write-once store, a countersigning timestamp authority
//     (IETF RFC 3161), or a second custodian. None of those is
//     implemented here, and the package makes no claim that a chain
//     it produced is proof of anything on its own. This is general
//     evidentiary practice, not a 3GPP requirement; no 3GPP clause is
//     cited for it because none applies.
//
//   - Re-walking the chain cannot detect truncation of its tail.
//     Deleting the last N entries leaves a shorter chain that verifies
//     perfectly, because every remaining link is intact. Only a head
//     digest held outside the log — the same external witness the
//     previous point requires — reveals that entries once existed
//     beyond the current end. Alteration and removal in the middle of
//     the chain are detected; loss of the end is not.
//
//   - It is not lawful interception. 3GPP TS 33.127 / TS 33.128
//     define a separate architecture with its own delivery
//     interfaces, and none of it is implemented here or elsewhere in
//     the estate. Agency recording of its own traffic and lawful
//     interception of a third party are different legal objects; do
//     not use this package for the second.
//
//   - It does not encrypt records at rest. Entries are stored as
//     plaintext JSON lines under POSIX 0600. keycustody seals key
//     material; nothing seals these records. An operator who needs
//     confidentiality must place the store on an encrypted volume.
//
//   - It has no access log, no legal hold and no redaction. Who read
//     a record, a hold that suspends disposition pending litigation,
//     and the removal of one participant's contribution from an
//     otherwise retained record are all absent. A deployment with a
//     litigation-hold obligation cannot meet it with this package.
//
//   - It deletes nothing. Dispose appends a tombstone naming what was
//     disposed of and under which policy. The media object the record
//     points at lives outside this package and must be destroyed by
//     whatever holds it. The chain is append-only by construction: a
//     chain with a record silently removed from it is not a chain of
//     custody, so the recording entry always remains and the
//     tombstone is what changes.
//
// # What it does model
//
// A Record answers the questions an agency has to be able to answer
// later: which MC service carried the traffic (MCPTT, MCVideo,
// MCData or RTT), which session it was and whether that session was a
// group, broadcast-group or private one, who took part and under
// which MC service IDs (3GPP TS 23.280 §8.1.2, §8.1.3), when it
// started and ended in wall-clock terms and — required, never
// inferred — which clock those readings came from, which floor or
// transmission-control transitions occurred (TS 24.380 for MCPTT
// floor control, TS 24.581 for MCVideo transmission control), and
// where the media went if it went anywhere.
//
// TS 23.280 §10 (common functional architecture) is the source of the
// identity and group vocabulary used here. It does not define a
// recording function; the record's shape is drawn from what a
// public-safety agency must produce on request, which is a matter of
// records-management practice rather than of any 3GPP clause, and is
// labelled as such at each point where it matters.
//
// # No silent defaults
//
// Nothing in this package substitutes a value for one the caller did
// not supply. A record with no clock source, no originating
// participant, no retention class, or a retention class for which the
// policy set holds no policy is refused with an error naming exactly
// what is missing. A chain cannot be created without a policy set,
// because a record that cannot be disposed of should not be accepted
// in the first place.
package mcrecord
