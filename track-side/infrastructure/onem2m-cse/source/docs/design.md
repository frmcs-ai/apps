# System Design Document

**Project**: MMT-oneM2M IoT Gateway Platform
**Version**: 3.1
**Date**: 2026-02-20
**Status**: Implementation Complete

---

## 1. Overview

The MMT-oneM2M platform is a **oneM2M-compliant Common Services Entity (CSE)** that provides standardized IoT middleware. It ingests telemetry from distributed sensor nodes via Raspberry Pi gateways, stores it in a hierarchical resource tree backed by PostgreSQL, and exposes it through a standards-based HTTP API with real-time WebSocket notifications.

### Goals

- Standardize IoT data ingestion across heterogeneous sensor deployments
- Provide oneM2M-compliant resource management (TS-0001, TS-0009)
- Support multi-gateway, multi-tenant production deployments
- Enable real-time monitoring through a web dashboard
- Allow dynamic application onboarding without CSE reconfiguration

### Non-Goals

- Full oneM2M certification (partial compliance is sufficient)
- MQTT protocol binding (HTTP-only architecture)
- Edge computing or local analytics on gateways

---

## 2. Architecture

### 2.1 High-Level View

```
  FIELD (Raspberry Pi Gateways)                   SERVER
  ┌────────────────────────────────┐    ┌──────────────────────────────┐
  │                                │    │                              │
  │  IoT Nodes ──radio──► RPi GW  │    │  FastAPI (HTTP Binding)      │
  │  IoT Nodes ──radio──► RPi GW  │───►│  oneM2M Resource Tree        │
  │  IoT Nodes ──radio──► RPi GW  │HTTP│  PostgreSQL                  │
  │                                │POST│  WebSocket Manager           │
  └────────────────────────────────┘    │  Web Dashboard               │
                                        └──────────────────────────────┘

  Data Flow:
  Sensor ──radio──► Gateway ──HTTP POST──► CSE ──WebSocket──► Dashboard
```

The system follows a **central CSE model**: a single server manages the shared resource tree while multiple field-deployed Raspberry Pi gateways forward sensor data via HTTP.

### 2.2 Component Overview

| Component | Location | Responsibility |
|-----------|----------|----------------|
| oneM2M Engine | `onem2m/` | Resource CRUD, hierarchy validation, container retention, notifications |
| Database Layer | `onem2m/db.py` | PostgreSQL connection pooling, atomic transactions, JSONB storage |
| HTTP Binding | `httpbinding/` | FastAPI routes, X-M2M header parsing, TS-0009 compliance |
| Authentication | `auth/` | JWT tokens, API keys, multi-tenant middleware, RBAC |
| AE Bootstrap | `ae/` | CSEBase auto-creation, dynamic AE registration |
| WebSocket Manager | `httpbinding/websocket_handler.py` | Real-time subscription dispatch, persistent tracking |
| Web Dashboard | `ui/` | Sensor cards, charts, satellite maps, resource browser |
| RPi Gateway | `rpi-gateway/` | Radio reception (LoRa/HaLow), packet parsing, HTTP forwarding |
| Sensor Nodes | `nodes/` | Simulated IoT devices for development and demos |
| Scripts | `scripts/` | Database initialization, admin setup, app registration |

---

## 3. oneM2M Resource Model

### 3.1 Resource Tree

The CSE organizes all data in a hierarchical tree rooted at the CSEBase:

```
/id-in (CSEBase, ty=5)
├── Crpi-gw01 (AE, ty=2)           -- Gateway 1
│   ├── node-0001/
│   │   └── data/ (Container, ty=3)
│   │       ├── cin_abc1 (CIN, ty=4)
│   │       └── cin_abc2
│   └── node-0002/
│       └── data/
├── Crpi-gw02 (AE, ty=2)           -- Gateway 2
│   └── halow-0010/
│       └── data/
└── CAgri (AE, ty=2)               -- Application
    └── farm1/
        ├── temperature/data/
        ├── soil-moisture/data/
        └── light/data/
```

