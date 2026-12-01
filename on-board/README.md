# MMT Studio Railway Apps — On-board (Go)

On-board (TOBA) FRMCS applications, implemented in Go against UIC
FRMCS v2.1.0 / TOBA FRS and the 3GPP / ERA spec suites. Sibling
workspace to `../track-side/`; both share `../specs/`.

## Layout

```
services/
  rec/   voice/  shunting/  safety-device/     VAS (FRS §10 blue pills)
  atp/   kms/    pki/       ato/               Tier 1 — critical
  tcms/  pis/    cctv/      advisory-messaging Tier 2 — performance
infrastructure/obapp-gateway/                   independent OB_APP gateway DUT
oam/                                            logger, otel, health (scaffold)
db/                                             migrations + crud (scaffold)
webservice/                                     chi + pongo2 panels (scaffold)
libs/railway-common/                            on-board helpers
  obapp/                                          FFFIS §9 OB_APP client
  frmcsapp/                                       Service bootstrap against OB_APP
  (sipua, media, the MCData SIP glue and the MC client mount moved to third_party/mmt-mcx on
   2026-09-03: mmt-mcx/mcxsip/sipua, mmt-mcx/media, mmt-mcx/mcxsip, mmt-mcx/mcxsip/mcpttcli —
   one copy for both planes; voice/ keeps the OB_APP bearer, /call and the location feed)
docs/DEFERRED.md                                on-board deferrals
../third_party/mmt-mcx/                         REUSED via go.work (shared MCX commons):
                                                  mcxid, mcxauth, kmsmsg, kmssrv, xmldsig,
                                                  xmlenc, eccsi, sakke, mikey, srtp, sdp,
                                                  amrwb, mcqos
../track-side/libs/railway-common/              REUSED via go.work (railway-only):
                                                  frmcscat, kmc137, subset026/037/098/147
../specs/                                       UIC + 3GPP + ERA (shared with trackside)
```

No `trackside-warning/` on this side — that application is trackside-
only (it emits warnings to on-board receivers; the receiver end is
`services/advisory-messaging/`).

## Build

```
./install.sh     # first-time setup + build
./run.sh         # launch
make test        # per-module tests
```

All 12 services plus the independent OB_APP gateway compile and the
17-module test suite is green after a clean install.

## Reference point

OB_APP per FFFIS v2.1.0 §9 — HTTP/2 + JSON over TLS 1.3 with mutual
certificate authentication (FFFIS §6.3, §6.7). API URI form:

```
{apiRoot}/obapp/{apiVersion}/<ResourceName>   (§9.5.1)
```

The `obapp` package mirrors the TS_APP `tsapp` client (§10) with
four FRMCS on-board-specific additions:

- **`ftdAvlNotif`** — FRMCS Transport Domain availability (§9.11.1.11).
- **Notification channels** — location reporting subscription with
  periodic / distance / cell-change modes (§9.11.3).
- **`nwTransition` flag** — on FTD/FSD availability to distinguish
  handover-induced changes from service failures (§9.4.1 row 27).
- **GNSS attributes** — lat/lng/speed/bearing/serving-cell on
  `LocReportNotifData` (§9.4.1 rows 29-38).

`infrastructure/obapp-gateway` supplies the opposite role as an independent
process. It supports the ERA FFFIS v1.0 stream-first message profile used by
TC-OBA-310..319 and the resource-oriented `v0.1` profile used by these clients;
TLS 1.3 mutual authentication and real HTTP/2 ALPN are enabled on the wire.

## Per-service status

Every service runs an optional observability HTTP server via
`-status-addr`:

- `/healthz` — 200 when Local Binding is up.
- `/status` — JSON: session counts by state + registry snapshot +
  service-specific extras.

Service-originated endpoints (originators only):

- `rec:/trigger` — `{recipient?: uri}` — fire a Railway Emergency
  Communication (FRS §10.11). Opens OB_APP session + SIP INVITE
  with Resource-Priority `mcpr.500`.
- `voice:/call /bye` — `{recipient, category?}` / `{call_id}` —
  generic voice (Resource-Priority `mcpr.100`).
- `shunting:/join /leave` — `{group}` — shunting group
  (Resource-Priority `mcpr.300`).
- `safety-device:/alarm` — fire a DSD voice call
  (Resource-Priority `mcpr.500`; FRS §5.1, §11.34).
- `atp:/connect /disconnect /send` — ATP session + Subset-037-3
  U-plane I/O to an RBC.
- `ato:/connect /disconnect /send` — ATO session + Subset-037-3
  U-plane I/O to an ATO-TS.
- `kms:/provision /keyset /rootcert` — KMS Initial Key Download
  (TS 33.180 §5 + Annex D). `-kms-peer` auto-opens the tunnel and
  derives the HTTPS endpoint from destApplicationIPAddress. Setting
  `-subset137-endpoint` also enables the KMAC entity role over mutual
  TLS 1.3 for online ETCS key add/update/check/delete.
- `pki:/fetch-ca /enroll /ca /current` — CA bundle + leaf enroll.
  `-pki-peer` auto-opens the tunnel.
- `tcms:/telegram` — ingest a TRDP PD telegram for forwarding. Also
  joins multicast group `-trdp-group:-trdp-port` on the consist
  network (IEC 61375-2-3 Annex D).
- `pis:/announcements` — last-N incoming PIS announcements.
- `cctv:/publish /stop` — open/close camera stream; on Success the
  RTP publisher streams H.264 (RFC 6184) or H.265 (RFC 7798), including
  FU fragmentation, from `-cctv-source` to
  `destApplicationIPAddress:-cctv-rtp-dest-port`. A mounted
  `-cctv-srtp-key-file` enables RFC 3711 AES-CM/HMAC-SHA1-80 protection.
- `advisory-messaging:/messages` — last-N incoming advisories.

Real camera and repeatable synthetic capture use the same scripted FIFO:

```bash
FRMCS_CCTV_SOURCE=/dev/video0 FRMCS_CCTV_CODEC=h264 \
  ./scripts/cctv-capture.sh

# Deterministic commissioning source (no camera required):
FRMCS_CCTV_SOURCE=testsrc ./scripts/cctv-capture.sh
```

Point the service at `-cctv-source /run/frmcs/cctv-camera.h264`. The capture
script selects NVIDIA NVENC when ffmpeg exposes it and falls back to a CPU
encoder. `./scripts/cctv-capture.sh check` validates configuration without
opening the FIFO.

## Specs

Authoritative standards live in `../specs/` (shared with
`../track-side/`). The on-board side is primarily governed by:

- `uic/uic_toba_frs_toba-7510_v2.1_0.pdf` — TOBA FRS (on-board
  counterpart of trackside FIS/FFFIS).
- `uic/uic_frmcs_fffis_fffis-7950_v2.1_0.pdf` §9 — OB_APP API.
- `etsi-3gpp/...` — TS 23.280 / 24.379 / 33.180.
- `era-ertms/...` — Subsets 037 / 054 / 098 / 147.

See `docs/DEFERRED.md` for on-board-specific work items deferred
beyond the initial scaffold.
