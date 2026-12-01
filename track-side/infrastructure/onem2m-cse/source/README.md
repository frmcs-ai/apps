# MMT IoT Gateway Platform

A **oneM2M-compliant Common Services Entity (CSE)** that serves as standardized middleware for IoT sensor data collection, storage, and distribution. Field gateways (Raspberry Pi with LoRa / Wi-Fi HaLow radios, or plain HTTP in development) feed sensor data into a hierarchical resource tree backed by PostgreSQL, and manifest-driven dashboards visualize it live.

Built for the [MakeMyTechnology (MMT)](https://makemytechnology.com) IoT Gateway product line.

---

## 🚀 Quick Start (Docker — recommended)

Everything runs in containers: the database, the CSE, one gateway per vertical, and all simulated sensor fleets.

**Prerequisites:** [Docker Desktop](https://www.docker.com/products/docker-desktop/) running.

```cmd
git clone https://github.com/Makemytechnology/mmt-iot.git
cd mmt-iot

setup.bat     :: one-time: builds the image, creates DB + admin + API key + vertical AEs
start.bat     :: every day: brings everything up and opens the dashboard
stop.bat      :: stops all containers (data is kept)
```

Then log in at **http://localhost:8001** with `admin` / `admin123` and pick a vertical from the launcher.

> `setup.bat` is safe to re-run. For a completely clean slate it offers to reset the database.
> Linux/macOS users: run the equivalent `docker compose` steps from `setup.bat` manually.

## 🧩 Verticals

Six end-to-end IoT scenarios ship in [verticals/](verticals/), each with simulated sensor nodes, a manifest-driven dashboard, a live SVG scene, and ready-to-run launchers. Real sensors plug in later **without changing the application layer** — the simulators produce the exact JSON shape the real firmware will send.

| Vertical | AE | Gateway port | Node types | Dashboard |
|----------|-----|-------------|-----------|-----------|
| 🌾 [Agriculture](verticals/agriculture/) | `CSmartAgri` | 5680 | 7 (field, borewell, drone, camera, weather, greenhouse, **ESP32 field node**) | `/ui/vertical.html?v=agriculture` |
| 🛤️ [Railways](verticals/railways/) | `CSmartRail` | 5681 | 7 (track, signals, crossings, axle, catenary, bridge, PdM) | `/ui/vertical.html?v=railways` |
| 🛡️ [Defense](verticals/defense/) | `CSmartDefense` | 5682 | 7 (fence, thermal, seismic, RF, UAV, depot, soldier) | `/ui/vertical.html?v=defense` |
| 🏙️ [Smart City](verticals/smartcity/) | `CSmartCity` | 5683 | 7 (AQ, lighting, traffic, parking, bins, weather, flood) | `/ui/vertical.html?v=smartcity` |
| 🏭 [Industrial](verticals/industrial/) | `CSmartFactory` | 5684 | 7 (vibration, motor, thermal, OEE, air, conveyor, energy) | `/ui/vertical.html?v=industrial` |
| 🏥 [Healthcare](verticals/healthcare/) | `CSmartHealth` | 5685 | 1 (**ESP32 patient monitor**: heart rate/SpO₂, body temp, ECG, fall detection, room air, buzzer, battery) | `/ui/vertical.html?v=healthcare` |

Browse all of them from the launcher at `/ui/launcher.html`.

> In the default Docker stack, the **agriculture**, **railways** and **healthcare** gateways + node fleets run out of the box. Defense, Smart City and Industrial can be started natively (see [verticals/README.md](verticals/README.md)) or added to `docker-compose.yml` the same way.

## 🔌 ESP32 hardware nodes

Two verticals are built 1:1 from real ESP32 bills of materials, so the simulator can be swapped for the physical device with **zero platform changes**:

| Node | Vertical | Sensors |
|------|----------|---------|
| [ESP32 Field Node](verticals/agriculture/nodes/esp32_field.py) | Agriculture | Capacitive soil moisture, AHT20 (temp/RH), BH1750 (lux), DS18B20 (soil temp), YF-S201 (flow), float switch (tank), PH-4502C, LiPo + TP4056 |
| [ESP32 Patient Monitor](verticals/healthcare/nodes/esp32_patient.py) | Healthcare | MAX30102 (HR/SpO₂), TMP117 (body temp), AD8232 (ECG), MPU-6050 (fall), MQ-135 (air), active buzzer, 18650 + TP4056, SSD1306 OLED |

To go live with real hardware, flash the ESP32 to POST the same JSON shape to its gateway:

```
POST http://<gateway-ip>:<gateway-port>/api/v1/node/<node-id>/data
Header: X-Radio-Type: halow
```

…then stop the matching simulator (`docker compose stop nodes-agri` / `nodes-health`). The dashboard keeps working unchanged.

## ✨ Key Features

- **oneM2M standards compliance** — full resource tree with hierarchical CRUD, TS-0009 HTTP binding, X-M2M headers, `la`/`ol` virtual resources
- **Multi-gateway architecture** — one gateway per vertical, all feeding a single central CSE
- **Dynamic AE registration** — applications self-register at runtime via HTTP API
- **PostgreSQL persistence** — JSONB attributes, connection pooling, atomic transactions
- **Real-time notifications** — WebSocket subscriptions with persistent tracking
- **Multi-tenant authentication** — JWT tokens, API keys for gateways, role-based access
- **Manifest-driven dashboards** — add a vertical with a JSON manifest + a few ~60-line sensor files; no UI code changes
- **Live SVG scenes** — animated dioramas (farm, city block, hospital ward…) driven by live sensor data
- **Data retention** — container-level max-instance enforcement with automatic FIFO cleanup
- **Resource discovery** — FilterCriteria-based search with type, label, and date filtering

## 🏗️ Architecture

```
IoT Sensor Nodes                 Field Gateways                     Central CSE
┌────────────────┐              ┌───────────────────┐           ┌──────────────────┐
│ ESP32 field    │─Wi-Fi/HTTP─► │                   │           │  FastAPI + Uvi.  │
│ ESP32 patient  │─Wi-Fi/HTTP─► │  rpi-gateway/     │──HTTP──►  │  oneM2M Engine   │
│ LoRa sensors   │─LoRa RF────► │  (parse, split,   │  POST     │  PostgreSQL      │
│ HaLow cameras  │─HaLow UDP──► │   retry-forward)  │           │  WebSocket Mgr   │
└────────────────┘              └───────────────────┘           └────────┬─────────┘
                                 one per vertical                        │
                                 ports 5680…5685                  ┌──────▼──────┐
                                                                  │   Web UI    │
                                                                  │ launcher +  │
                                                                  │ dashboards  │
                                                                  └─────────────┘
```

Data lands sensor-centric in the resource tree: `/{cse}/{vertical-AE}/{container}/data/{cin}` — e.g. `/id-in/CSmartHealth/heart-rate/data/cin_…`.

## 📁 Project Structure

```
mmt-iot/
├── run.py                  # Entry point (FastAPI + Uvicorn)
├── config.py               # Environment-based configuration
├── docker-compose.yml      # Full stack: db, cse, gateways, node fleets
├── Dockerfile              # Shared image for CSE / gateways / nodes
├── setup.bat / start.bat / stop.bat   # Windows Docker workflow
│
├── onem2m/                 # oneM2M resource engine
│   ├── resource_tree.py    # CRUD + la/ol virtual resources, atomic transactions
│   ├── db.py               # PostgreSQL connection pooling
│   ├── discovery.py        # FilterCriteria search
│   └── constants.py        # Resource types, response codes
│
├── httpbinding/            # HTTP protocol binding (TS-0009)
│   ├── app.py              # FastAPI application factory
│   ├── routes.py           # CRUD route handlers
│   └── websocket_handler.py
│
├── auth/                   # JWT + API keys + multi-tenancy
│
├── ui/                     # Web dashboard (SPA)
│   ├── login.html          # Login → vertical launcher
│   ├── launcher.html       # Vertical picker
│   ├── vertical.html       # Manifest-driven dashboard (all verticals)
│   ├── agri-classic.html   # Original hand-built agriculture dashboard
│   └── js/scenes/          # Live SVG scenes per vertical
│
├── verticals/              # Six application scenarios (see table above)
│   └── <id>/               #   manifest.json + nodes/*.py + run_all.py + README
│
├── nodes/                  # Legacy agriculture core nodes + shared node framework
│   └── shared/             #   simlib.py primitives, BaseNode, launchers
│
├── rpi-gateway/            # Field gateway (LoRa SPI / HaLow UDP / HTTP receiver)
│
└── scripts/                # create_admin, create_app, create_vertical_aes, init_db
```

## ⚙️ Configuration

All settings are environment variables (see `config.py`). Docker sets these for you; the table shows native-run defaults:

| Variable | Default | Description |
|----------|---------|-------------|
| `CSE_ID` | `id-in` | CSEBase identifier |
| `CSE_NAME` | `MMT-IoT-CSE` | CSE display name |
| `DATABASE_URL` / `DB_*` | `localhost:5432/onem2m_cse` | PostgreSQL connection |
| `HTTP_HOST` | `0.0.0.0` | Server bind address |
| `HTTP_PORT` | `8000` (native) / `8001` (Docker) | Server port |
| `CSE_BASE_URL` | `http://localhost:8000` | Public URL for clients |
| `JWT_SECRET` | `change-me-in-production` | JWT signing key |
| `JWT_EXPIRY_HOURS` | `24` | Token validity period |
| `API_KEY` | — | Gateway API key (written to `.env` by `setup.bat`) |

## 🌐 API Overview

The CSE exposes a oneM2M-compliant HTTP API with standard X-M2M headers (examples use the Docker port 8001):

```bash
# Create an Application Entity
curl -X POST http://localhost:8001/id-in \
  -H "X-M2M-Origin: admin" -H "X-M2M-RI: req-001" \
  -H "Content-Type: application/json; ty=2" \
  -d '{"rn": "MyApp", "api": "N.example.myapp", "rr": true}'

# Create a Container
curl -X POST http://localhost:8001/id-in/MyApp \
  -H "X-M2M-Origin: admin" -H "X-M2M-RI: req-002" \
  -H "Content-Type: application/json; ty=3" \
  -d '{"rn": "temperature", "mni": 100}'

# Create a ContentInstance (sensor reading)
curl -X POST http://localhost:8001/id-in/MyApp/temperature \
  -H "X-M2M-Origin: admin" -H "X-M2M-RI: req-003" \
  -H "Content-Type: application/json; ty=4" \
  -d '{"con": {"value": 28.5, "unit": "celsius"}}'

# Retrieve the latest reading (la = latest, ol = oldest)
curl http://localhost:8001/id-in/MyApp/temperature/la \
  -H "X-M2M-Origin: admin" -H "X-M2M-RI: req-004"

# Discover resources by type
curl "http://localhost:8001/id-in?fu=1&ty=3" \
  -H "X-M2M-Origin: admin" -H "X-M2M-RI: req-005"
```

## 🐍 Native Run (without Docker)

<details>
<summary>Click to expand</summary>

**Prerequisites:** Python 3.10+, PostgreSQL 14+

```bash
python -m venv .venv
source .venv/bin/activate        # Windows: .venv\Scripts\activate
pip install -r requirements.txt

createdb onem2m_cse
python scripts/init_db.py
python scripts/create_admin.py   # prints the API key

python run.py                    # CSE on http://localhost:8000
```

Create the vertical AEs, then start gateways and node fleets:

```cmd
python scripts\create_vertical_aes.py --api-key mmt_xxxxxxxx
set API_KEY=mmt_xxxxxxxx
verticals\start_all_gateways.bat
verticals\start_all_nodes.bat
```

</details>

## 🛠️ Technology Stack

| Layer | Technology |
|-------|-----------|
| Runtime | Python 3.10+ |
| Web framework | FastAPI + Uvicorn |
| Validation | Pydantic v2 |
| Database | PostgreSQL (psycopg2, JSONB) |
| Auth | JWT (PyJWT) + bcrypt |
| Frontend | Vanilla JS, Chart.js, Leaflet.js |
| Real-time | WebSocket |
| Deployment | Docker Compose |
| Gateway radios | LoRa (SX1276 SPI), Wi-Fi HaLow (UDP), HTTP (dev / ESP32 Wi-Fi) |

## 📚 Documentation

- [Verticals guide](verticals/README.md) — all scenarios, shared simulation library, adding a new vertical
- [Design Document](docs/design.md) — full system architecture and module design
- [Gateway Design](rpi-gateway/DESIGN_DOCUMENT.md) — Raspberry Pi gateway architecture
- [Original Design Document](DESIGN_DOCUMENT.md) — detailed implementation reference

## 📄 License

Proprietary — MakeMyTechnology (MMT). All rights reserved.
