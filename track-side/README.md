# MMT Studio Railway Apps — Track-side (Go)

Trackside FRMCS applications, implemented in Go against UIC FRMCS
v2.1.0 and the 3GPP / ERA spec suites. Sibling workspace to
`../on-board/`; both share `../specs/`.

## Layout

```
services/
  pki/   kms/                          Tier 1 — security / key material (kms = the shared mmt-mcx/kmsrun runtime + the SUBSET-137 Home-KMC hook)
  vas/   tcms/  pis/                   Tier 2 — voice subsystem + train/passenger
                                         (vas = the shared MCPTT server mount third_party/mmt-mcx/mcxsip/mcpttsrv + the four
                                          FIS Figure 2 sub-apps, the FRMCS catalogue binding and the TS_APP bootstrap)
  trackside-warning/                   Tier 2 — trackside maintenance warning
  advisory-messaging/                  Tier 2 — critical + driver advisory messaging
  mcdata/                              Tier 2 — MCData server (TS 24.282 SDS) the messaging apps ride
  incident-bridge/                     Tier 2 — incident bridge (the shared mmt-app-commons/incidentbridge service with the OCC persona + TMS / Rail Madad adapters)
  mciwf/                               Tier 2 — LMR interworking function (the shared mmt-mcx/mcxsip/iwfsrv service on mmt-mcx/mciwf; legacy sides are explicit adapter contracts)
  cctv/                                Tier 3 — video FRMCS application (the shared MCVideo server mount mmt-mcx/mcxsip/mcvideosrv)
  ato/   atp/                          Tier 4 — automatic train operation + protection
  frmcs-bridge/                        IoT plane bridge — oneM2M (mmt-m2m CSE) → FRMCS service endpoints
oam/                                   logger, otel, health
db/                                    migrations + crud per app
webservice/                            chi + pongo2 + panels
libs/railway-common/                   railway-only shared helpers
  tsapp/                                 FFFIS TS_APP client (HTTP/2, JSON, SSE, mTLS 1.3)
  frmcsapp/                              Service bootstrap: flags, Local Binding, event loop, Registry, Router; /status on mmt-app-commons/statusserver
  frmcscat/                              FRMCS Application Catalogue JSON on the shared mmt-mcx/appcat loader (type aliases)
  frmcsqos/                              One-line wrapper over mmt-mcx/appcat Binding / ForApp
  kmc137/                                UNISIG SUBSET-137 v4 binary Home-KMC/KMAC entity protocol + key DB checksum
  subset026/                             ETCS language — Euroradio message envelopes + packet bodies
  subset037/                             ERA Subset-037-3 Class-D ALE/CFM (legacy UDP shim deprecated)
  subset098/                             ERA Subset-098 RBC-RBC Safe Communication (SAI) framing
  subset147/                             ERA Subset-147 consist-network addressing + TRDP PD
../third_party/mmt-mcx/                shared 3GPP MCX commons (submodule, extracted from here 2026-09-03)
  mcxid/ mcxauth/ mcserver/ mcgroup/     TS 23.280 §8 identifiers · TS 33.180 Annex B OIDC · MC services · groups
  mcpttfloor/ mcqos/                     TS 24.380 floor control · MC QoS invocation (catalogue-neutral Binding)
  kmsmsg/ kmssrv/ keycustody/            TS 33.180 Annex D messages · D.2 KMS server · persistent root custody
  mikey/ sakke/ eccsi/ srtp/             RFC 3830/6043 · RFC 6508/6509 · RFC 6507 · RFC 3711/7714 media security
  xmldsig/ xmlenc/ sdp/ amrwb/           W3C XML-Dsig/Enc · RFC 4566/3264 SDP · RFC 4867 AMR-WB payload
docs/                                  architecture + design notes
../specs/                              UIC FRMCS v2.1 + 3GPP + ERA Subsets (shared with ../on-board/)
```

