<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# mmt-mcx — shared 3GPP Mission Critical Services library

Module `github.com/makemytechnology/mmt-mcx`. The MCX commons of the
MMT Studio product family: everything an MC application plane needs
below the application catalogue — identities, authentication, groups,
floor control, QoS invocation, the TS 33.180 security plane, and the
media formats — extracted (history preserved) from the railway
application plane's `railway-common` on 2026-09-03 so that the railway
plane (UIC FRMCS profile) and the public-safety plane consume one
implementation.

## Rules

- **Spec-mirroring.** Each package implements a normative text and
  cites the clause at the point of implementation. Behaviour that the
  spec leaves to configuration is a parameter; behaviour the spec
  fixes is fixed.
- **Catalogue-neutral.** No package knows an application by name.
  Application → MC service → priority is a `mcqos.Binding` supplied
  by the consuming product's catalogue.
- **No substituted defaults.** An unspecified service, an out-of-range
  priority, an unverifiable key: errors, never silent substitutions.

## Packages

| Package | Implements | Normative source |
|---|---|---|
| `mcxid` | MC identities: MC ID, MC service ID, group ID, system ID, functional alias; URI validation | TS 23.280 §8 · TS 33.180 · RFC 3986 |
| `mcxauth` | MC user authentication: OpenID Connect, JWKS, JWT/JWS verification, token exchange/introspection | TS 33.180 Annex B · RFC 6749 · RFC 7517 · RFC 7519 · RFC 7636 · RFC 7662 · RFC 8693 · TS 33.310 |
| `mcserver` | Minimal MC common-services server surface (configuration/group/identity front) | TS 23.280 · TS 33.180 |
| `mcgroup` | MC group membership and affiliation state | TS 23.280 · TS 24.379 |
| `mcpttfloor` | MCPTT floor control RTCP APP wire format | TS 24.380 |
| `mcoffnet` | Off-network (direct-mode) MCPTT — the gap PS-FEATURE-GAPS-2026-09-07.md §1.1 named as the largest: group call setup and release via a periodic call-controlling-peer announcement (also how a late joiner discovers an ongoing call), a distributed call-control role with timeout-based handover to the lowest-ID surviving peer when the controller falls silent, off-network floor control arbitrated between peers (priority queueing, emergency/imminent-peril pre-emption, maximum-hold reclaim) reusing the `mcpttfloor` wire format rather than a second encoding, and a pluggable `Bearer`: a working UDP-multicast bench transport, and a PC5/ProSe sidelink adapter that refuses to start (no sidelink radio stack in this build, `mciwf.NewAdapter`'s not-deployed pattern). TS 24.379 clause 15 and TS 24.380 clause 10 were not in this module's `specs/` to check the outer framing, election algorithm or timer identifiers against — the package doc comment states exactly what is spec-verified versus this package's own substantiated reconstruction | TS 24.379 clause 15 · TS 24.380 clause 10 (wire format via `mcpttfloor`, clause 8) · TS 23.303 §4 |
| `mclocation` | MC location management: Annex F.3 location-info body (configuration / request / report) for MCPTT, MCVideo and MCData, TS 23.032 point and arc coding, geofence maths, the §13.3 client (triggers, minimumReportInterval, on-demand, altitude-bounded areas) and the §13.2 participating function (configure, request, reports, named areas with responsible controller); floor-level (Z-axis) location — altitude coded per TS 23.032 §5.5/§5.6 with §6.3 direction+magnitude, §6.2/§6.4 uncertainty and §6.5 confidence, explicit provenance (GNSS/barometric/fused source, ellipsoid/MSL/floor-datum reference; a fix with no reading is never reported as altitude zero), and an optional building/floor designation, all carried in the Annex F.3.2 `<altitude>`/`<horizontalaccuracy>`/`<verticalaccuracy>` elements plus this package's own namespaced extension for what 3GPP leaves undefined | TS 23.280 §10.9 · TS 24.379 clause 13, Annex F.3 · TS 23.032 §5.4, §5.5, §5.6, §5.7, §6.1, §6.2, §6.3, §6.4, §6.5, §7.3.7 |
| `mciwf` | MC–LMR interworking function, MCX side: identity / group mapping, LMR-side adapter contract (loopback + explicit not-deployed stubs for TETRA / P25 / DMR / GSM-R / analogue FM), IWF-1 INVITE / MESSAGE composition (prearranged group call, private call, emergency alert), IWF-2 SDS via the mcdata client, session state | TS 23.283 · TS 29.379 · TS 29.582 |
| `mcgms` | MC group management key distribution: the GMS (owns groups and their GMKs, answers `SUBSCRIBE` for the `<GKTPs>` element, delivers the group key transport payloads in `NOTIFY`; rekey, retire, revoke) and the GMC (subscribes, verifies every GKTP as TS 33.180 §5.7.2 step 2 prescribes, keeps the GMKs, derives group SRTP material for transmission and from the MKI for reception); GKTP document, xcap-diff and resource-lists codecs. `mikey` gained the Annex E.6 Key Parameters payload (protected under the transported key, §8.5.4) and `BuildGroup` / `DeriveGroupReceiver` | TS 24.481 §6.3.13, §7.4, §7.7 · TS 33.180 §5.2.4, §5.7, §7.3, §7.4.2, §8.5.4, Annex E.2/E.6, F.1.5 · RFC 6665 · RFC 5874/5875 · RFC 4825/4826 |
| `mcconfig` | MC service configuration management as a document service — the operability blocker `mcgms`'s `Group` deliberately leaves open ("as far as key management needs it"): the MC service configuration, MCPTT user profile and MCPTT UE configuration documents (authorised services, group memberships and priority, emergency/imminent-peril/alert authorisation, on-network/off-network parameters, alias bindings) plus the TS 24.481 group document beyond keys (supported services, membership, pre-configured regroup/constituent-group targets); an HTTP CMS (`Server`/`Store`) for whole-document and named-subset retrieval, replace and delete with ETag versioning and conditional PUT staleness detection, cross-document validation with teeth (unsupported service, unknown constituent group, out-of-range priority), and an HTTP change-notification seam in place of the spec's SIP SUBSCRIBE/NOTIFY path | TS 24.484 clauses 5, 6.3, 8.2, 8.3, 8.4 · TS 24.481 §7.2 · RFC 4825 §7, §8, §11 |
| `rtpvideo` | H.264 / H.265 RTP packetiser and publisher (single NAL, FU-A / FU, Annex-B reader, SRTP hook, granted-SSRC override) | RFC 3550 · RFC 6184 · RFC 7798 |
| `mcvideo` | MCVideo: TS 24.581 transmission control codec (MCV0/MCV1/MCV2 RTCP APP, §9 fields and messages) with the §6.2.4 participant and §6.3.5 server state machines (implicit request, grant, reject, revoke, end, T100/T101 as configuration); `mcvideo-info` XML (Annex F.1) and the §6.2.1/§6.2.2 SDP offer/answer with the §4.3 media plane control channel and §14 fmtp attributes | TS 24.281 §6.2, §6.4, §10.2.2.2.1, Annex F · TS 24.581 §4.3, §6.2.4, §6.3.5, §9, §14 · TS 24.484 · RFC 5373 · RFC 4028 |
| `mcdata` | MCData standalone short data service over the signalling control plane: MONP information-element codec (SDS SIGNALLING PAYLOAD, DATA PAYLOAD, SDS NOTIFICATION), `mcdata-info` XML, SIP MESSAGE bodies and headers, and transport-agnostic `Server` (participating + controlling function with an RFC 3261 §10.3 registrar stand-in for the §7.3 binding) and `Client` (registration, originating/terminating SDS, DELIVERED/READ dispositions) procedures | TS 24.282 §6.2, §9.2.2, §11.1, §12.2, §15 · TS 24.379 Annex I · TS 24.484 · RFC 3428 · RFC 3841 · RFC 4826 · RFC 9562 |
| `rtt` | Real-time text: the ITU-T T.140 character stream (clause 6 repertoire, clause 7 control codes — Backspace, the LF / CR‑LF / U+2028 new‑line conventions, Addendum 1's U+FFFD missing-text marker) over the transport-agnostic `Sender` / `Receiver` pair implementing the RFC 4103 RTP payload for text conversation with RFC 2198 redundancy (primary plus configurable redundant generations, receive-side recovery of a covered loss and explicit reporting of one redundancy could not cover), a streaming UTF-8 decoder for a character split across packets, and the §7.2 SDP offer/answer for the text/t140 and red payload types | RFC 4103 · RFC 2198 · ITU-T T.140 (incl. Addendum 1) · RFC 3629 |
| `mcqos` | Mission-critical QoS invocation toward the 5G core AF (`/naf-session/v1`); MCPTT/MCVideo/MCData profiles; `Binding` for catalogue-supplied service + ReservPriority | TS 23.379 · TS 23.281 · TS 23.282 · TS 23.501 §5.7 · TS 29.514 §4.2.2, §5.6.3.4 |
| `appcat` | The application-catalogue loader both planes run (railway FRMCS Application Catalogue, public-safety MC application set): JSON document → validated `Catalog` (unique IDs, class / 5QI / ARP ranges, MC service binding) with lookup by ID and service, and the catalogue-neutral MC QoS binding `Binding` / `ForApp` (MC service type + ReservPriority from the entry's ARP; an ARP outside the TS 29.514 range is a catalogue error, never clamped). The planes keep only their JSON and a thin package with their name | TS 23.501 §5.7.2.2, §5.7.4 · TS 29.514 §5.6.3.4 |
| `kmsrun` | The KMS service both planes run: custody runtime (persistent ECCSI / SAKKE roots and a versioned TrK ring sealed by AWS KMS or an HSM helper, recipient-sealed TrK provisioning, rotation that fails closed), the in-memory store issuing ECCSI SSK/PVT and SAKKE RSK wrapped under the TrK, the Annex D handlers (Init / KeyProv / CertCache / Cert / Lookup / Redirect) and the HTTPS server. `Flags(Defaults)` fills a `Config`; the plane supplies its KMS URI, key names and certificate issuer | TS 33.180 §5.3, Annex D · RFC 6507 · RFC 6508 · RFC 3394 |
| `kmsmsg` | KMS provisioning XML messages and key-request/response | TS 33.180 Annex D · RFC 6507 · RFC 6508 |
| `kmssrv` | KMS HTTP server (KMS Init / KeyProv / CertCache) | TS 33.180 D.2.3–D.2.8 |
| `keycustody` | Encrypted, persistent KMS root material (ECCSI/SAKKE roots, TrK) with HSM/KMS-backed custody | TS 33.180 §5.3 |
| `mikey` | MIKEY-SAKKE key schedule and I_MESSAGE transport between MC clients | RFC 3830 · RFC 6043 · TS 33.180 Annex E |
| `sakke` | Sakai–Kasahara key encapsulation, Parameter Set 1, native implementation with RFC Appendix A known-answer tests | RFC 6508 · RFC 6509 |
| `eccsi` | Elliptic-curve identity-based signatures on NIST P-256 | RFC 6507 · TS 33.180 |
| `srtp` | SRTP protection of MCPTT/MCVideo media (AES-GCM profiles) | RFC 3711 · RFC 7714 · TS 33.180 §7 |
| `xmldsig` | XML Signature (HMAC-SHA256, ECDSA-SHA256, Canonical XML 1.0) for signalling protection | W3C XMLDSig · TS 33.180 §9 |
| `xmlenc` | XML Encryption (AES Key Wrap, AES-128-GCM) for signalling protection | W3C XMLEnc · RFC 3394 · TS 33.180 §9 |
| `sdp` | SDP parser/builder and offer/answer helpers | RFC 4566 · RFC 3264 · RFC 4585 · RFC 5888 · TS 24.379 |
| `amrwb` | AMR-WB octet-aligned RTP payload format (no codec) | RFC 4867 |
| `mcxsip` (nested module) | The SIP glue every plane mounts the MCX procedures with: RFC 3261 non-INVITE client transaction (Timer E/F) over the vendored SIP stack, `StartServer` / `StartClient` runners for the MCData server and client (registration refresh, expiry), the messenger (MESSAGE endpoint for location / alert / regroup bodies), the SDS emitter, and the GMS / GMC / KMS provisioning glue. A nested Go module because it depends on the SIP stack (`third_party/mmt-studio-core`); consumers `use` both `mmt-mcx` and `mmt-mcx/mcxsip` | RFC 3261 §10, §17.1.2 · RFC 3428 · TS 24.282 · TS 24.481 · TS 33.180 Annex D |
| `mcxsip/mcpttsrv` | The MCPTT server mount both planes run: terminating side of TS 24.379 (prearranged / broadcast group call, private call and ambient listening as optional services, clause 8 pre-established sessions, 9 / 9A affiliation and functional alias, 12 emergency alert, 16 regroup, 13.2 location management), TS 24.380 floor control over RTCP APP with the arbitration state machines, TS 33.180 end-to-end media security (MIKEY-SAKKE I_MESSAGE gate, SRTP-GCM, GMK group keying via the GMC), MC QoS invocation toward the 5G core AF, the LMR interworking hook. `Flags(prefix)` fills a `Config`; the plane supplies its sub-app `Policy` and application-catalogue QoS hooks | TS 24.379 · TS 24.380 · TS 24.481 · TS 33.180 §7 · TS 29.514 · TS 23.283 |
| `mcxsip/iwfsrv` | The LMR interworking service both planes run on `mciwf`: `/lmr/event` intake, IWF-1 SIP toward the MCPTT server (INVITE / BYE / CANCEL, emergency MESSAGE, terminating INVITE answer for MC-originated group calls), IWF-2 MCData clients per homed user, `/status` claims | TS 23.283 · TS 29.379 · TS 29.582 |
| `mcxsip/mcpttcli` | The MC client mount both planes' radios run (railway cab radio, public-safety responder / vehicle radio): initiator-side end-to-end keying (MIKEY-SAKKE I_MESSAGE, PCK, SRTP contexts), the group management client and GMK-keyed group media, the physical media session (ALSA / tone / pattern → AMR-WB → RTP / SRTP → speaker / WAV), the optional-service INVITE composition (private, ambient listening, broadcast) and the location management client. `Flags(prefix)` fills a `Config`; the plane owns the SIP UAC, its bearer, the /call surface and the location feed | TS 33.180 §7.2.2, §7.3, §7.5 · TS 24.481 §6.3.13.2.1 · TS 24.379 11.1, 6.2.8.2, clause 13.3 · RFC 4867 |
| `mcxsip/mcvideosrv` | The MCVideo server both planes run (railway track-side CCTV, public-safety control room): TS 24.281 video push termination with the TS 24.581 transmission control interface over the shared `mcvideo` state machine, RTP accepted only under the granted SSRC, and the GMK-keyed receive path (TS 33.180 7.3 / 7.5.2) through the group management client. `Flags(prefix, infix)` fills a `Config` | TS 24.281 §6.2, §10.2.2.2.1 · TS 24.581 §4.3, §6.3.5 · TS 33.180 §7.3, §7.5.2 · TS 24.481 §6.3.13.2.1 |
| `mcxsip/sipua` | Originating-side SIP UAC for MC radios: INVITE composition with Resource-Priority (TS 24.379 §6.2.8), AMR-WB SDP offer/answer or delayed offer, INVITE/BYE dialogs, remote BYE answered and reported | RFC 3261 · RFC 3264 · RFC 4412 · TS 24.379 §6.2.8 |
| `media` | The radio's physical audio path: ALSA capture / playback, AMR-WB encode / decode through ffmpeg subprocesses, tone / WAV sources and sinks, RFC 4867 storage-to-RTP framing; fails loudly without the binaries or devices | RFC 4867 · 3GPP TS 26.171 (G.722.2) |
| `cmd/sakke-check`, `cmd/sakke-keygen` | SAKKE runtime self-test and KMS master-secret generation tools | RFC 6508 Appendix A |

Specification PDFs are not part of this module; consumers keep them
under their own `specs/` (the railway plane's `specs/etsi-3gpp/` holds
TS 23.280, TS 24.379 and TS 33.180). TS 29.514 is cited from the 5G
core's own REL19 OpenAPI mirror.

## Consuming

Pin as a `third_party/mmt-mcx` git submodule and add to each consuming
module:

```
require github.com/makemytechnology/mmt-mcx v0.0.0
replace github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx
```

(and `use ../third_party/mmt-mcx` in the workspace `go.work`). A
product-specific catalogue adapts its entries to `mcqos.Binding` —
the railway plane's is `railway-common/frmcsqos`.

## Build

```bash
go build ./... && go test ./...
```

Go 1.21; two external dependencies (`golang.org/x/crypto`, and
`golang.org/x/net` for the off-network bench bearer's multicast loopback
control, which the standard library does not expose). The SAKKE
runtime build (`sakke-check`, `sakke-keygen`, race + fuzz gates) is
driven by the consuming product's `tools/sakke-runtime/build.sh`.

## Provenance

Extracted from `mmt-studio-railway-apps-go/track-side/libs/railway-common`
with `git subtree split`; the railway-only packages (UIC TS_APP,
FRMCS catalogue, ETCS/ERA subsets, SUBSET-137 key management) stayed
behind. History before 2026-09-03 is the railway plane's.
