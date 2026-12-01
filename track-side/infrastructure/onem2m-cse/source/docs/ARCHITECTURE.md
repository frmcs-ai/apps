# MMT IoT Gateway Platform — Architecture

**Version**: 1.0
**Audience**: Architects, engineers, and product stakeholders evaluating or extending the platform.
**Scope**: How the oneM2M CSE, gateways, simulated nodes, and manifest-driven dashboards fit together to deliver five end-to-end vertical applications (Agriculture, Railways, Defense, Smart City, Industrial).

---

## 1. Context

The MMT IoT Gateway Platform is a **standards-compliant middleware** for ingesting, normalising, and exposing sensor data across many physical domains. Built around a **oneM2M Common Services Entity (CSE)** with HTTP binding (TS-0009), it accepts data from heterogeneous IoT nodes through Raspberry Pi gateways carrying LoRa (sub-GHz) and Wi-Fi HaLow (802.11ah) radios.

A single CSE can host many *Application Entities (AEs)*. Each AE represents a deployed vertical application (e.g. `CSmartAgri`, `CSmartRail`, `CSmartDefense`). The platform ships **five reference verticals**, each with:

- A set of realistic **simulated sensor nodes** (so the platform is demo-ready without hardware)
- A **manifest** describing its dashboard layout and alert rules
- A **per-vertical gateway** that forwards sensor packets to the right AE
- A live, manifest-driven **web dashboard** at `/ui/vertical.html?v=<id>`

The same code paths drive real LoRa / HaLow hardware in field deployments — only the gateway radio layer changes.

---

## 2. Layered Architecture

```
┌──────────────────────────────────────────────────────────────────────┐
│  Layer 5 — Web UI                                                    │
│  /ui/launcher.html  +  /ui/vertical.html (manifest-driven SPA)       │
│  Chart.js · Leaflet · WebSocket subscriptions                        │
└─────────────────────────────────┬────────────────────────────────────┘
                                  │ HTTP REST + WebSocket
┌─────────────────────────────────▼────────────────────────────────────┐
│  Layer 4 — oneM2M CSE (Central)                                      │
│  FastAPI + Uvicorn · Pydantic v2 · PostgreSQL (JSONB attributes)     │
│  Resource tree · HTTP binding TS-0009 · WebSocket notifier · Auth    │
└─────────────────────────────────┬────────────────────────────────────┘
                                  │ HTTP POST (CIN create)
┌─────────────────────────────────▼────────────────────────────────────┐
│  Layer 3 — Gateways (one per vertical / site)                        │
│  rpi-gateway/ · radio receivers · packet parser · forwarder          │
│  Each gateway = AE_NAME + HTTP_RECEIVER_PORT + API_KEY               │
└──────┬────────────────────────┬──────────────────────────┬───────────┘
       │ LoRa (SX1276 SPI)      │ Wi-Fi HaLow (UDP)        │ HTTP (dev)
┌──────▼────────────┐ ┌─────────▼──────────┐ ┌─────────────▼───────────┐
│  Layer 2 — Nodes  │ │  Layer 2 — Nodes   │ │  Layer 2 — Nodes (sim)  │
│  Field sensors,   │ │  Cameras,          │ │  Python BaseNode +      │
│  borewells,       │ │  greenhouses,      │ │  shared simlib          │
│  fence sensors    │ │  UAV telemetry…    │ │  (used in dev/demo)     │
└───────────────────┘ └────────────────────┘ └─────────────────────────┘

┌──────────────────────────────────────────────────────────────────────┐
│  Layer 1 — Physical sensors & actuators                              │
│  DHT22, capacitive moisture, BH1750, NPK RS485, ADXL355, FLIR…       │
└──────────────────────────────────────────────────────────────────────┘
```

Each layer talks only to its immediate neighbours through well-defined interfaces; replacing one layer (e.g. swapping a node simulator for real hardware) doesn't ripple upward.

---

## 3. End-to-End Data Flow