### 3.2 Supported Resource Types

| Type ID | Name | Description | Operations |
|---------|------|-------------|------------|
| 5 | CSEBase | Root node, auto-created on startup | Retrieve |
| 2 | AE | Application Entity -- gateways and apps register as AEs | Full CRUD |
| 3 | Container | Data bucket with retention policy (mni, mbs) | Full CRUD |
| 4 | ContentInstance | Immutable sensor data point | Create, Retrieve, Delete |
| 23 | Subscription | Event notification registration | Full CRUD |
| 1 | ACP | Access Control Policy | Schema defined |
| 9 | Group | Resource grouping | Schema defined |

### 3.3 Hierarchy Rules

Parent-child relationships are enforced:

- **CSEBase** can contain: AE, Container, Group, ACP
- **AE** can contain: Container, Group, Subscription
- **Container** can contain: Container (nested), ContentInstance, Subscription

### 3.4 Container Retention

Each container has a `mni` (max number of instances) attribute (default: 200). When a new ContentInstance is created and `cni > mni`, the oldest CIN is automatically deleted within the same atomic transaction. This implements FIFO queue behavior per container.

---

## 4. Database Design

### 4.1 PostgreSQL Schema

**`resources` table** -- stores all oneM2M resources:

| Column | Type | Purpose |
|--------|------|---------|
| `ri` | VARCHAR PK | Resource identifier (unique) |
| `ty` | INTEGER | Resource type |
| `pi` | VARCHAR FK | Parent resource identifier |
| `path` | VARCHAR UNIQUE | Hierarchical path (e.g., `/id-in/CAgri/temp/data`) |
| `attrs` | JSONB | All resource attributes (flexible schema) |
| `ct` | TIMESTAMP | Creation time |
| `lt` | TIMESTAMP | Last modified time |
| `tenant_id` | VARCHAR | Tenant isolation |

**`subscriptions`** -- subscription metadata and event filters

**`tenants`** -- multi-tenant organizations

**`users`** -- authentication users with bcrypt password hashes

**`api_keys`** -- long-lived gateway authentication tokens (mmt_* prefix)

**`ws_subscriptions`** -- WebSocket persistent subscription mappings

### 4.2 Connection Pooling

Uses `psycopg2.pool.ThreadedConnectionPool` (min=2, max=10 by default). All multi-statement operations (CIN create + container counter update + oldest CIN deletion) run inside `db.transaction()` for atomicity.

---

## 5. HTTP Protocol Binding (TS-0009)

### 5.1 Request Format

oneM2M operations map to HTTP methods:

| Operation | HTTP Method | Example |
|-----------|-------------|---------|
| CREATE | POST | `POST /id-in/MyApp` with `ty=3` in Content-Type header |
| RETRIEVE | GET | `GET /id-in/MyApp/temperature/la` (latest) |
| UPDATE | PUT | `PUT /id-in/MyApp/temperature` |
| DELETE | DELETE | `DELETE /id-in/MyApp/old-container` |
| DISCOVER | GET | `GET /id-in?fu=1&ty=3&lim=50` |

### 5.2 X-M2M Headers

| Header | Direction | Purpose |
|--------|-----------|---------|
| `X-M2M-Origin` | Request | Originator identity |
| `X-M2M-RI` | Both | Request identifier for tracking |
| `X-M2M-RSC` | Response | oneM2M response status code |
| `X-M2M-RVI` | Request | Release version indicator |

### 5.3 Response Codes

| RSC | HTTP | Meaning |
|-----|------|---------|
| 2000 | 200 | OK |
| 2001 | 201 | Created |
| 2002 | 200 | Deleted |
| 2004 | 200 | Updated |
| 4000 | 400 | Bad Request |
| 4004 | 404 | Not Found |
| 4101 | 403 | Access Denied |
| 4105 | 409 | Conflict (duplicate) |
| 5000 | 500 | Internal Server Error |

---

## 6. Authentication & Multi-Tenancy

### 6.1 Authentication Flow

