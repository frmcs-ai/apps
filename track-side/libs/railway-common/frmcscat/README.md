# frmcscat — the FRMCS Application Catalogue

One registry that makes **every** railway application a first-class FRMCS
entry: UIC-standard apps (REC, ATP, TCMS, CCTV, PIS, advisory…), national
apps (India's **Kavach**), and operator/IoT apps (bogie health, track
intrusion, wayside sensors).

## The idea

The FRMCS **CommunicationCategory** *is* the application definition. The
payload/service standard an app uses — MCX, ERTMS Subset-037, IEC 61375,
Kavach, **oneM2M** — is an *attribute* of the category (its `binding`), not
a separate plane. So:

- **Kavach** is `in.kavach` — a first-class SIL-4 **safety** app, peer of
  `uic.atp-etcs`, sharing the vital ATP QoS but carrying its own national
  (RDSO) payload standard.
- The **IoT** apps are `mmt.iot.*` — catalogue entries whose `binding` is
  **oneM2M** (via the `mmt-iot` platform) and whose `handler` is the
  `frmcs-bridge`. They are FRMCS apps, not bolted-on externals.

## Entry shape

Each app carries its FRMCS profile: namespaced `id` (CommunicationCategory),
`class` (voice/data/video/telemetry/safety), `qos` (**5QI** + **ARP**
priority + pre-emption + GBR, per TS 23.501 §5.7.4 / §5.7.2.2), `mc`
(MCPTT/MCVideo/MCData/none), `binding` (payload standard), `safety` (SIL),
`handler`, and a spec `ref`. Seed data is `catalog.json` (embedded).

## One source of truth for the whole stack

- **Apps** take their CommunicationCategory + QoS from the catalogue.
- **5G core QoS**: `App.ResPrio()` maps ARP → TS 29.514 ReservPriority, so an
  entry feeds the mission-critical QoS invocation (`mcqos`) directly — a
  category resolves to its 5QI/ARP automatically.
- **BSS**: each entry mirrors to a TMF633 ServiceSpecification / TMF620
  ProductOffering — Kavach and "Bogie Health" become orderable services.
- **Provisioning**: the subscription authorizes which catalogue apps a
  subscriber/train may use.

## Use

```go
cat := frmcscat.Default()
kav, _ := cat.ByID("in.kavach")     // SIL-4, 5QI 82, ARP 1 pre-emptive
prio := kav.ResPrio()               // → "PRIO_16" for the AF/PCF
safety := cat.ByClass(frmcscat.Safety)
iot := cat.ByOwner("operator")
```

Add an app = add a `catalog.json` row (+ a handler). Everything downstream
picks it up.
