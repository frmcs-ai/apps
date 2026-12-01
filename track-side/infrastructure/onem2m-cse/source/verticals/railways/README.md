# Railways Vertical

Track-side IoT for predictive maintenance, signalling health, crossings, catenary monitoring, and bogie diagnostics.

## Containers (under AE `CSmartRail`)

| Container | Source node | Sensors / signals |
|-----------|-------------|-------------------|
| `track-vibration` | lora-track-monitor | RMS / peak / dom-freq / rail temp / strain / tilt / train pass |
| `level-crossing` | lora-level-crossing | Barrier state, approach signal, audio, motor current, vehicle count |
| `signal-light` | lora-signal-light | Aspect, current, voltage, lamp temp, hours, fault |
| `axle-counter` | lora-axle-counter | Section occupancy, axle count, last speed/dir/weight |
| `catenary` | halow-catenary-monitor | 25 kV voltage / current, tension, wear, arc, icing |
| `bridge-strain` | lora-bridge-strain | 3 strain gauges, tilt, displacement, deck temp, train load |
| `predictive-maintenance` | halow-predictive-maintenance | Bearing temps, gearbox oil, wheel flat, health score |

## Run

```bash
# 1. Start a dedicated gateway pointing at the railways AE
cd rpi-gateway
AE_NAME=CSmartRail HTTP_RECEIVER_PORT=5681 python run_gateway.py

# 2. Launch all railway nodes
cd ../verticals/railways
python run_all.py
```

## Dashboard

`http://localhost:8000/ui/vertical.html?v=railways`

## Alerts demonstrated

- Track buckling (rail temp > 55 °C)
- Track tilt out of spec
- Signal lamp fault / lamp end of life
- Catenary voltage out of band / contact wear > 80%
- Bogie bearing overheat / health degraded