1. **Sensor read** — a node reads physical or simulated sensors and produces a JSON dict, e.g.
   `{"track-vibration": {"rms_g": 0.08, "peak_g": 0.31, "rail_temp_c": 32.1, ...}, "ts": "...", "node_id": "track-01"}`.

2. **Node → Gateway** — the node calls `POST http://gateway:<port>/api/v1/node/<node_id>/data` with header `X-Radio-Type: lora|halow`. In production this same dict is serialised onto the LoRa / HaLow link and reassembled by the gateway.

3. **Packet parse** — the gateway converts the radio packet into a normalised reading.

4. **Container split** — the forwarder iterates each top-level key in the reading. Each key maps to a CSE *container* under the gateway's AE:
   `/{cse_id}/{AE_NAME}/{key}/data` (e.g. `/id-in/CSmartRail/track-vibration/data`).

5. **CIN push** — for every sensor value the forwarder POSTs a `ContentInstance` (oneM2M type 4) to the container. The CIN body wraps the data with origin metadata:
   `{"sensor": "track-vibration", "data": {...}, "node_id": "...", "gateway": "...", "ts": "..."}`.

6. **Auto-create containers** — if a container doesn't exist yet, the gateway auto-creates it (oneM2M type 3, `mni` capped for FIFO retention).

7. **Notifications** — the CSE evaluates active subscriptions. WebSocket clients listening on the container path receive a `m2m:sgn` notification with the new CIN payload. HTTP subscribers receive an outbound POST with store-and-forward retry.

8. **UI update** — the dashboard updates the relevant card, pushes a Chart.js sparkline point, evaluates manifest alert rules, and updates the map marker / alerts tab.

---

## 4. oneM2M Resource Model

```
/id-in                         (CSEBase, ty=5)
├── CSmartAgri/                (AE, ty=2)        — Agriculture
│   ├── temperature/           (Container, ty=3)
│   │   └── data/              (Container, ty=3)
│   │       ├── cin_xxx        (ContentInstance, ty=4)
│   │       └── ...
│   ├── soil-moisture/data/
│   ├── npk/data/
│   ├── water-level/data/
│   ├── pump-motor/data/
│   ├── weather/data/
│   └── greenhouse/data/
│
├── CSmartRail/                (AE, ty=2)        — Railways
│   ├── track-vibration/data/
│   ├── level-crossing/data/
│   ├── signal-light/data/
│   ├── axle-counter/data/
│   ├── catenary/data/
│   ├── bridge-strain/data/
│   └── predictive-maintenance/data/
│
├── CSmartDefense/             — Defense
│   ├── perimeter-fence/data/
│   ├── thermal-camera/data/
│   ├── seismic-ground/data/
│   ├── rf-spectrum/data/
│   ├── uav-telemetry/data/
│   ├── ammo-depot/data/
│   └── soldier-monitor/data/
│
├── CSmartCity/                — Smart City
│   └── (7 containers)
│
└── CSmartFactory/             — Industrial
    └── (7 containers)
```

**Naming convention**

| Layer | Naming | Example |
|-------|--------|---------|
| CSE ID | `id-in` (configurable) | `id-in` |
| AE | `C<VerticalName>` (admin-created) | `CSmartRail` |
| Container | sensor type, slug-style | `track-vibration` |
| Data container | always `data` | `track-vibration/data` |
| ContentInstance | auto-generated CIN ID | `cin_8af72...` |

This makes every sensor type globally addressable as `/<cse>/<ae>/<sensor>/data` regardless of which gateway or physical node produced it.

---

## 5. The Five Verticals

Each vertical is **self-contained** under [verticals/&lt;id&gt;/](../verticals/) — it owns its node simulators, manifest, runner, and README. The platform has zero per-vertical code in the CSE, gateway, or UI — adding a new vertical is purely additive.