```
Request ──► Auth Middleware ──► Extract Authorization header
                                    │
                        ┌───────────┴───────────┐
                        │                       │
                   Bearer <JWT>           mmt_<API key>
                        │                       │
                   Validate JWT          Lookup api_keys table
                        │                       │
                        └───────────┬───────────┘
                                    │
                              AuthContext
                           (tenant_id, role)
                                    │
                              Route Handler
```

### 6.2 Authentication Methods

| Method | Format | Use Case | Expiry |
|--------|--------|----------|--------|
| JWT Token | `Bearer eyJ...` | Dashboard users, API clients | 24 hours (configurable) |
| API Key | `mmt_<random>` | Raspberry Pi gateways | Long-lived |

### 6.3 Roles

| Role | Access |
|------|--------|
| `admin` | Full system access across all tenants |
| `user` | Scoped to their tenant's resources |
| `gateway` | API key-based, scoped to tenant |
| `anonymous` | No access to protected resources |

### 6.4 Tenant Isolation

All resources are tagged with `tenant_id`. Queries are automatically scoped so tenants cannot see or modify each other's data.

---

## 7. Real-Time Notifications

### 7.1 WebSocket Protocol

**Endpoint**: `ws://<host>:<port>/ws?token=<jwt_token>`

**Subscribe**:
```json
{
  "action": "subscribe",
  "target": "/id-in/CAgri/temperature/data",
  "events": [1, 3, 4]
}
```

Event types: 1 = Create, 3 = Update, 4 = Delete

**Notification dispatch**:
```json
{
  "type": "notification",
  "uri": "/id-in/CAgri/temperature/data",
  "nev": {
    "m2m:cin": {
      "ri": "cin_abc123",
      "con": {"sensor": "temperature", "value": 28.5}
    }
  }
}
```

### 7.2 Persistence

Subscriptions are stored in PostgreSQL (`ws_subscriptions` table) and survive client reconnections. When a client reconnects, their subscriptions are automatically restored.

---

## 8. Raspberry Pi Gateway

The gateway (in `rpi-gateway/`) runs on field-deployed Raspberry Pi hardware and bridges radio-connected IoT nodes to the CSE.

### 8.1 Radio Support

| Radio | Technology | Interface | Range |
|-------|-----------|-----------|-------|
| LoRa SX1276 | 868/915 MHz | SPI (GPIO) | 2-15 km |
| Wi-Fi HaLow | 802.11ah | UDP socket | 1 km+ |
| HTTP | TCP/IP | HTTP server | Dev/test only |

Auto-detection: the gateway detects Raspberry Pi hardware (GPIO/SPI available) and enables LoRa automatically. On non-RPi systems (Windows/Mac), it falls back to the HTTP receiver for development.

### 8.2 Per-Sensor Data Splitting

Each IoT node may have multiple sensors. The gateway splits multi-sensor readings into individual ContentInstance POSTs using `SENSOR_CONTAINER_MAP`:

```
Node reading: {temperature: 28.5, moisture: 42, light: 5200, npk: {...}}
                         │
         ┌───────────────┼───────────────┬──────────────┐
         ▼               ▼               ▼              ▼
POST .../temperature   POST .../soil-moisture   POST .../light   POST .../npk
```

17 sensor types across 4 node types are mapped.

### 8.3 Retry Logic

HTTP POSTs to the CSE include exponential backoff retry. Failed deliveries are logged but not queued (gateways prioritize live data over guaranteed delivery).

---

## 9. Web Dashboard

### 9.1 Features

| Feature | Technology | Description |
|---------|-----------|-------------|
| Sensor Cards | CSS Grid | Responsive grid of cards showing latest sensor values |
| Time Series | Chart.js v4 | Mini sparkline charts per sensor |
| Field View | Leaflet.js v1.9 | Satellite map with sensor positions and drone tracking |
| Resource Browser | Vanilla JS | Full hierarchy tree visualization |
| Real-time Updates | WebSocket | Live data push to all dashboard components |
| Data Export | Vanilla JS | CSV export of sensor readings |
| Authentication | JWT | Login form with tenant selection |

