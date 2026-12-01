# FRMCS Applications — Standards · Modules · Equipment · Platform

Cross-reference between the FRMCS application catalogue (UIC FRMCS v2.1.0,
April 2025), the Go modules in this workspace, the oneM2M IoT layer
implemented in [`track-side/infrastructure/onem2m-cse/source`](track-side/infrastructure/onem2m-cse/source/), and the real-world
track-side / on-board / mobile / wayside equipment each application talks
to. Closes with the hardware platform reference and the four-tier
connectivity model.

Spec anchors: **FRS** = `specs/uic/uic_frmcs_frs_fu-7120_v2.1_0.pdf`,
**SRS** = `…srs_at-7800_v2.1_0.pdf`, **FIS** = `…fis_fis-7970_v2.1_0.pdf`,
**FFFIS** = `…fffis-7950_v2.1_0.pdf`, **TOBA FRS** = `…toba-7510_v2.1_0.pdf`,
3GPP/ETSI under `specs/etsi-3gpp/`, ERA Subsets under `specs/era-ertms/`,
oneM2M = ETSI TS 118 series. Service names match the application boxes
in **FIS Figure 2** (v2.1.0 §1.2).

---

## 0. End-to-end system view

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                          CONTROL CENTRE / TRACKSIDE                         │
│                                                                             │
│  ┌──────────────────────┐   ┌──────────────────────┐   ┌────────────────┐   │
│  │ FRMCS Trackside GW   │   │ mmt-m2m IN-CSE       │   │ Trackside CA   │   │
│  │ + track-side/*       │   │ (oneM2M central)     │   │ + HSM          │   │
│  │  (vas, atp, ato,     │◄──┤  ▲                   │   │ + KMS server   │   │
│  │   tcms, pis, cctv,   │   │  │  Mca/Mcc          │   └────────────────┘   │
│  │   advisory, warning, │   │  │                   │   ┌────────────────┐   │
│  │   pki, kms,          │   │  │                   │   │ Dispatcher     │   │
│  │   frmcs-bridge AE)   │   │  │                   │   │ console        │   │
│  └────────▲─────────────┘   └──┼───────────────────┘   └────────────────┘   │
│           │ TS_APP              │                                           │
│           │ HTTP/2+SSE+mTLS     │ HTTP                                      │
└───────────┼─────────────────────┼───────────────────────────────────────────┘
            │                     │
            │ 5G SA (n39/n40/n78) │ HTTP over backhaul / Wi-Fi / 5G
            │ FRMCS bands         │
┌───────────┼─────────────────────┼───────────────────────────────────────────┐
│           │                     │                          STATION / WAYSIDE│
│           │            ┌────────▼─────────┐  ┌───────────────────────┐      │
│           │            │ mmt-m2m MN-CSE   │  │ Station Wi-Fi APs     │      │
│           │            │ (station/depot)  │  │ + passenger backhaul  │      │
│           │            └────▲─────────────┘  └───────────────────────┘      │
│           │                 │ HaLow / LoRa                                  │
│           │                 │                                               │
│           │            ┌────┴─────────────┐                                 │
│           │            │ Wayside sensors  │                                 │
│           │            │ axle counter,    │                                 │
│           │            │ hot-box, point   │                                 │
│           │            │ machine, lone-   │                                 │
│           │            │ worker, etc.     │                                 │
│           │            └──────────────────┘                                 │
└───────────┼─────────────────────────────────────────────────────────────────┘
            │
┌───────────▼─────────────────────────────────────────────────────────────────┐
│                                ON-BOARD (TRAIN)                             │
│                                                                             │
│  ┌─────────────────────────────────────────────────────────────────────┐    │
│  │ TOBA (gateway-x86)                                                  │    │
│  │   on-board/* services (rec, voice, shunting, safety-device,         │    │
│  │     atp, ato, tcms, pis, cctv, advisory-messaging, kms, pki)        │    │
│  │   mmt-m2m ASN-CSE  (per-train, store-and-forward upward)            │    │
│  │   Modem mgr: 5G FRMCS (primary) + 5G passenger (secondary APN)      │    │
│  └────┬──────────────────────────────────────────┬─────────────────────┘    │
│       │                                          │                          │
│   FRMCS bearer                              Coach LAN / VLANs               │
│       │                                          │                          │
│  ┌────▼──────────┐  ┌────────────┐  ┌─────────────▼──────────────┐          │
│  │ EVC (ETCS)    │  │ TCMS bus   │  │ Passenger Wi-Fi 6/6E APs   │          │
│  │ CAB radio     │  │ TRDP / MVB │  │ + cabin / saloon cameras   │          │
│  │ DSD pedal     │  │ HVAC, door │  │ + PIS displays + PA        │          │
│  │ DMI display   │  │ brake non- │  │ + crew tablets             │          │
│  │ ATO-OB        │  │ vital      │  │ + in-train entertainment   │          │
│  └───────────────┘  └────────────┘  └────────────────────────────┘          │
└─────────────────────────────────────────────────────────────────────────────┘

           Shunter / trackworker handhelds (Pi 5 + Quectel 5G + UX skin)
           roam across coverage from any of the planes above.
```

Four planes, three repos, one CA, one identity authority.

---

## 1. Application catalogue (FIS Figure 2)

### 1.1 Voice Application Subsystem (VAS) — FRS §10

| FRMCS Application | Spec anchor | Track-side module | On-board module | Real-world endpoint | Platform |
|-------------------|-------------|-------------------|-----------------|---------------------|----------|
| **Railway Emergency Communication (REC)** | FRS §10.11 · FIS §4.3 · SRS §24 | [services/vas](track-side/services/vas) (REC sub-app, `mcpr.500`) | [services/rec](on-board/services/rec) (`/trigger`) | Cab radio, dispatcher, all train radios in REC area | Gateway-x86 + Handheld |
| **Generic voice (P2P / group)** | FRS §10.2 · FIS §4.4 · TS 24.379 | [services/vas](track-side/services/vas) (Voice, `mcpr.100`) | [services/voice](on-board/services/voice) | Cab radio, dispatcher console, handheld radios | Gateway-x86 + Handheld |
| **Shunting communication** | FRS §10.8 · FIS §4.4 | [services/vas](track-side/services/vas) (Shunting, `mcpr.300`) | [services/shunting](on-board/services/shunting) | Shunter handhelds + shunting-loco cab | Handheld |
| **Safety-Device / DSD voice** | FRS §5.1, §11.34 | [services/vas](track-side/services/vas) (Safety-Device, `mcpr.500`) | [services/safety-device](on-board/services/safety-device) | DSD pedal / vigilance device → SOS to dispatch | Gateway-x86 + integrated DSD |

### 1.2 Tier-1 critical (security + train control)

| FRMCS Application | Spec anchor | Track-side module | On-board module | Real-world endpoint | Platform |
|-------------------|-------------|-------------------|-----------------|---------------------|----------|
| **PKI** | SRS §15.4–§15.6 · TS 33.180 §5.3.5, §6.1 | [services/pki](track-side/services/pki) | [services/pki](on-board/services/pki) | Trackside CA + HSM, TOBA cert store, RBC certs, KMS server certs | Gateway-x86 + HSM |
| **KMS** | FRS §11.18 · SRS §15 · TS 33.180 §5 + Annex D · UNISIG SUBSET-137 v4 | [services/kms](track-side/services/kms) + [kmssrv](third_party/mmt-mcx/kmssrv) + [kmc137](track-side/libs/railway-common/kmc137) | [services/kms](on-board/services/kms) | Trackside MC KMS + Home KMC; on-board MC key cache + KMAC entity | Gateway-x86 |
| **Automatic Train Protection (ATP)** | FRS §11.4 · FIS §4.1 · Subset-037 / -098 | [services/atp](track-side/services/atp) (ATP-TS = ETCS RBC in EU) | [services/atp](on-board/services/atp) | **RBC** (vital 2oo3), neighbouring RBCs (Subset-098), **EVC** | SIL-4 partner HW |
| **Automatic Train Operation (ATO)** | FRS §11.5 · FIS §4.2 · Subset-037-3 | [services/ato](track-side/services/ato) (ATO-TS) | [services/ato](on-board/services/ato) | **ATO-TS** server, **ATO-OB**, traffic-management system | Gateway-x86 |

### 1.3 Tier-2 performance (data applications)

| FRMCS Application | Spec anchor | Track-side module | On-board module | Real-world endpoint | Platform |
|-------------------|-------------|-------------------|-----------------|---------------------|----------|
| **TCMS** | FIS §4.5 · Subset-147 · IEC 61375-2-3 | [services/tcms](track-side/services/tcms) | [services/tcms](on-board/services/tcms) | On-board TCMS GW (train bus), depot diagnostics back-end | Gateway-x86 |
| **PIS** | FRS §11.33 · §10.23–§10.25 | [services/pis](track-side/services/pis) (`/announce`) | [services/pis](on-board/services/pis) | On-board displays + PA, station PIS, announcement workstation | Display + Gateway-x86 |
| **Trackside Maintenance Warning** | FRS §11.7 | [services/trackside-warning](track-side/services/trackside-warning) (`/warn`) | *(receiver is on-board `advisory-messaging`)* | Trackworker handhelds, lookout devices, track-protection systems | Handheld |
| **Critical Advisory Messaging** | FRS §11.15 | [services/advisory-messaging](track-side/services/advisory-messaging) (`kind=critical`) | [services/advisory-messaging](on-board/services/advisory-messaging) | DMI, dispatcher, safety-critical advisory feeds | Display + Gateway-x86 |
| **Train Driver Advisory (DAS)** | FRS §11.25 | [services/advisory-messaging](track-side/services/advisory-messaging) (`kind=driver`) | [services/advisory-messaging](on-board/services/advisory-messaging) | C-DAS display, energy-optimisation engine | Display |

### 1.4 Tier-3 video

| FRMCS Application | Spec anchor | Track-side module | On-board module | Real-world endpoint | Platform |
|-------------------|-------------|-------------------|-----------------|---------------------|----------|
| **CCTV — live + archive** | FRS §12 · FRS §11.30 · RFC 3550 · RFC 6184 (H.264) · RFC 7798 (H.265) | [services/cctv](track-side/services/cctv) | [services/cctv](on-board/services/cctv) — single-NAL + **FU-A fragmentation** + **H.265 packetisation** | Cab-forward / saloon / door cams, trackside surveillance, BTP centre, DVRs | Camera (COTS) + Gateway-x86 |

---

## 2. Common functions and shared libs

| Common function | Spec anchor | Module |
|-----------------|-------------|--------|
| Role mgmt, location, arbitration, IFSDT | FIS §3 | [libs/railway-common/frmcsapp](track-side/libs/railway-common/frmcsapp) |
| FRMCS identifiers | SRS §11 · TS 23.280 §8 | [mmt-mcx/mcxid](third_party/mmt-mcx/mcxid) |
| MC authentication (OIDC + IdMS) | TS 33.180 Annex B | [mmt-mcx/mcxauth](third_party/mmt-mcx/mcxauth) |
| KMS XML + KRR | TS 33.180 Annex D + D.4 | [mmt-mcx/kmsmsg](third_party/mmt-mcx/kmsmsg) |
| KMS HTTP server | TS 33.180 D.2.3–D.2.8 | [mmt-mcx/kmssrv](third_party/mmt-mcx/kmssrv) |
| Online ETCS key management | SUBSET-137 v4 §5.3–§5.6 | [libs/railway-common/kmc137](track-side/libs/railway-common/kmc137) |
| XMLDSig (HMAC-SHA256, ECDSA-SHA256, C14N 1.0) | W3C XMLDSig | [mmt-mcx/xmldsig](third_party/mmt-mcx/xmldsig) |
| XMLEnc (AES Key Wrap, AES-128-GCM) | W3C XMLEnc | [mmt-mcx/xmlenc](third_party/mmt-mcx/xmlenc) |
| ECCSI identity-based signing on NIST P-256 | RFC 6507 | [mmt-mcx/eccsi](third_party/mmt-mcx/eccsi) |
| SDP parse + build + offer/answer | RFC 4566 · RFC 3264 | [mmt-mcx/sdp](third_party/mmt-mcx/sdp) — rtpmap / fmtp / direction inversion / codec picker |

---

## 3. Reference points

| Reference point | Where | Module |
|-----------------|-------|--------|
| **TS_APP** | Trackside app ↔ FRMCS Trackside GW · FFFIS §10 | [libs/railway-common/tsapp](track-side/libs/railway-common/tsapp) |
| **OB_APP** | On-board app ↔ TOBA · FFFIS §9 | Client: [libs/railway-common/obapp](on-board/libs/railway-common/obapp) · Gateway DUT: [infrastructure/obapp-gateway](on-board/infrastructure/obapp-gateway) |
| **TS_CTRL** | Voice controller ↔ VAS · FIS §1.4.6 | Used by `vas` |
| **Mca** (oneM2M) | Sensor/AE ↔ CSE · TS-0001 §6.3 | mmt-m2m HTTP binding (TS-0009) |
| **Mcc** (oneM2M) | CSE ↔ CSE federation · TS-0001 §6.3 | mmt-m2m (gap — see §8) |

ERA Subsets ride inside TS_APP / OB_APP sessions:
[subset037](track-side/libs/railway-common/subset037),
[subset098](track-side/libs/railway-common/subset098),
[subset147](track-side/libs/railway-common/subset147).

Vendored reuse: both workspaces `use`-import the `third_party/mmt-mcx`
submodule — the shared 3GPP MCX commons (`mcxid`, `mcxauth`, `mcserver`,
`mcgroup`, `mcpttfloor`, `mcqos`, `kmsmsg`, `kmssrv`, `keycustody`,
`mikey`, `sakke`, `eccsi`, `srtp`, `xmldsig`, `xmlenc`, `sdp`, `amrwb`;
extracted from `libs/railway-common` on 2026-09-03) — and the
`third_party/mmt-studio-core/libs/sip` snapshot plus `fsm` and `oam`.
The on-board workspace additionally `use`-imports the railway-only
trackside `libs/railway-common` packages (`frmcscat`, `frmcsqos`,
`kmc137`, `subset026/037/098/147`).

---

## 4. Operations endpoints (built-in per service)

Every service exposes `-status-addr` with `GET /healthz` and
`GET /status`. Service-originated `POST` endpoints:

**Track-side**
- `pis:/announce`
- `trackside-warning:/warn`
- `advisory-messaging:/advisory`
- `kms` separate HTTPS KMS server on `-kms-listen`

**On-board**
- `rec:/trigger`, `voice:/call /bye`, `shunting:/join /leave`,
  `safety-device:/alarm`
- `atp:/connect /disconnect /send`, `ato:/connect /disconnect /send`
- `kms:/provision /keyset /rootcert`, `pki:/fetch-ca /enroll /ca /current`
- `tcms:/telegram` + TRDP multicast listener
- `pis:/announcements`, `advisory-messaging:/messages`
- `cctv:/publish /stop`

---

## 5. Real-world equipment quick reference

Equipment-first view. The Platform column points at §6; the Network
column points at §7.

| Equipment / role | FRMCS application(s) | Side | Platform | Network |
|------------------|---------------------|------|----------|---------|
| **RBC** (Radio Block Centre) | ATP host, Subset-098 inter-RBC | Trackside | SIL-4 partner HW | FRMCS |
| **EVC** (on-board ETCS kernel) | ATP | On-board | SIL-4 partner HW | FRMCS |
| **ATO-TS** | ATO host | Trackside | Gateway-x86 | FRMCS |
| **ATO-OB** | ATO | On-board | Gateway-x86 (sub-board on TOBA) | FRMCS |
| **Cab radio** | Voice, REC, Shunting, Safety-Device, Advisory | On-board | Handheld (Pi 5 + Quectel) in cradle | FRMCS |
| **Dispatcher console** | Voice, REC, Advisory, PIS, CCTV | Trackside | Gateway-x86 + multi-monitor | FRMCS + Wi-Fi (LAN) |
| **Shunter handheld** | Shunting, Voice | Mobile | Handheld | FRMCS |
| **Trackworker handheld** | Trackside-Warning, Voice | Mobile | Handheld | FRMCS + LoRa beacon |
| **DSD / vigilance** | Safety-Device | On-board | Integrated TCMS device | TCMS bus |
| **DMI** | Advisory, ATP status | On-board | Display (Pi 5 + 10–15" rugged panel) | TCMS / OB LAN |
| **PIS displays + PA** | PIS | On-board + Trackside | Display + amplifier | OB LAN + Wi-Fi cache |
| **Cameras** | CCTV | Both | Camera (COTS, ONVIF) | OB LAN + HaLow trigger |
| **TCMS gateway** | TCMS (TRDP / MVB / WTB) | On-board | Gateway-x86 | TCMS bus + FRMCS |
| **Trackside CA** | PKI | Trackside | Gateway-x86 + HSM | LAN |
| **KMS server** | KMS | Trackside | Gateway-x86 | LAN |
| **TOBA** | OB_APP endpoint for every on-board app + ASN-CSE | On-board | Gateway-x86 | FRMCS + passenger 5G + LAN |
| **FRMCS Trackside GW** | TS_APP endpoint for every trackside app + frmcs-bridge AE | Trackside | Gateway-x86 | LAN |
| **Wayside sensor (axle counter, hot-box, point machine, lone-worker beacon, vibration, weather)** | feeds Advisory / Warning / TCMS via oneM2M | Wayside | IoT-edge (Pi + HaLow + LoRa) or LoRa end-node | LoRa / HaLow |
| **Passenger Wi-Fi APs** (on-board + station) | Entertainment, captive portal | Both | COTS rail AP (Westermo / Cisco / Teltonika) | Wi-Fi 6/6E + secondary 5G backhaul |
| **In-train entertainment cache** | PIS, BYOD streaming | On-board | Display-class + NVMe | OB LAN |
| **Depot Wi-Fi (CCTV offload)** | FRS §11.30 CCTV archive | Trackside | COTS Wi-Fi 6E AP | Wi-Fi → wired |
| **Station / depot mmt-m2m MN-CSE** | sensor aggregator | Trackside | Gateway-x86 | LAN + LoRa/HaLow |
| **Central mmt-m2m IN-CSE** | global sensor tree, web UI | Trackside | Gateway-x86 | LAN |

---

## 6. Hardware platform tiers

Differentiation lives in software. Four COTS hardware references cover
the entire equipment list; one OS image per tier.

| Tier | HW reference | Concrete picks | Used for | OS / runtime |
|------|--------------|----------------|----------|--------------|
| **Gateway-x86** | Rugged fanless x86 | Lab: Intel NUC 13 Pro · Field: Advantech UNO-2484G, MOXA V-2406C, Kontron KBox A-150, Cincoze DS-1402 (EN 50155 variants) | TOBA, Trackside GW, KMS, ATO-TS, ATO-OB, IN-CSE, MN-CSE, dispatcher backend, CA host | Debian Bookworm minimal or Yocto, Go binaries from this workspace |
| **Handheld / cab** | Raspberry Pi 5 + Quectel 5G | Pi 5 8 GB + Sixfab/Waveshare 5G HAT carrying **Quectel RM520N-GL** (5G SA n39/n40/n78, M.2) · 7" DSI touchscreen · PoE+ HAT for cab mount · battery pack for handheld | Cab radio, shunter handheld, trackworker handheld | Raspberry Pi OS Lite + Qt/QML UI · same Go binaries cross-compiled to arm64 · ModemManager + QMI/MBIM |
| **Display** | Pi 5 / CM5 | Pi 5 + 10–15" rugged sunlight-readable panel (Aydin, Saelig, Beijer iX); LED strip for PIS | DMI, PIS displays, dispatcher peripheral panels, station boards | Chromium kiosk or Qt/QML |
| **IoT-edge** | Pi 5 + HaLow + LoRa | Pi 5 + Morse Micro MM6108 HaLow card (or Alfa AHPI7292S) + RAK7271 / RAK2287 LoRa concentrator (SX1302, 8-channel) | Wayside / station / depot sensor gateway, mmt-m2m rpi-gateway | `mmt-m2m/rpi-gateway` Python runtime |

Two consequences worth banking:

- **Three OS images, not seventeen.** Per-device firmware fork avoided.
- **One modem family.** Quectel RM520N-GL works on Pi handhelds *and* on Gateway-x86 (M.2). One AT/QMI stack to validate, one set of FRMCS-band antennas to qualify.

---

## 7. Connectivity tiers

Four radio/wire planes with hard isolation between them. TOBA and the
Trackside Gateway are the only nodes that legitimately straddle planes,
and they do so with VLAN-tagged interfaces + host firewall.

| Tier | Radio / wire | Bandwidth | Trust | Carries FRMCS apps? | Carrier |
|------|--------------|-----------|-------|---------------------|---------|
| **Mission-critical** | 5G SA on FRMCS bands n39/n40/n78 via Quectel RM520N-GL | 100s Mbps | Safety + voice | **Yes — all of them** | TS_APP / OB_APP / TS_CTRL |
| **Sensor underlay** | Wi-Fi HaLow (802.11ah, sub-GHz) + LoRaWAN | kbps – Mbps | Telemetry, advisory triggers | No — feeds Advisory / Warning / TCMS via the oneM2M bridge (§8) | oneM2M Mca |
| **Passenger / staff / depot** | Wi-Fi 6 / 6E + 5 GHz fallback · backhauled by **second** 5G modem on a **separate APN** | Gbps | Entertainment, browsing, depot offload, crew tablets | No — strict VLAN separation | Captive portal / 802.1X / Hotspot 2.0 |
| **Wired** | Gigabit Ethernet (depot / station LAN) | Gbps | Bulk file transfer, OTA update | No | rsync / HTTPS |

### 7.1 Mission-critical plane (FRMCS)

- Single carrier for every safety / voice app — never multiplexed with
  passenger traffic.
- Multipath / dual-modem per UGFA O-8868 for availability.
- Slicing (SRS §13) reserved for the safety + voice slice; passenger
  traffic explicitly on a different SIM/APN to remove contention.

### 7.2 Sensor underlay (HaLow + LoRa via oneM2M)

See §8 — entire IoT plane is provided by `mmt-m2m`, fed into FRMCS via
a single bridge AE.

### 7.3 Passenger / staff / depot Wi-Fi

| Use | Where | HW | SW |
|-----|-------|----|----|
| Passenger Wi-Fi | On-board APs per coach, station/platform APs | Westermo Merlin-4400, Teltonika RUTX50, Cisco IW9165DH, Aruba 650, Ubiquiti UniFi U7 | hostapd + FreeRADIUS + Squid / Apache Traffic Server · PacketFence captive portal · Hotspot 2.0 / Passpoint roaming · WPA3-Personal |
| Crew / staff Wi-Fi | Same APs, different SSID + VLAN | — | WPA3-Enterprise / EAP-TLS against the trackside CA (`services/pki`) |
| In-train entertainment | Per-train content cache | Display-class + NVMe | nginx HLS/DASH, depot-preloaded, DRM if licensed |
| Depot CCTV archive offload (FRS §11.30) | High-density 6 GHz APs in depot bays | Wi-Fi 6E AP + 10 GbE backhaul | When TOBA joins depot SSID/VLAN, bulk CCTV pulled by trackside `cctv` archive collector — not over TS_APP |
| Software update / diagnostics dump | Depot LAN | — | rsync / OTA agent on TOBA + handhelds |

### 7.4 Wired

Depot/station LAN. PTP grandmaster lives here.

### Hard constraints across §7

- **Strict VLAN separation.** TOBA exposes at minimum: `frmcs0` (safety),
  `wifi0` (passenger/crew, internet-only — never reaches FRMCS apps),
  `iot0` (HaLow/LoRa to ASN-CSE), `mgmt0` (depot offload, reachable
  only from depot VLAN).
- **Trackside GW must reject TS_APP sessions arriving over a non-FRMCS
  interface.**
- **Passenger Wi-Fi backhaul on a separate APN + separate SIM** — eliminates
  contention with the FRMCS slice.
- **Lawful intercept + GDPR** for passenger Wi-Fi — short retention,
  encryption at rest, LI mediation per country of operation.
- **HaLow/LoRa channel plan** — HaLow 902–928 MHz US-1 / 863–868 MHz EU
  collides with LoRa ISM bands; channel plan required per site.

---

## 8. IoT plane — oneM2M via `mmt-m2m`

The IoT plane is **oneM2M (ETSI TS 118 / ITU-T Y.4500.x)**, implemented
in [`track-side/infrastructure/onem2m-cse/source`](track-side/infrastructure/onem2m-cse/source/). FRMCS (3GPP-derived) and
oneM2M (ETSI/ITU IoT service layer) are kept on their native standards;
they meet at one bridge AE on the FRMCS side.

### 8.1 Topology

oneM2M's node hierarchy maps directly onto railway topology:

| oneM2M node | Railway role | Where it runs | Federation |
|-------------|--------------|---------------|------------|
| **IN-CSE** (Infrastructure Node) | Central control | Co-located with FRMCS Trackside GW | Top of the tree |
| **MN-CSE** (Middle Node) | Station / depot / wayside aggregation | Gateway-x86 at the station; or IoT-edge Pi for a small wayside cluster | Registers with IN-CSE via Mcc |
| **ASN-CSE** (Application Service Node) | TOBA, per-train | Same x86 box as the on-board FRMCS services | Registers with IN/MN-CSE via Mcc over FRMCS bearer; store-and-forward when bearer is down |
| **ADN** (Application Dedicated Node) | Battery-powered sensors | LoRa / HaLow end-devices (`mmt-m2m/nodes/lora-*`, `nodes/halow-camera`) | Reachable via the rpi-gateway forwarder |

Disconnected on-board operation is free: ASN-CSE buffers sensor
resources and syncs them up via `notificationStoreAndForward` (TS-0001
§7.5.5) when the FRMCS bearer is available.

### 8.2 The bridge: `frmcs-bridge` AE

One component on the FRMCS side, scaffolded under
[track-side/services/frmcs-bridge/](track-side/services/frmcs-bridge/)
(Go, stdlib only, all tests green).

**Responsibilities**

- Boots, registers as a oneM2M AE on the IN-CSE (HTTP `POST /id-in` with
  `Content-Type: application/json; ty=2`, per `mmt-m2m` README).
- Reads a YAML rules file mapping `sensor container + condition → FRMCS
  service endpoint + body template`.
- Creates `<subscription>` resources on each container of interest with
  its own HTTP callback URL as `nu`. (`mmt-m2m/onem2m/resource_tree.py`
  already wires the notify callback; the bridge becomes the consumer.)
- On notification, evaluates the rule (CEL or simple Go expr), resolves
  FRMCS targets via `mmt-mcx/mcxid`, and `POST`s to the
  existing service endpoint (`advisory-messaging:/advisory`,
  `trackside-warning:/warn`, `tcms:/telegram`, `pis:/announce`).
- **One-way only.** No FRMCS data flows back into oneM2M through this
  bridge.

**Example rule**

```yaml
- name: hot-box-critical
  source:
    container_pattern: "Base/wayside/hotbox/+/temp"
    when: "con.celsius > 110"
  action:
    service: advisory-messaging
    endpoint: /advisory
    body:
      kind: critical
      text: "Hot axle box detected at {{labels.location}}"
      targets: ["fa:trains-on-section-{{labels.section}}"]

- name: lone-worker-mandown
  source:
    container_pattern: "Base/worker-beacons/+/status"
    when: "con.event == 'mandown'"
  action:
    service: trackside-warning
    endpoint: /warn
    body:
      severity: high
      location: "{{con.gps}}"
      text: "Lone worker {{labels.worker_id}} - mandown"
      targets: ["fa:dispatcher-{{labels.depot}}"]
```

### 8.3 Sensor → FRMCS app mapping (production rule set)

| Sensor class | Link | Feeds FRMCS app |
|--------------|------|-----------------|
| Wayside axle counter overrun, point-machine status | LoRa | trackside-warning + advisory-messaging (critical) |
| Hot axle box / hot wheel detector | LoRa or HaLow | advisory-messaging (critical) |
| Switch heater temp / depot perimeter | LoRa | OAM telemetry; advisory-messaging on threshold |
| Level-crossing barrier / obstacle | HaLow | advisory-messaging (critical) to approaching train |
| Trackworker beacons (lone-worker, RFID check-in) | LoRa + HaLow | trackside-warning |
| Bridge / tunnel vibration, structural health | LoRa | OAM; advisory-messaging on threshold |
| CCTV motion triggers in stations | HaLow | cctv (gate live streams on motion) |
| Drone aerial inspection | HaLow | cctv (event stream) + advisory-messaging |
| Borewell / facility (existing `mmt-m2m/nodes/lora-borewell`) | LoRa | tcms (depot asset telemetry) |

### 8.4 What `mmt-m2m` already has · what it needs

Audited against the repo:

| Capability | Status | Notes |
|------------|--------|-------|
| AE / Container / ContentInstance CRUD | ✅ | `onem2m/resource_tree.py` |
| TS-0009 HTTP binding + X-M2M headers | ✅ | `httpbinding/routes.py`, `httpbinding/headers.py` |
| `<subscription>` resources with `nu` | ✅ | `onem2m/constants.py:74` + `resource_tree.py:163` |
| Notification callback path | ✅ | `_notify()` at `resource_tree.py:445` |
| WebSocket notification fan-out | ✅ | `httpbinding/websocket_handler.py` |
| Multi-tenant JWT + API keys | ✅ | `auth/` |
| FilterCriteria discovery | ✅ | `onem2m/discovery.py` |
| FIFO retention via `mni` | ✅ | per the README |
| LoRa SX1276 + HaLow UDP gateway | ✅ | `rpi-gateway/radios/` |
| **HTTP outbound notify** (POST to `nu`) | ✅ | `CompoundNotifier.dispatch` in `httpbinding/notifier.py` — routes `http(s)://` URIs through urllib.request POST |
| **`<remoteCSE>` (Mcc CSE↔CSE)** | ✅ | Resource type 16 added to `onem2m/constants.py`; outbound client at `onem2m/remote_cse.py` |
| **`notificationStoreAndForward`** | ✅ | `notifications_queue` table (`onem2m/db.py`) + background drain worker in `httpbinding/notifier.py` with exponential backoff (5 s → 1 h, max 8 attempts) |

### 8.5 Cross-repo alignment

| Concern | Decision |
|---------|----------|
| **PKI** | mmt-m2m sensor + gateway + CSE certs issued by the same trackside CA driven by `track-side/services/pki`. Single PKI for the site. |
| **Identity** | oneM2M AE-ID (URN) for the bridge bound to an `mcxid.MCServiceID` via a small lookup so rule files emit FRMCS-native targets (functional aliases). |
| **Time** | Both planes on PTP / NTP from the same grandmaster. oneM2M `creationTime` and FRMCS session timestamps must be comparable for incident reconstruction. |
| **TLS** | mmt-m2m HTTP binding switches to `https://` using the same CA bundle. Drop `JWT_SECRET=change-me-in-production` for prod — RS256/JWKS from `libs/railway-common/mcxauth` is the single token authority. |
| **DB** | mmt-m2m PostgreSQL stays independent of FRMCS service DBs. Cross-plane queries go through Mca / the bridge — never SQL. |
| **Safety boundary** | oneM2M is **not** a safety bearer. ATP / ATO / REC never touch it. The bridge enforces direction (oneM2M → FRMCS), not transport. |

---

## 9. Implementation and release-gap register

The authoritative current classification is
[docs/GAP-AUDIT.md](docs/GAP-AUDIT.md). It separates missing production
runtime behavior from evidence gaps, optional profiles, hardening work, and
external assurance so already-implemented features are not repeatedly listed
as missing.

### 9.1 Recently closed

| Gap | Status | Where |
|-----|--------|-------|
| **mmt-m2m HTTP outbound notification dispatch** | ✅ implemented | `mmt-m2m/httpbinding/notifier.py` (`CompoundNotifier` routes by URI scheme — `ws://`, `broadcast`, `http(s)://`) |
| **mmt-m2m `<remoteCSE>` (Mcc) + `notificationStoreAndForward`** | ✅ implemented | Resource type 16 added (`onem2m/constants.py`); outbound client in `onem2m/remote_cse.py`; `notifications_queue` table + drain worker in `notifier.py` |
| **SDP parser (RFC 4566)** | ✅ implemented | [track-side/libs/railway-common/sdp/](track-side/libs/railway-common/sdp/) — parse, marshal, RFC 3264 offer/answer, rtpmap/fmtp helpers |
| **CCTV FU-A fragmentation (H.264, RFC 6184 §5.8)** | ✅ implemented | [on-board/services/cctv/cmd/rtp.go](on-board/services/cctv/cmd/rtp.go) `packetizeH264` — large NALs no longer dropped |
| **CCTV H.265 / HEVC packetisation (RFC 7798)** | ✅ implemented | Same file: `packetizeH265` — single-NAL + FU; selectable via `PayloaderConfig.Codec` |
| **Subset-098 SAI + Subset-147 bench integrity** | ✅ corrected | `subset098` now has the published SAI header/sequence/TTS-or-EC fields and no invented trailing CRC; ALEPKT carries the specified FCS-16. `subset147` uses CRC-32C only as a bench framing check, not as SIL evidence |
| **Subset-026 Euroradio messages** | ✅ implemented | `subset026` covers all 43 Baseline 4 chapter 8 radio schemas with MSB-first bit coding, length/mandatory-packet validation, and RBC/EVC bearer integration |
| **AMR-WB VAS receive path** | ✅ implemented | `amrwb` parses RFC 4867 octet-aligned RTP; VAS binds the SDP answer port, exposes counters, and emits optional JSONL (`TC-VAS-204`) |
| **TS 24.379 Release 19 selected profile** | ✅ implemented | `services/vas/cmd/profile*.go` implements clause 8 pre-established sessions, clause 9 affiliation, clause 9A aliases, clause 12 emergency alerts, and clause 16 regrouping over SIP; the tester owns the controlled executable profile and AWS report |
| **Native SAKKE runtime** | ✅ implemented | Repository-owned RFC 6508/RFC 6509 Parameter Set 1 KMS + KEM; Appendix A vectors, point/subgroup validation, KMS key file, RSK issuance, and CCTV SSV→GMK/PCK→SRTP path |

### 9.2 Current production and evidence gaps

| Gap | Why deferred | Action when ready |
|-----|--------------|-------------------|
| **Native SAKKE production hardening** | Functional RFC 6508/RFC 6509 Parameter Set 1 is implemented without commercial dependencies; `math/big` is not constant-time | Complete independent cryptographic, fuzzing, and timing/cache side-channel review before a production-security claim |
| **TS 24.379 procedures outside the declared profile** | The selected on-network Release 19 profile is implemented; off-network, private/ambient/broadcast/chat/first-to-answer, roaming/interconnect, and every optional procedure are not claimed | Extend the controlled profile case-by-case only when the corresponding product feature is selected; keep the report boundaries explicit |
| **MIKEY I_MESSAGE authentication and voice SRTP** | Native SAKKE and CCTV SRTP exist, but the common helper intentionally does not authenticate a complete I_MESSAGE and on-board voice still uses clear RTP/UDP | Bind ECCSI, SAKKE, replay, identity, CSB/CS-ID, and policy checks to key installation; apply derived keys to voice SRTP in both directions |
| **Physical VAS audio evidence** | Real AMR-WB codec, microphone, and speaker adapters plus the HIL procedure exist | Capture witnessed cab-radio microphone/speaker evidence; a tone or codec loopback is not an acoustic certification result |
| **Production ETCS transport and vital execution** | All 43 radio envelopes, all 67 packet bodies, balise/loop handling, and a non-vital reference engine are implemented; live ATP/ATO still uses the deprecated UDP compatibility envelope | Adopt Subset-037 ALE/CFM over the production bearer, integrate AU1/AU2 and RBC safe-connection lifecycle, then integrate the selected vital EVC/RBC implementation |
| **RBC-to-RBC safe connection** | Subset-098 SAI and the Subset-147 PD bench are implemented | Add the TTS offset-update or mutually-exclusive EC-cycle scheduler, connection supervision, Euroradio Safety Layer, and Subset-146 handover integration |
| **Bench PKI replacement** | The current service creates an ephemeral self-signed CA, keeps state in memory, and returns generated leaf private keys | Use a persistent HSM/KMS CA, authenticated RA and CSR proof, durable audit/serial state, revocation, and no private-key export |
| **oneM2M production security** | Core CSE functions are implemented, but development database/JWT defaults, HTTP, optional gateway keys, and command-line bootstrap secrets remain | Use managed secrets, TLS/mTLS, mandatory gateway identity, asymmetric JWKS validation, least-privilege database roles, and redacted bootstrap tooling |
| **Remaining KMS state and signing-key custody** | Root keys and TrK custody are persistent and HSM/KMS-backed; response-HMAC input and certificate/user issuance state are not | Move the response-signing key to protected custody and persist versioned issuance/certificate state and audit history |
| **SIL-rated safety-layer assurance** | Subset-098 integrity is supplied by the Euroradio Safety Layer below SAI; the local Subset-147 CRC-32C bench check is not a certified Safe Data Layer | Integrate the selected certified safety-layer implementation and complete its safety case, independent assessment, and deployment evidence |
| **Physical H.264 / H.265 camera hardware** | `scripts/cctv-capture.sh` now automates V4L2/ffmpeg/NVENC into the service FIFO; a physical camera is deployment equipment | Validate the script against the selected rail-qualified camera and driver |
| **Lawful intercept mediation** | Operator-specific; varies per country of operation | Procure / integrate an LI mediation function from the carrier providing the passenger-Wi-Fi APN |

---

## Build phasing (suggested)

- **Phase 0 (now → 3 mo):** Trackside GW + TOBA + CA + KMS + IN-CSE on lab x86 boxes. Repo end-to-end with one of each. Pi-handheld reference assembled. `frmcs-bridge` scaffolded with the full hot-box / lone-worker / point-machine / station-crowding rule set ([rules.example.json](track-side/services/frmcs-bridge/rules.example.json)) — wire it against the running `mmt-m2m` IN-CSE.
- **Phase 1 (3–9 mo):** Gateway-x86 field reference. Cab radio + dispatcher console MVP. SAKKE. SDP + SRTP for real audio. mmt-m2m `<remoteCSE>` + S&F so ASN-on-TOBA federates with IN-CSE.
- **Phase 2 (9–18 mo):** TCMS bridge, PIS displays, cameras integrated. Trackside-warning + advisory in field trial. Wayside sensor density (LoRa + HaLow) deployed. Passenger Wi-Fi + depot CCTV offload in revenue service.
- **Phase 3 (18–36 mo):** ATO-OB / ATO-TS in service. RBC / EVC partnership integration. Independent safety assessor engaged.
- **Phase 4:** EN 50128 / 50129 / 50159 / 50155 + IEC 62443 + TS 50701 + ER-TSI conformity per equipment line.