| Vertical | AE | Port | Node types | Tabs / sections | Alert rules |
|----------|-----|------|-----------|-----------------|------------|
| Agriculture | `CSmartAgri` | 5680 | field-sensor · borewell · drone · camera · weather · greenhouse | Field · Borewell · Drone · Camera/Weather/Greenhouse | 6 |
| Railways | `CSmartRail` | 5681 | track · level-crossing · signal · axle · catenary · bridge · PdM | Track · Signalling · Crossing · Power · PdM | 12 |
| Defense | `CSmartDefense` | 5682 | fence · thermal · seismic · RF · UAV · depot · soldier | Perimeter · Surveillance · Spectrum · Assets | 12 |
| Smart City | `CSmartCity` | 5683 | AQ · light · traffic · parking · waste · weather · flood | Environment · Traffic & Parking · Lighting & Waste · Hazards | 9 |
| Industrial | `CSmartFactory` | 5684 | vibration · motor · thermal · OEE · air · conveyor · energy | Machine Health · Electrical · Production · Utilities | 13 |

### 5.1 Agriculture

Smart farm scenario emphasising irrigation control, drone-based spraying, climate, and surveillance. The two **new** nodes added to the original four are the **weather station** (BME280 + anemometer; rain detection toggles humidity / pressure dynamics) and the **greenhouse controller** (SCD40 CO₂ + SHT35; closed-loop vent / irrigation / grow-light control).

### 5.2 Railways

Track-side IoT for predictive maintenance and signalling health:

- **track-vibration**: 3-axis MEMS + strain gauge + tilt + rail temperature, with train-pass spike model
- **level-crossing**: barrier state machine (UP → LOWERING → DOWN → RAISING), motor current, vehicle counter, audio alarm
- **signal-light**: aspect cycle (GREEN → YELLOW → RED), lamp current / voltage / temperature, lamp-life tracking, fault injection
- **axle-counter**: section occupancy, axle / direction / speed / gross-weight
- **catenary**: 25 kV voltage, current draw, contact-wire tension and wear, arc detection
- **bridge-strain**: 3-gauge cluster, tilt, displacement, train-load effect
- **predictive-maintenance**: bogie bearing temperatures, gearbox oil, wheel-flat score → composite health score with stochastic fault progression

### 5.3 Defense

Border / perimeter scenario:

- **perimeter-fence**: PVDF vibration, intrusion-zone classification, tamper, wire continuity
- **thermal-camera**: scene min/max, target detect + classify (PERSON / VEHICLE / ANIMAL), range, azimuth
- **seismic-ground**: geophone RMS, dominant frequency, footstep / vehicle / digging classifier
- **rf-spectrum**: 433 / 915 / 2.4 / 5.8 GHz scan, drone signature DB, range estimate
- **uav-telemetry**: patrol UAV with mission states (PATROL → INVESTIGATE → RTB → LANDED), waypoint following, battery
- **ammo-depot**: environmental + smoke + door-state + access logging
- **soldier-monitor**: HR / body-temp / SpO₂ / GPS / fall detection wearable

### 5.4 Smart City

Urban IoT:

- **air-quality**: PM2.5 / PM10 / NO₂ / O₃ / CO₂ → US-EPA AQI bands
- **street-light**: ambient-lux-driven adaptive dim, current draw, lamp-hour tracking, fault
- **traffic-counter**: vehicles/minute, classification, avg speed, congestion level
- **parking-bay**: 24-bay block, per-bay occupancy, daily-demand curve
- **waste-bin**: fill % / weight / temp / lid / fire-alarm / pickup flag
- **city-weather**: T / RH / wind / rain / pressure / UV
- **flood-sensor**: storm-drain water level + rate-of-rise → flood state machine

### 5.5 Industrial / Smart Factory

Factory floor:

- **machine-vibration**: 3-axis MEMS RMS / peak / dominant-freq, bearing temp, **ISO 10816** severity
- **motor-current**: 3-phase V / I, kW, PF, THD, phase unbalance
- **thermal-monitor**: 6-point thermal cluster, hottest spot, gradient
- **production-counter**: PLC tag → OEE = A × P × Q, units, rejects, downtime
- **compressed-air**: pressure / flow / leak detect / dew point
- **conveyor-monitor**: speed / load / slip / tension, jam state
- **energy-meter**: plant kW / kWh, peak demand, harmonics, tariff period