Repository-owned reuse: `go.work` adds the vendored
`../third_party/mmt-studio-core/libs/sip` snapshot (+ `libs/fsm` and `oam`),
so `vas` consumes the RFC 3261 SIP stack without an external checkout.
MCPTT floor control in `services/vas/cmd/floor.go`, `floor_wire.go`, and
`third_party/mmt-mcx/mcpttfloor` implements the TS 24.380 basic general and
per-participant state machines with RTCP APP `MCPT` wire handling.

End-to-end media security and PKI (2026-09-03): `vas` requires a
MIKEY-SAKKE I_MESSAGE in every INVITE offer and terminates SRTP
(`-vas-e2e-security required|off`, `-vas-mc-id`, `-vas-kms-*`); `pki`
is a persistent CA over `third_party/mmt-mcx/mcpki` (`-pki-state-dir`,
`-pki-create`, custody via `-pki-kek-file` | `-pki-aws-key-id` |
`-pki-custody-helper`, `-pki-crl-dp`, `-pki-max-leaf-validity`,
`-pki-enrol-secrets-file`, `-pki-admin-secrets-file`; endpoints
/ca.pem, /enroll (PKCS#10), /crl.der, /ocsp, /revoke, /issued). `kms`
issues user keys against the TS 33.180 F.2.1.1 UID.

Service names match the trackside application boxes in UIC FRMCS FIS
Figure 2 (v2.1.0 §1.2).

## Build

```
./install.sh     # first-time setup + build
./run.sh         # launch
make test        # per-module tests
```

## Specs

Authoritative standards live in `../specs/` (shared with `../on-board/`):

- `../specs/uic/INDEX.md` — nine UIC FRMCS docs: FRS, SRS, FIS, FFFIS, TOBA FRS (v2.1.0) + URS v4.0.0 + Use Cases + Technical Guideline + UGFA RAN.
- `../specs/etsi-3gpp/INDEX.md` — 3GPP TS 23.280 (MC common architecture), TS 24.379 (MCPTT call control), TS 33.180 (MC security) + ETSI TR 103 459.
- `../specs/era-ertms/INDEX.md` — ERA/UNISIG Subsets: 037-1 / 037-3 / 054 / 098 / 147 + CCS TSI Annex 1.
- `../specs/railway-specs-kit/` — fetch script + manifest for refreshing the above from authoritative publishers.

Each INDEX lists the sections governing each workspace consumer.

## Per-service status

Every service runs an optional observability HTTP server via
`-status-addr`:

- `/healthz` — 200 when Local Binding is up.
- `/status` — JSON: session counts by state + registry snapshot + service-specific extras (e.g. KMS store summary for `kms`).

Services that dispatch outbound sessions expose POST endpoints:

- `pis:/announce` — `{text, targets[]}` — PA text to N trains.
- `trackside-warning:/warn` — `{severity, location, text, targets[]}`.
- `advisory-messaging:/advisory` — `{kind ∈ "critical"|"driver", text, targets[]}` — FRS §11.15 critical vs §11.25 driver.
- `vas` with `-vas-location-port` is the participating MCPTT function for location management (TS 24.379 clause 13): it pushes the reporting configuration (areas from `-vas-location-areas`, triggers from flags) to the provisioned cabs, consumes their reports, and `/location/controller?client=` resolves the controller for the train's current area (TC-LOC-001/002).
- `cctv` with `-cctv-sip-port` is the MCVideo server (TS 24.281) the on-board CCTV pushes video to under TS 24.581 transmission control; its `/status` `mcvideo` block lists calls, granted SSRCs, RTP accepted/unpermitted and the control-channel exchange (TC-CTV-04/05).
- All three messaging endpoints (`/warn`, `/advisory`, `/announce`) also carry the text as MCData SDS (TS 24.282) through `services/mcdata` when `-<svc>-sds-*` is configured; each per-target result reports the SDS leg (`sds`, `message_id`, `disposition`) or `"sds": "not deployed"`. Live evidence: apps-tester `mcdata` suite (TC-MCD-001..004).
- `kms` — separate HTTPS KMS server on `-kms-listen` (TS 33.180 D.2.3–D.2.8)
  plus a mutual-TLS SUBSET-137 Home KMC on `-subset137-listen`.
