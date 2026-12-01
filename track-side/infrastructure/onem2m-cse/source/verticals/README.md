# MMT IoT Verticals

End-to-end application scenarios that exercise the MMT oneM2M CSE with realistic simulated sensors, a manifest-driven dashboard, and a clear path to swap simulators for real LoRa / Wi-Fi HaLow / ESP32 hardware later.

## Verticals

| ID | App AE | Gateway port | Node count | Description |
|----|--------|-------------|-----------|-------------|
| `agriculture` | `CSmartAgri` | 5680 | 4 (legacy) + 2 (new) | Field sensors, borewell, drone, camera, weather, greenhouse |
| `railways` | `CSmartRail` | 5681 | 7 | Track health, signals, level crossings, axle counters, catenary, bridge strain, PdM |
| `defense` | `CSmartDefense` | 5682 | 7 | Perimeter, thermal, seismic, RF / drone detect, UAV, depot, soldier vitals |
| `smartcity` | `CSmartCity` | 5683 | 7 | Air quality, lighting, traffic, parking, bins, weather, flood |
| `industrial` | `CSmartFactory` | 5684 | 7 | Vibration, 3-phase motor, thermal, OEE, conveyor, compressed air, energy |
| `healthcare` | `CSmartHealth` | 5685 | 1 | ESP32 wearable patient monitor: heart rate/SpO₂, body temp, ECG, fall detection, room air, buzzer, battery |

Each vertical has:

- `manifest.json` — declarative dashboard config (sections, cards, fields, alerts, markers)
- `nodes/<sensor>.py` — self-contained sensor simulators built on `nodes/shared/simlib.py`
- `run_all.py` — multi-threaded launcher that runs every node in the folder
- `README.md` — per-vertical notes
- A live dashboard at `/ui/vertical.html?v=<id>` (or pick from `/ui/launcher.html`)

## Architecture

```
Sensor Node (sim)             Gateway                    CSE
┌──────────────┐    HTTP*  ┌──────────────┐  POST   ┌────────────────┐
│ Simulated    │──────────►│ rpi-gateway/ │────────►│ FastAPI oneM2M │
│ Vibration,   │  (LoRa /  │ AE_NAME=     │  /la,   │ PostgreSQL     │
│ GPS, vitals  │  HaLow    │ CSmart*     │  /sub   │ WebSocket      │
│ ...          │  later)   │ port=568x    │         └────────┬───────┘
└──────────────┘           └──────────────┘                  │
                                                   ┌────────▼────────┐
                                                   │ ui/vertical.html │
                                                   │ (manifest-       │
                                                   │  driven SPA)     │
                                                   └──────────────────┘
```

The dashboard uses one HTML page (`ui/vertical.html`) plus one JS module (`ui/js/vertical_dashboard.js`) and is fully driven by the per-vertical `manifest.json`. Adding a new vertical = drop in a manifest + a few sensor files; no UI changes required.

## Quick start (all verticals at once)

```bash
# 1. Start the CSE
python run.py

# 2. (once) Get an API key for your tenant from /admin/api-keys
#    then create all vertical AEs
python scripts/create_vertical_aes.py --api-key mmt_xxxxxxxx

# 3. Start one gateway per vertical (Windows)
set API_KEY=mmt_xxxxxxxx
verticals\start_all_gateways.bat

# 4. Start every node fleet
verticals\start_all_nodes.bat

# 5. Open the launcher
#    http://localhost:8000/ui/launcher.html
```

## Adding a new vertical

1. Create `verticals/<id>/manifest.json` (use any existing one as a template — `sections[].cards[]` is the main thing).
2. Drop sensor node files under `verticals/<id>/nodes/` — each is `~40-80` lines using `nodes/shared/simlib.py` primitives and `nodes/shared/vertical_node.py:declare(...)`.
3. Add `verticals/<id>/run_all.py` (3 lines using `nodes.shared.vertical_launcher.launch`).
4. Pick a free gateway port and an unused `C…` AE name; create the AE via `scripts/create_app.py`.
5. Add a card to `ui/launcher.html` if you want it in the picker.

The new vertical will be reachable at `/ui/vertical.html?v=<id>` with no other code changes.

## Shared simulation library (`nodes/shared/simlib.py`)

| Class | Use |
|-------|-----|
| `Diurnal` | Bell-curve following sun cycle (temp, light, traffic, irradiance) |
| `RandomWalk` | Bounded drift (NPK, bearing temp, baselines) |
| `StateMachine` | Discrete states with weighted transitions (motor, signal aspect, barrier) |
| `EventSeries` | Sparse Poisson-like events (intrusion, train pass, drone detect) |
| `GeoPath` | Smoothed GPS trajectory with optional waypoints (UAV, drone, soldier) |
| `Vibration` | 3-axis RMS / peak / dominant-freq with optional fault spikes |
| `Battery` | Charge / discharge with voltage estimation |
| `coin`, `gauss`, `clamp` | Helper primitives |
