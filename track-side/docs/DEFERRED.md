# Deferred tracks

Work items that require external inputs, independent assurance, or substantial spec-
reading beyond what fits stdlib-only implementation.

The canonical cross-application classification is
[`../../docs/GAP-AUDIT.md`](../../docs/GAP-AUDIT.md). The active software
items are complete MIKEY I_MESSAGE authentication and voice SRTP, ATP/ATO
ALE/CFM adoption, the RBC-to-RBC safe-connection scheduler and safety-layer
integration, replacement of the bench PKI, oneM2M production security,
remaining KMS signing/state custody, and TRDP message-data/discovery. Physical,
licensed, SIL, operator, and accredited-lab items remain external assurance.

## External production inputs (fail-closed integration is implemented)

### SAKKE — functional integration resolved; assurance remains

`libs/railway-common/sakke` now implements RFC 6508 and RFC 6509 Parameter Set
1 in repository-owned Go code using only the standard library. It includes KMS
master-key generation/loading, public-key and RSK issuance, SSV encapsulation
and derivation, full point/subgroup checks, RSK pairing validation, and the
published Appendix A known-answer tests. KMS and CCTV use this native runtime;
no commercial SAKKE helper or external cryptographic package is required.

The remaining production-assurance item is an independent cryptographic and
side-channel review. Go `math/big` is not constant-time, so this runtime is
valid functional/interoperability evidence but must not be represented as a
side-channel-hardened production cryptographic module. See
`tools/sakke-runtime/SECURITY-REVIEW.md`.

### MCPTT SIP, SDP, and floor control (TS 24.379 / TS 24.380)

**Implemented for the declared Release 19 selected profile:** VAS implements
pre-established session INVITE/UPDATE/BYE (§8), affiliation
PUBLISH/SUBSCRIBE/NOTIFY (§9), functional-alias activation and status (§9A),
emergency-alert MESSAGE/receipt/cancellation (§12), and preconfigured regroup
creation/removal/notification (§16). The controlled tester profile is
`FRMCS-TS24379-R19-SELECTED-1`.

The on-network basic floor path is no longer a three-priority holder/queue
shortcut. VAS now negotiates the TS 24.380 media-plane control channel using
`m=application <port> udp MCPTT` and `mc_floor_ssrc`, parses and emits RTCP
APP `MCPT` messages, and implements the clause 6.3.4 general states plus
clause 6.3.5 per-participant basic states. It covers grant, deny, queue
position, queued cancellation by Floor Release, priority pre-emption through
pending Floor Revoke, T1/T2/T3/T20, media stop/resume, and two-step release.
Received RTP drives the permission check and media timers.

There is no
`mmt-studio-core-go/services/mcx/mcptt/floor.go` in this workspace. Earlier
text saying VAS could adopt a complete state machine from that path was
incorrect and has been removed.

**Profile boundary, not a missing implementation claim:** dual-floor,
multi-talker, off-network, MBMS/MBS distribution, inter-system non-controlling
functions, and private/ambient/broadcast/chat/first-to-answer services are
optional product profiles and are not claimed by
`FRMCS-TS24379-R19-SELECTED-1`.
### SRTP media plane - transform implemented

SDP offer/answer is wired for all four VAS clients. The stdlib-only
`libs/railway-common/srtp` RFC 3711 AES-CM/HMAC-SHA1-80 transform is wired
into the on-board CCTV publisher through mounted key material.

**Resolved receiver:** VAS binds the advertised RTP port, parses RTP v2 and
RFC 4867 octet-aligned AMR-WB CMR/TOC/speech frames, exposes counters, and can
write append-only JSONL evidence. `TC-VAS-204` proves the live path.

**External input:** a selected cab-radio codec plus microphone/speaker must
produce and play real speech. The tester's `audio` certification scope binds
those HIL captures to their device and codec implementation. Native SAKKE-derived GMK/PCK delivery into CCTV SRTP is implemented; physical AMR-WB capture/playback remains HIL input.

## Protocol status and remaining production integrations

### Full ETCS Subset-026 language and track-message processing - RESOLVED

`libs/railway-common/subset026` implements all 43 Baseline 4 radio-message
envelopes and all 67 chapter-7 packet definitions (57 track-to-train and 10
train-to-track). Packet bodies are no longer opaque: the codec validates and
round-trips conditional fields, nested `N_ITER` data sets, application bit
strings, text length, `Q_SCALE`, special packets 0/255, duplicate rules, and
media placement.

The same package implements the chapter-8 50-bit Eurobalise and 33-bit
Euroloop user-data headers, packet-255 termination, balise-group assembly in
`N_PIG` order, missing/conflicting telegram and `M_MCOUNT` checks, packet-134
loop announcement, and deterministic reference-state processing for Movement
Authorities, linking, gradient/static-speed profiles, TSRs and track
conditions. Both ATP bearers direction-check the radio messages inside
Subset-037-3 DATA/HP_DATA PDUs; the on-board ATP runtime also transactionally
applies decoded RBC packets and accepts exact-bit Eurobalise/Euroloop user data
through bounded status-server endpoints.

The repository does not label the reference state processor as a SIL EVC/RBC.
SUBSET-036 physical Eurobalise coding/air-gap hardware, odometry and braking
hardware, vendor fail-safe architecture, and an independent safety case are
certification boundaries rather than unimplemented packet semantics.