---

## 6. The Manifest-Driven Dashboard

Rather than hand-build five separate HTML dashboards, the UI is **one generic SPA** driven by per-vertical JSON manifests. Adding a new vertical = drop in a manifest + sensor files. No UI changes.

### 6.1 Manifest schema (abridged)

```json
{
  "id": "railways",
  "name": "MMT Smart Railways",
  "subtitle": "Track health, signalling, crossings, catenary, PdM",
  "theme_color": "#d29922",
  "accent_color": "#f0883e",
  "app_ae": "CSmartRail",
  "gateway_port": 5681,
  "map": { "center": [28.7041, 77.1025], "zoom": 12, "tile_layer": "satellite" },
  "sections": [
    {
      "title": "Track Health",
      "icon": "🛤️",
      "cards": [
        {
          "container": "track-vibration",
          "title": "Track Vibration",
          "icon": "📈",
          "fields": [
            { "key": "rms_g",   "label": "RMS",   "unit": "g" },
            { "key": "peak_g",  "label": "Peak",  "unit": "g" },
            { "key": "rail_temp_c", "label": "Rail T", "unit": "°C" },
            { "key": "train_passing", "label": "Train", "type": "bool" }
          ],
          "chart_key": "rms_g",
          "alerts": [
            { "when": "rail_temp_c > 55", "level": "warning",  "message": "Rail buckling risk" },
            { "when": "rms_g > 0.6 and not train_passing", "level": "warning", "message": "Anomalous vibration" }
          ]
        }
      ]
    }
  ],
  "markers": [ { "container": "track-vibration", "icon": "🛤", "label": "Track sensor" } ]
}
```

### 6.2 What the dashboard does

| Concern | Driven by | Implementation |
|---------|-----------|----------------|
| Theme color | `accent_color` | CSS custom property `--accent` |
| Sections & cards | `sections[]` | DOM build from manifest |
| Live values | `fields[]` | WebSocket subscribe to `/cse/ae/<container>/data`; render keyed values |
| Sparkline | `chart_key` (+ optional `chart_map`) | Chart.js dataset, time-windowed (1h / 6h / 24h) |
| Alerts | `alerts[].when` (safe expression evaluator) | Per-card border + global Alerts tab + map marker color |
| Map | `map`, `markers[]` | Leaflet with circle-fan placement and live popup |
| Resource tree | discovery `fu=1` under the AE | Fallback browser of the CSE subtree |

The alert evaluator is a **sandboxed** sub-language: comparison ops, `and` / `or` / `not`, identifiers (data keys), numbers, strings. Dangerous tokens (`window`, `fetch`, `eval`, `process`, etc.) are rejected before execution.

---

## 7. Simulation Library

All vertical sensor modules build on [nodes/shared/simlib.py](../nodes/shared/simlib.py), which provides reusable, deterministic-when-helpful primitives:

| Primitive | Use cases |
|-----------|----------|
| `Diurnal(peak_hour, width)` | Sun cycle for temperature, light, irradiance, traffic intensity |
| `RandomWalk(start, lo, hi, sigma)` | Bounded drift (NPK, bearing temp, baselines) |
| `StateMachine(initial, transitions)` | Pump ON/OFF, signal aspects, barrier state, UAV mission |
| `EventSeries(rate, min_gap)` | Train passes, intrusions, drone detections (Poisson-like) |
| `GeoPath(start, waypoints, speed)` | Smoothed GPS trajectory for UAV / drone / soldier |
| `Vibration(base_rms, base_freq)` | 3-axis RMS / peak / dominant-freq with spike injection |
| `Battery(capacity_wh, percent)` | Charge / discharge with voltage estimation |

A new vertical sensor module is typically **40-80 lines**: a `Sim` class that composes a few primitives, then a one-line `declare(...)` call that turns it into a runnable `BaseNode`.

---

## 8. Vertical Launcher & Node Discovery

