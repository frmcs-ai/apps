# Architecture

MMT Studio Railway Apps (Go) provides the **trackside** application
plane. It sits alongside:

- `mmt-studio-core-go/` — 5G SA core (IMS, MCX, FRMCS gateway, UPF)
- `mmt-studio-gnb-go/`  — gNodeB control / radio side
- `mmt-studio-railway-apps-go/` — **this workspace** — trackside apps

## Service catalogue

The ten trackside services correspond one-to-one with the trackside
application boxes in UIC FRMCS FIS Figure 2 (v2.1.0 §1.2):

| Tier | Services | Spec anchor |
|------|----------|-------------|
| 1    | `pki`, `kms` | SRS §15 (cybersecurity); FRS §11.18 (KMS data) |
| 2    | `vas` | SRS §24 Voice Application Subsystem; FRS §10 voice apps incl. REC (§10.11) |
| 2    | `tcms` | FIS §4.5 TCMS Train-to-Track; FRS data apps |
| 2    | `pis` | FRS §11.33 Passenger Information System data |
| 2    | `trackside-warning` | FRS §11.7 Trackside Maintenance Warning System |
| 2    | `advisory-messaging` | FRS §11.15 Critical Advisory Messaging; §11.25 Train driver advisory |
| 3    | `cctv` | FRS §12 Video FRMCS applications |
| 4    | `ato` | FIS §4.2 Automatic Train Operation; FRS §11.5 (ATO-TS entity) |
| 4    | `atp` | FIS §4.1 Automatic Train Protection; FRS §11.4 (ATP-TS entity; ETCS RBC per FRS §1.2.1.1.11) |

`run.sh` boots Tier 1 first (key material), then Tier 2, 3, 4.

## Reference points

Every trackside service talks to the **FRMCS Trackside Gateway** over
the **TS_APP** reference point (SRS §6.4.1.2; FFFIS §10). Voice
controller endpoints additionally use **TS_CTRL** (SRS §6.4.1.3) where
specified per SRS §24.3.3.

- **TS_APP** — HTTP + Server-Sent Events over TLS, ASN.1 parameter
  encodings, session services (registration, session start/stop/update,
  keep-alive). Normative: FFFIS §10, Annex B.
- **TS_CTRL** — controller-VAS direct access mode (FIS §1.4.6).

Coupling modes supported: Tight-Coupled (TC), Loose-Coupled (LC), and
Super-Loose-Coupled (SLC via agent) — FIS §1.4.

## Module layout

Each service is an independent Go module under `services/<name>/`, with
its entry point in `cmd/`. Shared concerns are workspace modules:

- `oam/`       — structured logger, OpenTelemetry, health endpoints
- `db/`        — migrations + per-app CRUD
- `webservice/` — chi + pongo2 + panels (shared UI chassis)
- `libs/railway-common/` — TS_APP client (FFFIS §10) + shared FRMCS types

## Standards

Implementation follows **UIC FRMCS v2.1** (April 2025) normatively, with
ETSI TS 103 765 / 103 792 and 3GPP Mission-Critical specs referenced
where FRMCS defers. Authoritative copies live in `specs/`.

## Relationship to core

Trackside services talk to `mmt-studio-core-go` over the FRMCS
application-layer interfaces (MCData / MCPTT / MCVideo) via the FRMCS
Trackside Gateway. The core terminates the 3GPP/IMS side; this
workspace implements the railway semantics on top.