### Production KMS custody and TrK rotation - RESOLVED

`libs/railway-common/keycustody` persists ECCSI and SAKKE roots plus a
versioned TrK ring in an authenticated encrypted envelope. AWS KMS mode uses
HSM-backed envelope encryption; the helper mode supports PKCS#11/CNG/TPM or a
network HSM. Rotation writes recipient-sealed non-overwriting provisioning
artifacts before activation, retains the old TrK only for the configured
in-flight overlap, and clears cached user credentials so they are rewrapped
under the active key. See `services/kms/KEY-CUSTODY.md`.
## Subset-specific completeness (what's implemented vs reserved)

### Subset-098 (RBC-RBC SAI)

The former implementation and documentation were not standards-correct: they
invented SenderID/ReceiverID fields and a trailing CRC-32C. Subset-098 defines
neither. The codec now uses the actual one-octet message types, uint16 sequence
number, mutually exclusive TTS or EC fields, 10 ms timestamp units, and the
specified sequence-gap policy. It fails closed until TTS clock-offset bounds
are established. Integrity/authentication belongs to the Euroradio Safety
Layer below SAI; only the ALEPKT header has the published FCS-16 checksum.

The alleged “site-specific SUBSET-098 CRC polynomial” is therefore deleted as
a residual: it is not a requirement in the available Subset-098 v3.0.0.
A complete live RBC-RBC safe connection still requires the five-message TTS
offset-update scheduler (or the mutually exclusive EC-cycle scheduler), the
Euroradio Safety Layer, Subset-146 security, and independent SIL assurance.
Those are functional/safety-system integration and external assurance, not a
one-line CRC substitution.
### Subset-147 (consist network)

Implemented: IEC 61375-2-5 URI form
(`deviceName.functionName@vehicleID.consistID.trainID`), TRDP
Process Data bench framing with **CRC-32C (Castagnoli)** checksum.
This detects accidental bench-frame corruption; it is not
a Safe Data Layer or SIL safety code.

**Not implemented:** TRDP Message Data (MD) request/response, IEC
61375-2-3 service discovery, and a certified Safe Data Layer. The selected
train-vendor safety implementation and accepted safety case define that
boundary; it is not a site-specific Subset-098 CRC substitution.

### Subset-037-3

Subset-037-3 explicitly covers transmission over FRMCS **without safety
responsibility**. It does not define a TTS safety layer. ETCS safety is a
separate Subset-037-2 Safety Functional Module and security is specified by
Subset-146; ATO does not acquire a Subset-098-style TTS layer from
Subset-037-3.

The repository now implements the normative Class-D ALEPKT selected by
Subset-037-3 table 8: ten-octet header, CRC-CCITT-FALSE FCS-16 with every
published Subset-098 table 14 vector, AU1/AU2/data/disconnect packet types,
uint16 transport sequencing, stream reassembly, T-CONNECT/T-DATA/
T-DISCONNECT primitive ordering, and the 5-second FRMCS connection-
establishment deadline.

The older `PDU` UDP envelope is retained as an explicitly deprecated tester
compatibility shim; it is not the Subset-037-3 wire format and cannot be cited
as conformance evidence. Production ATP/ATO transport migration must use the
new ALE/CFM API over the specified TCP/TLS ports (ETCS 7913, ATO 7914), with
ETCS AU1/AU2 supplied by the separate safety module.
## Release gates that repository code cannot close

These are deliberately not represented as missing runtime features:

- **SAKKE side-channel assurance:** the repository-owned RFC 6508/6509
  implementation is functionally tested, but Go `math/big` is not
  constant-time. An independent cryptographic/side-channel review or a
  constant-time rewrite is required before a hardened-module claim.
- **SIL safety case:** hazard analysis, probabilistic integrity allocation,
  tool qualification, traceability, independent verification, and the
  assessor's acceptance are controlled assurance artifacts. No unit test can
  manufacture SIL approval.
- **External homologation:** vendor EVC/RBC/cab-radio/camera interoperability
  and accredited-lab witnessing require the physical DUT, declared firmware,
  lab configuration, and signed report. Internal spec-cited benches remain
  pre-homologation evidence and are labelled accordingly.

The earlier “site-specific Subset-098 CRC polynomial” item is not in this list
because it is not present in Subset-098 v3.0.0.
## Implementation quality / interop

### C14N 1.0 completeness

The `xmldsig.Canonicalise` implementation covers the inclusive C14N
1.0 profile needed by the KMS / KRR schemas: namespace inheritance,
sorted attributes, default-namespace handling, comments dropped,
open/close tag normalisation. It does NOT implement:

- DOCTYPE / entity expansion (spec schemas don't use it).
- Exclusive C14N (REC-xml-exc-c14n — different semantics).
- The `with Comments` variant.

Sufficient for interop with any peer using the same C14N profile.
Different C14N implementations may produce byte-different outputs,
which would break signature verification — test against the target
peer before deployment.

### JWKS `kid` rotation timing

`mcxauth.JWKSClient` refreshes on a missing `kid`, with a 30-second
cooldown (configurable via `MinRefreshInterval`). That's enough for
normal rotation, but edge cases — a key rotated *out* mid-flight
while still returning success from the IdMS — can still cause brief
verification failures. A more robust implementation would track
"recently-seen" kids with an expiry and refresh proactively; for now
the spec-mandated exp-based retry is sufficient.