[nodes/shared/vertical_launcher.py](../nodes/shared/vertical_launcher.py) auto-discovers every `*.py` file in a vertical's `nodes/` folder, imports it, reads its module-level `NODE` (a `NodeSpec`), and starts each in its own thread. Each thread reuses [`BaseNode`](../nodes/shared/base_node.py) which handles:

- Gateway reachability check + wait
- Logging setup
- Periodic `read_sensors() → send()` loop with graceful shutdown
- Per-thread signal handling (so Ctrl-C in `run_all_nodes.py` cleanly terminates everything on Windows / Linux)

A vertical's `run_all.py` is **literally three lines**:

```python
from nodes.shared.vertical_launcher import launch
launch(__file__, default_gateway="http://localhost:5681", vertical_name="Railways")
```

---

## 9. Authentication & Multi-Tenancy

- **JWT** for browser sessions (login → bearer token → `Authorization: Bearer …` on every request).
- **API keys** for gateways and headless clients; each key is scoped to a tenant and a role.
- **Tenant ownership** on every resource — the resource tree filters reads by `tenant_id` to enforce isolation.
- **Admin role** for cross-tenant operations (create AEs, mint API keys, purge data).
- Every AE is **owned by the tenant** whose API key created it. Different verticals can belong to different tenants; the gateway only sees the AEs it's authorised for.

The dashboard WebSocket inherits these checks by passing the JWT on the `/ws?token=…` upgrade.

---

## 10. Deployment Topology

```
┌─────────────────────────────────────────────────────────────┐
│           Central server (single host or cluster)            │
│  ┌───────────────────────────────────────────────────────┐  │
│  │  FastAPI CSE  (Uvicorn workers, PostgreSQL backend)   │  │
│  │  :8000 HTTP + WebSocket                               │  │
│  └───────────────────────────────────────────────────────┘  │
└─────────────────────────────────────────────────────────────┘
        ▲             ▲             ▲             ▲
        │ HTTPS       │ HTTPS       │ HTTPS       │ HTTPS
        │             │             │             │
┌───────┴──────┐ ┌────┴─────────┐ ┌─┴───────────┐ ┌┴──────────────┐
│ Agri Gateway │ │ Rail Gateway │ │ Defense Gw  │ │ Factory Gw    │
│ AE_NAME=     │ │ AE_NAME=     │ │ AE_NAME=    │ │ AE_NAME=      │
│  CSmartAgri  │ │  CSmartRail  │ │ CSmartDef.. │ │ CSmartFactory │
│ HTTP :5680   │ │ HTTP :5681   │ │ HTTP :5682  │ │ HTTP :5684    │
│ LoRa 868MHz  │ │ LoRa 868MHz  │ │ LoRa/HaLow  │ │ HaLow 2.4G    │
└──────────────┘ └──────────────┘ └─────────────┘ └───────────────┘
   field, drone     track-side       border post     factory floor
```

A typical deployment runs **one gateway per site**, each with its own AE. A single Raspberry Pi 4 can host the gateway plus 1-2 short-range radios. The central CSE scales horizontally behind a TLS load balancer (stateless except for the PostgreSQL backing store and the in-memory WebSocket connection table).

---

## 11. From Simulation to Real Hardware

The path from demo to deployed system is deliberately short:

| Today (sim) | Production |
|-------------|-----------|
| `simlib.RandomWalk` returns a temperature | `i2c_dev` reads a DS18B20 |
| `EventSeries.step()` fires an intrusion event | PVDF cable analog input crosses threshold |
| `GeoPath.step()` returns synthesised GPS | RTK GPS module returns NMEA |
| Node POSTs JSON to gateway over HTTP (dev) | Node transmits CBOR over LoRa / HaLow RF |
| Gateway HTTP receiver enqueues packet | Gateway `LoRaReceiver` / `HaLowReceiver` enqueues identical `RadioPacket` |
| Everything downstream | **Unchanged** — forwarder, CSE, UI, alerts |

Each node's `read_sensors()` method is a contract: the same return shape powers either simulator or driver. Swap the simulator class for a real driver class and the rest of the platform is unaffected.

---

## 12. Scale & Numbers