### 9.2 Theme

Dark GitHub-inspired theme: `#0d1117` background, `#58a6ff` links, `#3fb950` active indicators. Responsive layout using CSS Grid `auto-fit`.

---

## 10. Data Flow: End-to-End Telemetry

```
1. IoT sensor node transmits multi-sensor packet via LoRa/HaLow
   Example: {temperature: 28.5, moisture: 42, light: 5200, npk: {N:45, P:30, K:60}}

2. RPi Gateway receives via radio module
3. PacketParser deserializes JSON/binary payload
4. DataForwarder splits by SENSOR_CONTAINER_MAP

5. For each sensor type, HTTP POST to CSE:
   POST /id-in/CSmartAgri/temperature/data
   Body: {"ty": 4, "con": {"sensor": "temperature", "value": 28.5, ...}}

6. ResourceTree (inside db.transaction()):
   a. Validate parent container (auto-create if missing)
   b. INSERT ContentInstance
   c. UPDATE container counters (cni++, cbs+=size)
   d. If cni > mni: DELETE oldest CIN
   e. Dispatch notification callback

7. WebSocketManager sends notification to subscribers
8. Dashboard updates sensor card + sparkline chart
```

---

## 11. Simulated Sensor Nodes

Four node types are provided for development and demo purposes:

| Node | Sensors | Use Case |
|------|---------|----------|
| `lora-field-sensor` | Temperature (DHT22), soil moisture, ambient light (BH1750), NPK nutrients | Agriculture field monitoring |
| `lora-borewell` | Water depth, pH, electrical conductivity, TDS | Borewell monitoring |
| `lora-drone` | GPS position, altitude, battery, heading | Aerial survey |
| `halow-camera` | Image metadata, thermal readings | Camera + thermal imaging |

Launch all simulators: `cd nodes && python run_all_nodes.py`

Each node runs in its own thread and POSTs readings to the gateway at configurable intervals.

---

## 12. Deployment

### 12.1 CSE Server

```bash
# Setup
./setup.sh                    # Create venv, install deps
python scripts/init_db.py     # Initialize PostgreSQL schema
python scripts/create_admin.py # Create admin user

# Run
python run.py                 # Starts on http://0.0.0.0:8000
```

### 12.2 Raspberry Pi Gateway

```bash
# On each Raspberry Pi
cd rpi-gateway/
pip install -r requirements.txt
python run_gateway.py
```

The gateway auto-detects hardware and enables appropriate radio receivers. For production, deploy as a systemd service.

### 12.3 Environment Variables

See [`config.py`](../config.py) for all configuration options. Key variables:

- `CSE_ID`, `CSE_NAME` -- CSE identity
- `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD` -- PostgreSQL connection
- `HTTP_HOST`, `HTTP_PORT` -- Server binding
- `JWT_SECRET` -- Token signing (must change in production)

---

## 13. Security Considerations

- **JWT_SECRET** must be changed from the default in production
- **API keys** use the `mmt_` prefix for easy identification and rotation
- **bcrypt** password hashing with automatic salting
- **Tenant isolation** enforced at the query level -- all resource operations are scoped
- **CORS** and request validation handled by FastAPI middleware
- **WebSocket authentication** requires a valid JWT token as query parameter

---

## 14. Standards Reference

| Specification | Coverage |
|--------------|----------|
| TS-0001 (Functional Architecture) | CSEBase, AE, Container, CIN, Subscription, Group |
| TS-0004 (Service Layer Core Protocol) | CRUD operations, response codes, resource addressing |
| TS-0009 (HTTP Protocol Binding) | X-M2M headers, content-type with ty, status code mapping |

---

## 15. Future Considerations

- CoAP protocol binding for constrained devices
- Edge analytics on Raspberry Pi gateways
- Time-series database integration for high-frequency data
- Resource access control policy (ACP) enforcement
- Fleet management for gateway provisioning and OTA updates
