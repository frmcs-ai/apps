# Raspberry Pi IoT Gateway - Design Document

**Project**: MakeMyTechnology (MMT) IoT Gateway - RPi Data Forwarder
**Version**: 1.1
**Date**: 2026-02-20
**Parent Project**: MMT oneM2M CSE (see `../DESIGN_DOCUMENT.md`)

---

## Table of Contents

1. [Executive Summary](#1-executive-summary)
2. [System Architecture](#2-system-architecture)
3. [Node Identification & CSE Resource Mapping](#3-node-identification--cse-resource-mapping)
4. [Module Design](#4-module-design)
5. [Radio Interfaces](#5-radio-interfaces)
6. [Packet Formats & Parsing](#6-packet-formats--parsing)
7. [Data Forwarding Pipeline](#7-data-forwarding-pipeline)
8. [oneM2M Client](#8-onem2m-client)
9. [Deployment & Configuration](#9-deployment--configuration)
10. [Testing & Simulation](#10-testing--simulation)
11. [File Inventory](#11-file-inventory)

---

## 1. Executive Summary

The Raspberry Pi IoT Gateway is a **data forwarder** that sits between field-deployed IoT sensor nodes and the central MMT oneM2M CSE. It receives sensor data from external nodes over radio interfaces (LoRa, Wi-Fi HaLow) and forwards it to the CSE as oneM2M ContentInstances via HTTP.

**Key design principle**: The gateway has **no sensors of its own**. All sensor hardware (BME280, soil probes, GPS, etc.) resides on the IoT nodes. The gateway is purely a radio-to-HTTP bridge.

**Capabilities:**
- Receive packets from IoT nodes via LoRa (SX1276/SX1278 SPI), Wi-Fi HaLow (UDP), and HTTP POST (dev mode)
- Parse JSON and compact binary TLV payload formats
- **Per-sensor data splitting** via SENSOR_CONTAINER_MAP — each node's multi-sensor reading is split into individual CINs per sensor type (17 sensor containers across 4 node types)
- Self-register as an Application Entity (AE) on the CSE at startup
- Auto-create container hierarchy per sensor on first data arrival
- Buffer and retry when CSE is temporarily unreachable
- Built-in radio simulator for development/testing without hardware
- **Platform auto-detection** — LoRa/HaLow enabled on Raspberry Pi, HTTP receiver enabled on Windows/Mac
- Clean Windows Ctrl+C handling via `_win_terminate_batch()` (no "Terminate batch job?" prompt)
- Run as a systemd service for unattended operation

**Technology stack:** Python 3, `requests`, `spidev`, `RPi.GPIO`

**Supported node types:**

| Node | Radio | Sensors |
|------|-------|---------|
| lora-field-sensor | LoRa | temperature, soil-moisture, light, npk |
| lora-borewell | LoRa | water-level, pump-motor, water-flow, tank-level |
| lora-drone | LoRa | drone-gps, drone-battery, drone-spray, drone-mission |
| halow-camera | HaLow | motion-detection, camera-power, camera-network, camera-status |

---

## 2. System Architecture

### 2.1 End-to-End System View

```
                        FIELD                                          CLOUD / SERVER
  ┌─────────────────────────────────────┐        ┌──────────────────────────────────────────┐
  │                                     │        │                                          │
  │  ┌──────────┐    LoRa               │        │     ┌──────────────────────────────┐     │
  │  │ IoT Node │ ·  ·  ·  ·  ·  ·  ┐  │        │     │  oneM2M CSE                  │     │
  │  │ (sensors)│                    │  │        │     │  (FastAPI + PostgreSQL)       │     │
  │  └──────────┘                    │  │        │     │                              │     │
  │                                  │  │        │     │  /id-in                      │     │
  │  ┌──────────┐    LoRa            │  │  HTTP  │     │    └── Crpi-gw01  (AE)       │     │
  │  │ IoT Node │ ·  ·  ·  ·  ·  ┐  │  │  POST  │     │          ├── node-0001       │     │
  │  │ (sensors)│                 │  │  ├───────►│     │          │   └── data (CINs) │     │
  │  └──────────┘                 ▼  │  │        │     │          ├── node-0002       │     │
  │                          ┌────────┤  │        │     │          │   └── data (CINs) │     │
  │  ┌──────────┐  HaLow    │  RPi   │  │        │     │          └── halow-0010     │     │
  │  │ IoT Node │ )))))))►  │Gateway │──┤        │     │              └── data (CINs) │     │
  │  │ (sensors)│  (UDP)    │        │  │        │     └──────────────────────────────┘     │
  │  └──────────┘           │rpi-gw01│  │        │                    │                     │
  │                          └────────┤  │        │     ┌──────────────┴───────────────┐     │
  │  ┌──────────┐    LoRa       │     │  │        │     │  Web Dashboard               │     │
  │  │ IoT Node │ ·  ·  ·  ·  ·┘     │  │        │     │  (ui/index.html)             │     │
  │  │ (sensors)│                     │  │        │     │  Real-time sensor display     │     │
  │  └──────────┘                     │  │        │     └──────────────────────────────┘     │
  │                                     │        │                                          │
  └─────────────────────────────────────┘        └──────────────────────────────────────────┘
```

### 2.2 Internal Gateway Architecture

```
  ┌─────────────────────────────────────────────────────────────────────┐
  │  Raspberry Pi Gateway (run_gateway.py)                              │
  │                                                                     │
  │  ┌──────────────┐     ┌──────────────┐     ┌──────────────────┐    │
  │  │ LoRa Receiver│     │              │     │                  │    │
  │  │ (SPI/GPIO)   │────►│              │     │                  │    │
  │  │ Thread: lora │     │              │     │  Packet          │    │
  │  └──────────────┘     │  Radio       │────►│  Processor       │    │
  │                       │  Queue       │     │  (parse JSON/TLV)│    │
  │  ┌──────────────┐     │              │     │  Thread: parser  │    │
  │  │HaLow Receiver│────►│  RadioPacket │     │                  │    │
  │  │ (UDP socket) │     │  objects     │     └────────┬─────────┘    │
  │  │ Thread: halow│     │              │              │              │
  │  └──────────────┘     │              │       ┌──────▼──────┐       │
  │                       │              │       │             │       │
  │  ┌──────────────┐     │              │       │  Data       │       │
  │  │HTTP Receiver │────►│              │       │  Queue      │       │
  │  │ (FastAPI)    │     └──────────────┘       │             │       │
  │  │ Port: 5680   │                            │  sensor     │       │
  │  │ (dev mode)   │                            │  dicts      │       │
  │  └──────────────┘                            └──────┬──────┘       │
  │                                                     │              │
  │  ┌──────────────┐                            ┌──────▼──────────┐   │
  │  │ Status       │                            │                 │   │
  │  │ Reporter     │                            │  Data Forwarder │   │
  │  │ Thread       │                            │  Thread         │   │
  │  └──────────────┘                            │                 │   │
  │                                              │  SENSOR_        │   │
  │  ┌──────────────┐                            │  CONTAINER_MAP  │   │
  │  │ oneM2M       │◄───────────────────────────│  per-sensor     │   │
  │  │ Client       │  push_cin() × N sensors    │  CIN splitting  │   │
  │  │ (HTTP)       │  ensure_container()        │                 │   │
  │  │              │  register_ae()             │  - HTTP POST    │   │
  │  └──────┬───────┘                            │  - Retry buffer │   │
  │         │                                    │                 │   │
  │         │                                    └─────────────────┘   │
  └─────────┼──────────────────────────────────────────────────────────┘
            │
            │  HTTP (requests library)
            ▼
      ┌───────────┐
      │  CSE      │
      │  :8000    │
      └───────────┘
```

### 2.3 Threading Model

The gateway uses a multi-threaded pipeline with two shared queues:

| Thread | Name | Role |
|--------|------|------|
| `lora-rx` | LoRaReceiver | Polls SPI DIO0 pin, reads FIFO, enqueues RadioPacket (RPi only) |
| `halow-rx` | HaLowReceiver | Blocks on UDP recvfrom, parses datagram, enqueues RadioPacket |
| `http-rx` | HTTPReceiver | FastAPI server on port 5680, accepts POST /api/v1/node/{id}/data (dev mode) |
| `parser` | PacketProcessor | Drains radio queue, decodes payloads, enqueues sensor dicts |
| `forwarder` | DataForwarder | Drains data queue, splits per SENSOR_CONTAINER_MAP, HTTP POSTs to CSE |
| `status` | StatusReporter | Logs received/parsed/dropped stats every 30s |
| `main` | Main | Setup, signal handling, shutdown coordination, `_win_terminate_batch()` |

**Queue flow:**
```
RadioPacket ──► [Radio Queue (500)] ──► sensor dict ──► [Data Queue (500)] ──► HTTP POST
```

### 2.4 Component Responsibilities

| Component | File | Responsibility |
|-----------|------|---------------|
| **config** | `config.py` | All gateway settings, env-var overridable, platform auto-detection |
| **run_gateway** | `run_gateway.py` | Orchestrator, startup sequence, signal handling, simulator, `_win_terminate_batch()` |
| **onem2m_client** | `onem2m_client.py` | HTTP client with oneM2M headers, AE registration, container creation, CIN push |
| **forwarder** | `forwarder.py` | Queue drainer, **SENSOR_CONTAINER_MAP per-sensor splitting**, CSE forwarding via HTTP, retry buffer |
| **packet_parser** | `packet_parser.py` | JSON and binary TLV payload decoder |
| **radios/base** | `radios/base.py` | Abstract RadioReceiver interface, RadioPacket dataclass |
| **radios/lora** | `radios/lora_receiver.py` | SX1276 register-level SPI driver (RPi only) |
| **radios/halow** | `radios/halow_receiver.py` | UDP socket receiver for HaLow nodes |
| **radios/http** | `radios/http_receiver.py` | HTTP POST receiver for dev/testing (auto-enabled on Windows/Mac) |

---

## 3. Node Identification & CSE Resource Mapping

### 3.1 How Each Node is Uniquely Identified

Every IoT node is assigned a unique `node_id` that follows it from radio packet to CSE resource path:

**LoRa nodes**: The first 4 bytes of every LoRa packet are a `uint32` big-endian node identifier. The gateway formats this as `node-{hex}` (e.g., `node-001A`). This ID is programmed into the node's firmware.

**HaLow nodes**: The `node_id` field in the JSON UDP datagram (e.g., `"node_id": "halow-0012"`). If absent, derived from the IP address.

### 3.2 CSE Resource Tree Mapping

Each gateway registers as an AE, and each node gets its own container hierarchy:

```
/id-in                                 ← CSEBase
  └── Crpi-gw01                        ← AE (this gateway, auto-registered)
        ├── node-0001/                 ← Container (LoRa node)
        │     └── data/               ← Container (mni=200)
        │           ├── cin_a1b2...    ← CIN: {temperature_c, humidity_pct, soil_moisture_pct, ...}
        │           ├── cin_c3d4...    ← CIN: {temperature_c, humidity_pct, soil_moisture_pct, ...}
        │           └── ...            ← Up to mni=200, oldest auto-pruned
        ├── node-0002/
        │     └── data/
        │           └── ...
        ├── node-0003/
        │     └── data/
        │           └── ...
        ├── halow-0010/                ← Container (HaLow node)
        │     └── data/
        │           └── ...
        └── halow-0011/
              └── data/
                    └── ...
```

### 3.3 Unique Addressing

Every sensor reading is uniquely addressable at the CSE via:

```
/{cse_id}/{gateway_ae}/{node_id}/data/{cin_id}
```

Example:
```
/id-in/Crpi-gw01/node-0001/data/cin_148dd89d
```

**Discovery queries:**
```
# All nodes under this gateway
GET /id-in/Crpi-gw01?fu=1&ty=3&lvl=1

# All sensor readings from node-0001
GET /id-in/Crpi-gw01/node-0001/data?fu=1&ty=4

# Latest reading from node-0001
GET /id-in/Crpi-gw01/node-0001/data  → container.la points to latest CIN
```

### 3.4 ContentInstance Payload Structure

Each CIN's `con` field contains the full sensor reading plus radio metadata:

```json
{
  "temperature_c": 25.3,
  "humidity_pct": 65.0,
  "soil_moisture_pct": 37.6,
  "node_id": "node-0001",
  "radio": "lora",
  "rssi": -72.2,
  "snr": 7.9,
  "ts": "2026-02-16T07:09:08.576712+00:00"
}
```

The `node_id` and `radio` fields inside the CIN content allow clients to identify the source even when querying across multiple nodes (e.g., discovery across the entire gateway AE).

### 3.5 Multi-Gateway Isolation

Multiple Raspberry Pi gateways register separate AEs on the same CSE:

```
/id-in
  ├── Crpi-gw01          ← Gateway 1 (farm north)
  │     ├── node-0001
  │     ├── node-0002
  │     └── node-0003
  ├── Crpi-gw02          ← Gateway 2 (farm south)
  │     ├── node-0010
  │     ├── node-0011
  │     └── halow-0020
  └── Crpi-gw03          ← Gateway 3 (warehouse)
        ├── halow-0030
        └── halow-0031
```

Each gateway manages only its own nodes. The `GATEWAY_ID` env var controls the AE name (`C{GATEWAY_ID}`).

---

## 4. Module Design

### 4.1 run_gateway.py - Main Orchestrator

**Startup sequence:**
```
1. Parse CLI arguments (--simulate, --cse-url, --gateway-id)
2. Configure logging
3. Print banner with gateway ID, CSE URL, radio status
4. Create shared queues (radio_queue, data_queue)
5. Create OneM2MClient
6. Wait for CSE to be reachable (up to 30 attempts, 5s apart)
7. Register this gateway as AE on the CSE
8. Start PacketProcessor thread
9. Start DataForwarder thread
10. Start StatusReporter thread
11. Start radio receivers (or RadioSimulator if --simulate)
12. Wait for SIGINT/SIGTERM
13. Graceful shutdown: stop all threads in reverse order
```

**Signal handling:**
- `SIGINT` (Ctrl+C) and `SIGTERM` trigger graceful shutdown
- All threads are daemon threads with join timeouts
- LoRa SPI and GPIO resources are released on stop

**Classes in run_gateway.py:**

| Class | Role |
|-------|------|
| `PacketProcessor` | Bridges radio queue to data queue, tracks stats |
| `RadioSimulator` | Generates fake packets from 5 virtual nodes |
| `StatusReporter` | Periodic stats logging |

### 4.2 onem2m_client.py - CSE HTTP Client

Implements the oneM2M HTTP binding (TS-0009) for outbound requests.

**Class: OneM2MClient**

```
OneM2MClient
  |-- __init__(base_url, cse_id, originator, timeout)
  |       Creates requests.Session, initialises _known_containers cache
  |
  |-- check_cse() -> bool
  |       GET /{cse_id}, verify ty=5 (CSEBase)
  |
  |-- register_ae(ae_name, api, labels) -> bool
  |       Check if exists (GET), if not POST ty=2
  |       Handles RSC 2001 (created) and 4105 (conflict/exists)
  |
  |-- ensure_container(path, mni) -> bool
  |       Walk path segments, create each missing Container (ty=3)
  |       Uses _known_containers set to skip already-created paths
  |
  |-- push_cin(container_path, content) -> bool
  |       Calls ensure_container(), then POST ty=4 with con=content
  |
  |-- retrieve(path) -> (rsc, data)
  |-- create(parent, body, ty) -> (rsc, data)
  |-- update(path, body) -> (rsc, data)
  |-- delete(path) -> (rsc, data)
```

**oneM2M headers on every request:**
```
X-M2M-Origin: {originator}    (e.g., "Crpi-gw01")
X-M2M-RI: {uuid_12chars}      (unique per request)
X-M2M-RVI: 3
Content-Type: application/json; ty={resource_type}
```

### 4.3 forwarder.py - Data Forwarding Pipeline

**Class: DataForwarder**

```
DataForwarder
  |-- __init__(data_queue, onem2m_client)
  |       Initializes forwarder with retry buffer
  |
  |-- _forward_one(reading) -> bool
  |       Splits reading by SENSOR_CONTAINER_MAP
  |       For each sensor key in reading:
  |         Build per-sensor CIN with metadata wrapper
  |         HTTP POST to CSE
  |
  |-- _flush_retry_buffer()
  |       Re-attempt buffered readings when CSE comes back
  |
  |-- _run()
  |       Main loop: flush retries, drain batch from queue, forward each
  |       Buffer failed readings (up to FORWARD_QUEUE_SIZE)
```

**SENSOR_CONTAINER_MAP — Per-Sensor Data Splitting:**

The gateway's key architectural feature is splitting each node's multi-sensor reading into individual CINs per sensor type. This enables sensor-centric (rather than node-centric) data organization on the CSE.

```python
SENSOR_CONTAINER_MAP = {
    # Field sensor readings
    "temperature": "temperature",
    "moisture":    "soil-moisture",
    "light":       "light",
    "npk":         "npk",
    # Borewell readings
    "water-level": "water-level",
    "motor":       "pump-motor",
    "flow":        "water-flow",
    "tank":        "tank-level",
    # Drone readings
    "gps":         "drone-gps",
    "battery":     "drone-battery",
    "spray":       "drone-spray",
    "mission":     "drone-mission",
    # Camera readings
    "camera":      "camera-status",
    "motion":      "motion-detection",
    "power":       "camera-power",
    "network":     "camera-network",
}
```

**Example — one field sensor reading becomes 4 CINs:**
```
Input (from node):
  {temperature: {value: 28.5}, moisture: {value: 42.3}, light: {value: 5200}, npk: {...}}

Output (to CSE):
  POST /id-in/CSmartAgri/temperature/data
    con: {sensor: "temperature", data: {value: 28.5, unit: "°C"},
          node_id: "field-sensor-01", gateway: "gw01", ts: "..."}

  POST /id-in/CSmartAgri/soil-moisture/data
    con: {sensor: "soil-moisture", data: {value: 42.3, unit: "%"},
          node_id: "field-sensor-01", gateway: "gw01", ts: "..."}

  POST /id-in/CSmartAgri/light/data
    con: {sensor: "light", data: {value: 5200, unit: "lux"}, ...}

  POST /id-in/CSmartAgri/npk/data
    con: {sensor: "npk", data: {nitrogen: 45, phosphorus: 30, potassium: 60}, ...}
```

**Retry mechanism:**
- Failed HTTP POSTs are added to a retry buffer
- Each loop iteration attempts to flush the buffer first
- Buffer capped at `FORWARD_QUEUE_SIZE` (default 500), oldest dropped when full
- CSE outage does not cause data loss for buffered readings

### 4.4 packet_parser.py - Payload Decoder

Supports two payload formats:

**Format 1: JSON** (preferred for HaLow, nodes with more resources)
```json
{"temperature_c": 25.3, "humidity_pct": 65.0, "battery_v": 3.7}
```
Decoded directly via `json.loads()`.

**Format 2: Compact Binary TLV** (for LoRa, bandwidth-constrained)
```
[1-byte type_code][N-byte value]
```

Type code registry:

| Code | Name | Value Format | Divisor |
|------|------|-------------|---------|
| 0x01 | temperature_c | int16 BE | /10 |
| 0x02 | humidity_pct | int16 BE | /10 |
| 0x03 | soil_moisture_pct | int16 BE | /10 |
| 0x04 | water_level_m | int16 BE | /10 |
| 0x05 | battery_v | int16 BE | /100 |
| 0x06 | pressure_hpa | uint16 BE | raw |
| 0x07 | light_lux | uint16 BE | raw |
| 0x08 | co2_ppm | uint16 BE | raw |
| 0x09 | lat | float32 BE | raw |
| 0x0A | lng | float32 BE | raw |
| 0x0B | speed_kmh | int16 BE | /10 |
| 0x0C | fuel_level_pct | int16 BE | /10 |
| 0x0D | rpm | uint16 BE | raw |
| 0x0E | pump_on | uint8 | boolean |
| 0x0F | flow_lpm | int16 BE | /10 |

Unknown type codes are stored as `"type_0xNN": raw_uint16`. The format is extensible without gateway code changes for raw values.

**Parser output:** A flat dict with all sensor values plus metadata:
```python
{
    "temperature_c": 25.3,
    "humidity_pct": 65.0,
    "node_id": "node-001A",
    "radio": "lora",
    "rssi": -72.5,
    "snr": 7.9,
    "ts": "2026-02-16T10:30:00.123456+00:00"
}
```

---

## 5. Radio Interfaces

### 5.1 Abstract Interface

All radio technologies implement the `RadioReceiver` ABC:

```python
class RadioReceiver(ABC):
    def setup(self) -> bool      # Init hardware, return success
    def start(self)              # Begin receiving in background thread
    def stop(self)               # Stop and release hardware
    def _enqueue(packet)         # Put RadioPacket onto shared queue
```

**RadioPacket dataclass:**

| Field | Type | Description |
|-------|------|-------------|
| `node_id` | str | Unique node identifier (e.g., "node-001A") |
| `payload` | bytes | Raw sensor data (JSON or binary TLV) |
| `radio` | str | Radio type: "lora", "halow" |
| `rssi` | float | Received signal strength (dBm) |
| `snr` | float | Signal-to-noise ratio (dB, LoRa only) |
| `frequency` | float | Receive frequency (MHz) |
| `timestamp` | datetime | UTC time of reception |

### 5.2 LoRa Receiver (SX1276/SX1278)

**Hardware interface:** SPI bus + 2 GPIO pins (reset, DIO0)

**Default wiring (BCM pin numbering):**

```
SX127x Module          Raspberry Pi
─────────────          ────────────
MOSI          ───►     GPIO 10  (SPI0 MOSI)
MISO          ◄───     GPIO 9   (SPI0 MISO)
SCK           ───►     GPIO 11  (SPI0 SCLK)
NSS (CS)      ───►     GPIO 8   (SPI0 CE0)
RESET         ◄───     GPIO 25
DIO0 (RxDone) ───►     GPIO 24
VCC           ◄───     3.3V
GND           ◄───►    GND
```

**Setup sequence:**
```
1. GPIO init: RESET as output, DIO0 as input
2. Hardware reset: RESET LOW 10ms, HIGH 50ms
3. Open SPI at 5 MHz
4. Verify chip: read REG_VERSION (expect 0x12 or 0x22)
5. Enter SLEEP mode
6. Set frequency registers (FRF = freq_hz / 61.035)
7. Configure modem: BW, CR, SF, CRC on
8. Set preamble length (8 symbols)
9. Set sync word (0x12 default)
10. Set DIO0 mapping to RxDone
11. Enter RX_CONTINUOUS mode
```

**Receive loop (DIO0 polling at 10ms intervals):**
```
1. Check DIO0 pin HIGH (RxDone interrupt)
2. Read IRQ flags register
3. Clear IRQ flags
4. If CRC error: drop packet
5. Read FIFO: current addr, byte count, payload bytes
6. Compute RSSI: -157 + raw_rssi (adjusted by SNR if negative)
7. Compute SNR: raw_snr / 4.0 (two's complement)
8. Extract node_id from first 4 bytes (uint32 BE)
9. Remaining bytes are sensor payload
10. Enqueue RadioPacket
11. Re-enter RX_CONTINUOUS mode
```

**Configurable parameters:**

| Parameter | Env Var | Default | Range |
|-----------|---------|---------|-------|
| Frequency | `LORA_FREQUENCY` | 868.0 MHz | 137-1020 MHz |
| Spreading Factor | `LORA_SF` | 7 | 7-12 |
| Bandwidth | `LORA_BW` | 125000 Hz | 7800-500000 |
| Coding Rate | `LORA_CR` | 5 (4/5) | 5-8 |
| Sync Word | `LORA_SYNC_WORD` | 0x12 | 0x00-0xFF |
| SPI Bus | `LORA_SPI_BUS` | 0 | 0-1 |
| SPI CS | `LORA_SPI_CS` | 0 (CE0) | 0-1 |
| Reset Pin | `LORA_RESET_PIN` | 25 | Any BCM GPIO |
| DIO0 Pin | `LORA_DIO0_PIN` | 24 | Any BCM GPIO |

### 5.3 Wi-Fi HaLow Receiver (IEEE 802.11ah)

**Interface:** Standard UDP socket. HaLow nodes connect to the gateway's HaLow AP and send UDP datagrams.

**Two accepted datagram formats:**

Format 1 - JSON:
```json
{
    "node_id": "halow-0012",
    "sensors": {"temperature": 25.3, "humidity": 65.0},
    "rssi": -55
}
```

Format 2 - Binary (same as LoRa):
```
[4-byte node_id uint32 BE][sensor payload bytes]
```

**Configurable parameters:**

| Parameter | Env Var | Default |
|-----------|---------|---------|
| Listen Host | `HALOW_LISTEN_HOST` | 0.0.0.0 |
| Listen Port | `HALOW_LISTEN_PORT` | 5683 (CoAP) |

### 5.4 HTTP Receiver (Development / Testing)

**Interface:** HTTP POST endpoint. The simulated sensor nodes (`nodes/` directory) send data via HTTP to the gateway instead of over radio.

**Auto-detection:** The HTTP receiver is **auto-enabled on Windows/Mac** (where LoRa SPI hardware is not available) and disabled on Raspberry Pi. This is controlled by `HTTP_RECEIVER_ENABLED` in `config.py` which checks `sys.platform`.

**Endpoint:**
```
POST /api/v1/node/{node_id}/data
Content-Type: application/json
X-Radio-Type: lora          (optional, default: "http")
X-RSSI: -72.5               (optional)
X-SNR: 7.9                  (optional)

Body: { sensor readings as JSON }
```

The HTTP receiver converts incoming POSTs into `RadioPacket` objects and enqueues them into the same radio queue as the real LoRa/HaLow receivers — the downstream pipeline (parser → forwarder → CSE) is identical regardless of the transport.

**Configurable parameters:**

| Parameter | Env Var | Default | Notes |
|-----------|---------|---------|-------|
| Enabled | `HTTP_RECEIVER_ENABLED` | Auto (true on Win/Mac, false on RPi) | Platform auto-detection |
| Host | `HTTP_RECEIVER_HOST` | 0.0.0.0 | Bind address |
| Port | `HTTP_RECEIVER_PORT` | 5680 | HTTP listen port |

---

## 6. Packet Formats & Parsing

### 6.1 LoRa Packet Structure

```
┌──────────────────────────────────────────────────┐
│              LoRa Radio Frame                     │
├────────────┬─────────────────────────────────────┤
│ Node ID    │ Sensor Payload                       │
│ (4 bytes)  │ (variable length)                    │
│ uint32 BE  │ JSON or Binary TLV                   │
└────────────┴─────────────────────────────────────┘
```

**Example - Binary TLV payload from a soil sensor node:**
```
Node ID: 0x00 0x00 0x00 0x1A  →  node-001A
Payload: 0x01 0x00 0xFD        →  temperature_c = 253/10 = 25.3
         0x02 0x02 0x8A        →  humidity_pct  = 650/10 = 65.0
         0x03 0x01 0x78        →  soil_moisture_pct = 376/10 = 37.6
Total: 4 + 9 = 13 bytes
```

**Example - JSON payload from a HaLow node:**
```json
{"temperature_c": 25.3, "humidity_pct": 65.0, "pressure_hpa": 1013}
```

### 6.2 Parse Priority

```
1. Try JSON decode (json.loads)
   ├── Success → sensor dict
   └── Fail (JSONDecodeError) → continue
2. Try Binary TLV decode
   ├── Success → sensor dict
   └── Fail → drop packet, log warning
3. Add metadata (node_id, radio, rssi, snr, ts)
4. Output to data queue
```

---

## 7. Data Forwarding Pipeline

### 7.1 Complete Data Flow

```
IoT Node                   Gateway                                CSE
────────                   ───────                                ───

[sensor HW] ──radio──►  [LoRa/HaLow Receiver]
                              │
                         RadioPacket {node_id, payload, radio, rssi, snr}
                              │
                         [Radio Queue] ─────► [PacketProcessor]
                                                    │
                                              parse JSON or TLV
                                              add metadata
                                                    │
                                              sensor dict {temp, humidity, node_id, ts, ...}
                                                    │
                                              [Data Queue] ──► [DataForwarder]
                                                                     │
                                                              ensure_container()
                                                              ┌──────┴──────┐
                                                         exists?         create
                                                         (cached)        POST ty=3
                                                              │              │
                                                              └──────┬───────┘
                                                                     │
                                                              push_cin()
                                                              POST ty=4  ──────►  CIN created
                                                                                  in resource
                                                                                  tree
```

### 7.2 Failure Handling

| Failure | Behaviour |
|---------|-----------|
| CSE unreachable at startup | Retry up to 30 times (5s apart), then exit |
| CSE unreachable during operation | Buffer readings in retry buffer (up to 500) |
| CSE comes back | Flush retry buffer (oldest first) |
| Retry buffer full | Drop oldest reading |
| Container doesn't exist | Auto-create via ensure_container() |
| AE doesn't exist | Fatal — AE registration happens at startup |
| Radio queue full | Drop incoming packet (non-blocking put) |
| Unparseable payload | Drop, increment dropped counter |

---

## 8. oneM2M Client

### 8.1 AE Registration Flow

```
Startup:
  1. GET /id-in/Crpi-gw01        ← Check if AE exists
     ├── RSC 2000 → Already registered, continue
     └── RSC 4004 → Not found, register:
         POST /id-in
         Body: {
           "ty": 2,
           "rn": "Crpi-gw01",
           "api": "N.com.makemytechnology.gateway",
           "rr": true,
           "lbl": ["gateway", "iot", "rpi"]
         }
         ├── RSC 2001 → Created, AE entity ID (aei) assigned
         └── RSC 4105 → Conflict (race condition), treat as success
```

### 8.2 Container Auto-Creation

When `push_cin("id-in/Crpi-gw01/node-0001/data", content)` is called:

```
1. Check _known_containers cache for "id-in/Crpi-gw01/node-0001/data"
   ├── Hit → Skip to step 3
   └── Miss → Walk path segments:
       a. POST /id-in/Crpi-gw01 → {"ty":3, "rn":"node-0001", "mni":200}
          ├── RSC 2001 → Created, cache path
          └── RSC 4105 → Exists, cache path
       b. POST /id-in/Crpi-gw01/node-0001 → {"ty":3, "rn":"data", "mni":200}
          ├── RSC 2001 → Created, cache path
          └── RSC 4105 → Exists, cache path
2. Cache full path
3. POST /id-in/Crpi-gw01/node-0001/data → {"ty":4, "con":{...}}
   → RSC 2001 → CIN created
```

The `_known_containers` set is an in-memory cache that prevents redundant container creation HTTP calls after the first successful one.

---

## 9. Deployment & Configuration

### 9.1 Configuration (config.py)

All settings are overridable via environment variables:

| Category | Setting | Env Var | Default |
|----------|---------|---------|---------|
| **Identity** | Gateway ID | `GATEWAY_ID` | `rpi-gw01` |
| **CSE** | Base URL | `CSE_BASE_URL` | `http://localhost:8000` |
| | CSE ID | `CSE_ID` | `id-in` |
| | AE Name | `AE_NAME` | `C{GATEWAY_ID}` |
| | AE API | `AE_API` | `N.com.makemytechnology.gateway` |
| | Originator | `ORIGINATOR` | `{AE_NAME}` |
| **LoRa** | Enabled | `LORA_ENABLED` | `true` |
| | SPI Bus | `LORA_SPI_BUS` | `0` |
| | SPI CS | `LORA_SPI_CS` | `0` |
| | Reset Pin | `LORA_RESET_PIN` | `25` |
| | DIO0 Pin | `LORA_DIO0_PIN` | `24` |
| | Frequency | `LORA_FREQUENCY` | `868.0` MHz |
| | Spreading Factor | `LORA_SF` | `7` |
| | Bandwidth | `LORA_BW` | `125000` Hz |
| | Coding Rate | `LORA_CR` | `5` |
| | Sync Word | `LORA_SYNC_WORD` | `0x12` |
| **HaLow** | Enabled | `HALOW_ENABLED` | `false` |
| | Listen Host | `HALOW_LISTEN_HOST` | `0.0.0.0` |
| | Listen Port | `HALOW_LISTEN_PORT` | `5683` |
| **Forwarder** | Queue Size | `FORWARD_QUEUE_SIZE` | `500` |
| | Retry Interval | `FORWARD_RETRY_INTERVAL` | `5.0` s |
| | Batch Size | `FORWARD_BATCH_SIZE` | `10` |
| | HTTP Timeout | `HTTP_TIMEOUT` | `10.0` s |
| **Logging** | Level | `LOG_LEVEL` | `INFO` |

### 9.2 Dependencies

```
requests>=2.31                         # HTTP client
spidev>=3.6; sys_platform == "linux"   # LoRa SPI (RPi only)
RPi.GPIO>=0.7; sys_platform == "linux" # GPIO (RPi only)
```

### 9.3 Raspberry Pi Setup

```bash
# 1. Clone and enter gateway directory
cd /home/pi
git clone <repo> mmt-gateway
cd mmt-gateway

# 2. Run setup (enables SPI, creates venv, installs deps, installs systemd service)
chmod +x setup.sh
./setup.sh

# 3. Test (simulate mode, no hardware needed)
source .venv/bin/activate
python run_gateway.py --simulate --cse-url http://<cse-host>:8000

# 4. Production
CSE_BASE_URL=https://m2m.makemytechnology.com python run_gateway.py
```

### 9.4 Systemd Service

The `mmt-gateway.service` unit file enables auto-start on boot:

```bash
sudo systemctl enable mmt-gateway    # Auto-start on boot
sudo systemctl start mmt-gateway     # Start now
sudo systemctl status mmt-gateway    # Check status
journalctl -u mmt-gateway -f         # Tail logs
```

Service configuration (in the unit file):
- Restarts automatically on failure (10s delay)
- Runs as `pi` user with `spi`, `gpio`, `dialout` groups
- Environment variables set in the `[Service]` section
- Logs to journald

### 9.5 Multiple Gateway Deployment

```bash
# Gateway 1 (farm north, LoRa only)
GATEWAY_ID=rpi-gw01 LORA_ENABLED=true HALOW_ENABLED=false \
  CSE_BASE_URL=https://m2m.makemytechnology.com python run_gateway.py

# Gateway 2 (farm south, HaLow only)
GATEWAY_ID=rpi-gw02 LORA_ENABLED=false HALOW_ENABLED=true \
  CSE_BASE_URL=https://m2m.makemytechnology.com python run_gateway.py

# Gateway 3 (warehouse, both radios)
GATEWAY_ID=rpi-gw03 LORA_ENABLED=true HALOW_ENABLED=true \
  CSE_BASE_URL=https://m2m.makemytechnology.com python run_gateway.py
```

---

## 10. Testing & Simulation

### 10.1 Built-in Radio Simulator

The `--simulate` flag generates fake packets from 5 virtual nodes without requiring any radio hardware:

| Node ID | Radio | Sensors |
|---------|-------|---------|
| node-0001 | lora | temperature_c, humidity_pct, soil_moisture_pct |
| node-0002 | lora | temperature_c, humidity_pct, battery_v |
| node-0003 | lora | water_level_m, pump_on, flow_lpm |
| halow-0010 | halow | temperature_c, pressure_hpa, light_lux |
| halow-0011 | halow | co2_ppm, humidity_pct, battery_v |

```bash
# Default 5s interval
python run_gateway.py --simulate

# Faster for stress testing
python run_gateway.py --simulate --sim-interval 1

# With custom CSE
python run_gateway.py --simulate --cse-url http://192.168.1.100:8000
```

### 10.2 Verified End-to-End Test Results

Tested on Windows (simulate mode) with local CSE:

```
12:38:51 [gateway       ] INFO  Gateway ID  : rpi-gw01
12:38:51 [gateway       ] INFO  CSE URL     : http://localhost:8000
12:38:53 [onem2m-client ] INFO  CSE reachable: id-in (ty=5)
12:38:53 [onem2m-client ] INFO  AE registered: Crpi-gw01 (aei=CAE_Crpi-gw01)
12:38:53 [gateway       ] INFO  Radio simulator started (5 nodes, 3.0s interval)
```

CSE resource tree after simulation:
```
GET /id-in/Crpi-gw01 →
  ch: [node-0001, node-0002, node-0003, halow-0010, halow-0011]

GET /id-in/Crpi-gw01/node-0001/data/cin_148dd89d →
  con: {temperature_c: 18.1, humidity_pct: 23.7, soil_moisture_pct: 37.6,
        node_id: "node-0001", radio: "lora", rssi: -72.2, snr: 7.9, ts: "..."}
```

---

## 11. File Inventory

| File | Purpose |
|------|---------|
| `config.py` | All gateway settings, env-var overridable |
| `run_gateway.py` | Main entry point, orchestrator, simulator, signal handling, Ctrl+C termination |
| `onem2m_client.py` | oneM2M HTTP client (AE registration, container creation, CIN push) |
| `forwarder.py` | Queue-draining data forwarder with SENSOR_CONTAINER_MAP per-sensor splitting and retry buffer |
| `packet_parser.py` | JSON and binary TLV payload decoder |
| `radios/__init__.py` | Package exports |
| `radios/base.py` | Abstract RadioReceiver ABC, RadioPacket dataclass |
| `radios/lora_receiver.py` | SX1276/SX1278 SPI register-level driver |
| `radios/halow_receiver.py` | UDP socket receiver for Wi-Fi HaLow nodes |
| `radios/http_receiver.py` | HTTP POST receiver (port 9100) for simulated nodes on Windows/Linux |
| `start-gateway.bat` | Windows batch launcher: activates venv, runs `run_gateway.py --simulate` |
| `requirements.txt` | Python dependencies (platform-conditional) |
| `setup.sh` | Raspberry Pi one-time setup (SPI, venv, deps, systemd) |
| `mmt-gateway.service` | systemd unit file for auto-start |
| `DESIGN_DOCUMENT.md` | This design document |
| `.gitignore` | Excludes .venv, __pycache__, logs |