| Concern | Today |
|---------|-------|
| Verticals shipped | 5 |
| Sensor node types | 30 (sim, 6-7 per vertical) |
| Dashboard cards | 41 across all manifests |
| Alert rules | 52 across all manifests |
| oneM2M containers | ~35 (one per sensor type, auto-created on first push) |
| Lines of new code | ~3 500 (mostly small, ~50-line sensor modules) |

Per-vertical extension cost: a new vertical takes roughly **half a day** end-to-end — a few sensor sim files plus a manifest.

---

## 13. Future Work

1. **Real hardware drivers** for each sensor type, in node `drivers/` folders alongside the simulators.
2. **Edge inference** on the gateway (e.g. ONNX runtime classifying vibration spikes locally before forwarding).
3. **CoAP binding** alongside HTTP for constrained devices.
4. **Mobile companion app** consuming the same WebSocket stream.
5. **Vertical marketplace** — package each vertical (manifest + nodes + drivers) as an installable extension.
6. **AlertManager bridge** to push critical alerts to PagerDuty / Opsgenie / Slack.
7. **Time-series store** alongside PostgreSQL (e.g. TimescaleDB hypertable, or ClickHouse) for long-range analytics.

---

## 14. Repository Map

```
mmt-iot/
├── run.py                      FastAPI entry point
├── httpbinding/                oneM2M HTTP binding (TS-0009)
├── onem2m/                     Resource tree, models, discovery
├── auth/                       JWT + API key + tenants
├── ae/                         CSEBase bootstrap
├── rpi-gateway/                Raspberry Pi gateway (radios + forwarder)
├── nodes/
│   ├── shared/
│   │   ├── simlib.py           ★ reusable sim primitives
│   │   ├── vertical_node.py    ★ declare() helper
│   │   ├── vertical_launcher.py ★ node auto-discovery + multi-thread runner
│   │   └── base_node.py        Lifecycle / transport (legacy + new)
│   ├── lora-field-sensor/      Original agri sensors (preserved)
│   ├── lora-borewell/          …
│   ├── lora-drone/             …
│   └── halow-camera/           …
├── verticals/                  ★ NEW
│   ├── agriculture/            (manifest + 2 extra nodes)
│   ├── railways/               (manifest + 7 nodes)
│   ├── defense/                (manifest + 7 nodes)
│   ├── smartcity/              (manifest + 7 nodes)
│   ├── industrial/             (manifest + 7 nodes)
│   ├── start_all_gateways.bat
│   └── start_all_nodes.bat
├── ui/
│   ├── index.html              Original agriculture-only dashboard
│   ├── launcher.html           ★ NEW — vertical picker
│   ├── vertical.html           ★ NEW — generic dashboard
│   ├── js/
│   │   ├── onem2m_client.js
│   │   ├── ws_client.js
│   │   └── vertical_dashboard.js  ★ NEW
│   └── css/dashboard.css
├── scripts/
│   ├── init_db.py
│   ├── create_admin.py
│   ├── create_app.py
│   └── create_vertical_aes.py  ★ NEW — one-shot AE creation for all 5
└── docs/
    ├── design.md
    └── ARCHITECTURE.md         ← this document
```

---

## 15. Glossary

| Term | Meaning |
|------|---------|
| **CSE** | oneM2M Common Services Entity — the middleware hub |
| **AE** | Application Entity — a logical app namespace under the CSE |
| **Container** | A oneM2M holder for a stream of ContentInstances; FIFO with `mni` cap |
| **CIN** | ContentInstance — one immutable sensor reading inside a container |
| **`la`** | Virtual child of a container that always resolves to the latest CIN |
| **AE_NAME** | The AE this gateway forwards into (`CSmartAgri`, `CSmartRail`, …) |
| **Vertical** | A bundled application scenario (manifest + nodes + dashboard) |
| **Manifest** | Per-vertical JSON declaring sections, cards, alerts, markers |
| **Sim primitive** | A reusable building block in `nodes/shared/simlib.py` |
| **NodeSpec** | A `declare(...)`-produced descriptor that the launcher turns into a thread |
