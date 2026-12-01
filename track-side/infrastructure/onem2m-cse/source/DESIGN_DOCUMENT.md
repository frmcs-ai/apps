# oneM2M Common Services Entity (CSE) - Design Document

**Project**: MakeMyTechnology (MMT) IoT Gateway - oneM2M Middleware
**Version**: 3.1
**Date**: 2026-02-20
**Status**: Implementation Complete

---

## Table of Contents

1. [Executive Summary](#1-executive-summary)
2. [Problem Statement](#2-problem-statement)
3. [System Architecture](#3-system-architecture)
4. [Standards Compliance](#4-standards-compliance)
5. [Module Design](#5-module-design)
6. [Data Model](#6-data-model)
7. [Protocol Bindings](#7-protocol-bindings)
8. [Application Entities](#8-application-entities)
9. [Web Dashboard](#9-web-dashboard)
10. [Deployment & Configuration](#10-deployment--configuration)
11. [Testing Strategy](#11-testing-strategy)
12. [Security Considerations](#12-security-considerations)
13. [Future Roadmap](#13-future-roadmap)

---

## 1. Executive Summary

This project implements a **oneM2M-compliant Common Services Entity (CSE)** that serves as middleware for the MakeMyTechnology (MMT) IoT Gateway platform. It bridges IoT sensor devices to a standards-compliant resource tree via HTTP, enabling interoperability across IoT ecosystems.

**Version 3.0** introduces four major architectural components:

1. **PostgreSQL database** for production-grade persistence, JSONB-native attributes, and connection pooling
2. **Multi-gateway support** via a central CSE architecture where multiple physical gateways share a single CSE and database
3. **Dynamic Application Entity (AE) registration** allowing applications to self-register at runtime via the HTTP API instead of requiring hardcoded definitions
4. **Raspberry Pi IoT Gateway** (`rpi-gateway/`) — a field-deployed data forwarder that receives sensor data from IoT nodes over LoRa/Wi-Fi HaLow radio and pushes it to the CSE via HTTP (see `rpi-gateway/DESIGN_DOCUMENT.md`)

**Key capabilities:**
- Full oneM2M resource tree with hierarchical CRUD operations
- HTTP binding per TS-0009 with standard X-M2M headers
- Raspberry Pi gateway with LoRa (SX1276 SPI), Wi-Fi HaLow (UDP), and HTTP radio receivers
- Per-sensor data splitting via SENSOR_CONTAINER_MAP (17 sensor types across 4 node types)
- Dynamic AE registration via HTTP API (no hardcoded applications)
- Multi-tenant authentication with API key + JWT middleware
- Real-time WebSocket notifications with persistent subscription tracking
- Resource discovery with FilterCriteria support
- Container-level data retention policies (mni enforcement)
- Atomic multi-statement transactions via connection pool
- Single-page web dashboard with sensor card grid, Chart.js time-series sparklines, Leaflet satellite map (Field View with drone tracking, pipe flow animation), and resource tree browser
- Simulated IoT sensor nodes (field sensor, borewell, drone, camera) for development and demos

**Technology stack:** Python 3, FastAPI, Pydantic v2, psycopg2 (PostgreSQL), Leaflet.js, Chart.js, spidev/RPi.GPIO (gateway)

---

## 2. Problem Statement

### 2.1 Context

IoT deployments using wireless technologies (LoRa, Wi-Fi HaLow, Zigbee, etc.) produce continuous sensor telemetry (soil moisture, GPS coordinates, fuel levels, engine diagnostics) from nodes with one or more sensors that must be collected, stored, and served to applications. Without a standardized middleware layer, each application must implement its own data ingestion, storage, and notification logic - leading to fragmented, non-interoperable systems.

Production deployments require multi-gateway architectures where a fleet of physical gateways feed data into a shared infrastructure, and new applications can be onboarded without modifying the CSE configuration.

### 2.2 Requirements

| ID | Requirement | Priority |
|----|-------------|----------|
| R1 | Ingest telemetry from IoT sensor nodes across multiple gateways via HTTP | Must |
| R2 | Store data in a oneM2M-compliant resource tree | Must |
| R3 | Expose HTTP REST API per oneM2M TS-0009 | Must |
| R4 | Support real-time notifications to subscribers | Must |
| R5 | Enforce data retention (max instances per container) | Must |
| R6 | Provide resource discovery with filtering | Must |
| R7 | Serve a web dashboard for monitoring | Should |
| R8 | Support multiple application domains (agriculture, transportation, etc.) | Must |
| R9 | Support multiple physical gateways feeding into a central CSE | Must |
| R10 | Allow dynamic AE registration at runtime (no hardcoded apps) | Must |
| R11 | Use production-grade database with connection pooling | Must |

### 2.3 Constraints

- Must use PostgreSQL (open-source, production-grade database server)
- Must support central CSE architecture with multiple gateway nodes
- Must start with zero manual configuration (auto-bootstrap of CSEBase)
- Applications self-register via HTTP API (dynamic AE registration mode by default)

---

## 3. System Architecture

### 3.1 High-Level Architecture

```
                     FIELD (Raspberry Pi Gateways)                  CLOUD / SERVER
  ┌──────────────────────────────────────────────┐    ┌──────────────────────────────────┐
  │                                              │    │                                  │
  │  ┌──────────┐  LoRa    ┌─────────────────┐  │    │                                  │
  │  │ IoT Node │ · · · ►  │ RPi Gateway     │  │    │  ┌────────────────────────────┐  │
  │  │ (sensors)│          │ rpi-gw01        │  │HTTP │  │  oneM2M CSE               │  │
  │  └──────────┘          │                 │  │POST │  │  (FastAPI + PostgreSQL)    │  │
  │  ┌──────────┐  LoRa    │ ┌────────────┐ │──┼────►│  │                            │  │
  │  │ IoT Node │ · · · ►  │ │LoRa SX1276│ │  │     │  │  /id-in (CSEBase)          │  │
  │  │ (sensors)│          │ │HaLow UDP   │ │  │     │  │   ├── Crpi-gw01 (AE)      │  │
  │  └──────────┘          │ └─────┬──────┘ │  │     │  │   │   ├── node-0001/data  │  │
  │  ┌──────────┐  HaLow   │ ┌────▼───────┐│  │     │  │   │   ├── node-0002/data  │  │
  │  │ IoT Node │ )))))►   │ │Parser →    ││  │     │  │   │   └── halow-0010/data │  │
  │  │ (sensors)│  (UDP)   │ │Forwarder   ││  │     │  │   ├── Crpi-gw02 (AE)      │  │
  │  └──────────┘          │ │→ HTTP POST ││──┼────►│  │   │   └── node-0010/data  │  │
  │                        │ └────────────┘│  │     │  │   └── CAgri (AE)           │  │
  │                        └─────────────── ┘  │     │  │       └── farm1/soil_1/.. │  │
  │                                              │     │  └─────────────┬──────────────┘  │
  │  ┌──────────┐  LoRa    ┌─────────────────┐  │HTTP │               │                 │
  │  │ IoT Node │ · · · ►  │ RPi Gateway     │──┼────►│  ┌────────────▼───────────────┐ │
  │  │ (sensors)│          │ rpi-gw02        │  │     │  │ Web Dashboard              │ │
  │  └──────────┘          └─────────────────┘  │     │  │ Real-time sensor display   │ │
  │                                              │     │  └────────────────────────────┘ │
  └──────────────────────────────────────────────┘    └──────────────────────────────────┘

  Data Flow:
  IoT Node ──radio──► RPi Gateway ──HTTP POST──► CSE ──WebSocket──► Dashboard
                       (rpi-gateway/)              (mmt-iot/)       (ui/)
```

**Data path to the CSE:**

| Path | Source | Transport | Use Case |
|------|--------|-----------|----------|
| **RPi Gateway → HTTP** | `rpi-gateway/` on Raspberry Pi | HTTP POST (oneM2M CINs) | Production: field-deployed gateways with LoRa/HaLow radios |

### 3.2 Central CSE Architecture

The system uses a **central CSE model** where a single CSE instance manages the shared resource tree. Raspberry Pi gateways in the field forward data via HTTP:

```
  IoT Nodes     IoT Nodes     IoT Nodes
  (LoRa/HaLow)  (LoRa/HaLow)  (LoRa/HaLow)
       |              |              |
  ┌────▼────┐   ┌────▼────┐   ┌────▼────┐
  │  RPi GW │   │  RPi GW │   │  RPi GW │
  │ rpi-gw01│   │ rpi-gw02│   │ rpi-gw03│      (rpi-gateway/ codebase)
  └────┬────┘   └────┬────┘   └────┬────┘
       │  HTTP POST   │  HTTP POST  │  HTTP POST
       │              │              │
       └──────┬───────┴──────┬───────┘
              │              │
              ▼              ▼
  ┌───────────────────────────────────────┐
  │         Central CSE (this system)     │
  │                                       │
  │  ┌──────────────────────────┐        │
  │  │  HTTP API (FastAPI)      │        │      (mmt-iot/ codebase)
  │  └───────────┬──────────────┘        │
  │              ▼                        │
  │  ┌──────────────────────────┐        │
  │  │  oneM2M Resource Tree    │        │
  │  │  PostgreSQL (JSONB)      │        │
  │  └──────────────────────────┘        │
  └───────────────────────────────────────┘

  CSE Resource Tree:
  /id-in
    ├── Crpi-gw01 (AE)       ← Gateway 1 nodes
    │   ├── node-0001/data
    │   └── node-0002/data
    ├── Crpi-gw02 (AE)       ← Gateway 2 nodes
    │   └── halow-0010/data
    └── CAgri (AE)            ← App-registered AE
        └── farm1/soil_1/data
```

Each RPi gateway registers as an AE (`C{gateway_id}`) and pushes sensor data as oneM2M ContentInstances via HTTP POST. The gateway code lives in the `rpi-gateway/` directory (see `rpi-gateway/DESIGN_DOCUMENT.md` for full details).

### 3.3 Component Responsibilities

| Component | Responsibility |
|-----------|---------------|
| **onem2m/resource_tree** | Core CRUD engine, hierarchy validation, container management, notification dispatch, atomic transactions |
| **onem2m/db** | PostgreSQL persistence with `ThreadedConnectionPool`, `transaction()` context manager, JSONB support |
| **onem2m/models** | Pydantic data models for each oneM2M resource type |
| **onem2m/discovery** | FilterCriteria-based resource search |
| **onem2m/constants** | Resource types, response codes, hierarchy rules |
| **httpbinding/** | FastAPI HTTP binding per TS-0009 |
| **ae/** | Conditional application entity bootstrap (example AEs or dynamic mode) |
| **auth/** | Multi-tenant authentication (API key + JWT middleware, login, admin scripts) |
| **simulators/** | Parameterized CRUD test suite |
| **ui/** | Single-page dashboard with sensor cards, Chart.js sparklines, Field View satellite map, and resource tree |
| **scripts/** | Database initialization (`init_db.py`), admin creation (`create_admin.py`), app registration (`create_app.py`) |
| **nodes/** | Simulated IoT sensor nodes (field-sensor, borewell, drone, camera) that POST to the gateway |
| **rpi-gateway/** | Raspberry Pi data forwarder — receives sensor data from IoT nodes via LoRa/HaLow/HTTP, splits per sensor via SENSOR_CONTAINER_MAP, forwards to CSE (see `rpi-gateway/DESIGN_DOCUMENT.md`) |

### 3.4 Data Flow

**Telemetry Ingestion (RPi Gateway → HTTP → oneM2M) - Primary Path:**

```
1. IoT sensor node transmits multi-sensor reading via LoRa/HaLow/HTTP
   e.g., field-sensor-01 sends: {temperature: {...}, moisture: {...}, light: {...}, npk: {...}}

2. RPi Gateway receives raw packet via radio module (or HTTP receiver in dev mode)
3. PacketProcessor parses payload (JSON or binary TLV)

4. DataForwarder splits reading by SENSOR_CONTAINER_MAP:
   One node reading → N separate CIN POSTs (one per sensor):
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

5. ResourceTree (inside db.transaction()) for each CIN:
   a. Validates parent container exists (auto-created on first arrival)
   b. Creates CIN with auto-generated ri
   c. Computes cs (content size in bytes)
   d. Updates parent container: cni++, cbs+=cs, la=new_ri
   e. If cni > mni: deletes oldest CIN, updates ol, cni--, cbs-=old_cs
   f. Calls notification callback

6. WebSocketManager dispatches m2m:sgn to subscribers
7. Dashboard receives notification:
   a. Updates sensor card value + pushes to Chart.js sparkline
   b. Feeds updateMapSensor() to update Field View map marker
```

**Dynamic AE Registration (HTTP):**

```
1. New application sends HTTP POST:
     POST /id-in
     X-M2M-Origin: CMyNewApp
     Content-Type: application/json; ty=2
     Body: {"ty": 2, "rn": "MyNewApp", "api": "N.org.example", "rr": true}
2. ResourceTree.create() validates hierarchy (AE under CSEBase: allowed)
3. AE resource created with auto-generated aei
4. Application creates containers:
     POST /id-in/MyNewApp -> {"ty": 3, "rn": "sensor1", "mni": 100}
     POST /id-in/MyNewApp/sensor1 -> {"ty": 3, "rn": "data", "mni": 200}
5. Gateway starts publishing via HTTP POST to the CSE
6. Dashboard auto-discovers new AE and subscribes to data containers
```

---

## 4. Standards Compliance

### 4.1 oneM2M Specifications Referenced

| Specification | Coverage | Notes |
|--------------|----------|-------|
| **TS-0001** (Functional Architecture) | Partial | CSEBase, AE, Container, CIN, Subscription, Group resource types |
| **TS-0004** (Service Layer Core Protocol) | Partial | CRUD operations, response codes, resource addressing |
| **TS-0009** (HTTP Protocol Binding) | Implemented | X-M2M headers, content-type with ty parameter, status code mapping |
| **TS-0010** (MQTT Protocol Binding) | Not implemented | HTTP-only; MQTT binding not required for current architecture |

### 4.2 Resource Types Supported

| Type ID | Short Name | Description | Support |
|---------|-----------|-------------|---------|
| 1 | ACP | Access Control Policy | Schema only |
| 2 | AE | Application Entity | Full CRUD + dynamic registration |
| 3 | CNT | Container | Full CRUD + mni enforcement |
| 4 | CIN | ContentInstance | Create, Retrieve, Delete (immutable) |
| 5 | CSEBase | CSE Base | Auto-created, Retrieve only |
| 9 | GRP | Group | Schema defined |
| 23 | SUB | Subscription | Full CRUD + notification dispatch |

### 4.3 Response Codes

| oneM2M RSC | HTTP Status | Meaning |
|-----------|-------------|---------|
| 2000 | 200 | OK |
| 2001 | 201 | Created |
| 2002 | 200 | Deleted |
| 2004 | 200 | Updated |
| 4000 | 400 | Bad Request |
| 4004 | 404 | Not Found |
| 4005 | 405 | Operation Not Allowed |
| 4009 | 409 | Conflict (duplicate rn) |
| 4102 | 400 | Contents Unacceptable |
| 5000 | 500 | Internal Server Error |

### 4.4 Operations

| Operation | Code | HTTP Method | Description |
|-----------|------|-------------|-------------|
| CREATE | 1 | POST | Create child resource under parent |
| RETRIEVE | 2 | GET | Read resource and child references |
| UPDATE | 3 | PUT | Modify mutable attributes |
| DELETE | 4 | DELETE | Remove resource (cascading) |
| DISCOVERY | - | GET (fu=1) | Search resources by FilterCriteria |

---

## 5. Module Design

### 5.1 onem2m/resource_tree.py - Core CRUD Engine

This is the heart of the CSE. The `ResourceTree` class manages all resource lifecycle operations with atomic transaction support.

**Class: ResourceTree**

```
ResourceTree
  |-- __init__(db, cse_id, cse_name, poa)
  |       Creates CSEBase if not exists
  |
  |-- create(parent_path, resource, originator) -> (rsc, dict)
  |       Validates hierarchy (ALLOWED_CHILDREN)
  |       Enforces rn uniqueness under parent
  |       Wrapped in db.transaction() for atomicity
  |       Type-specific logic:
  |         AE: auto-generates aei
  |         CIN: computes cs, updates parent counters, enforces mni
  |         SUB: stores in subscriptions table
  |
  |-- retrieve(path, originator, filter_criteria) -> (rsc, dict)
  |       Resolves path to resource
  |       Builds child references (ch array)
  |       If filter_criteria: delegates to discovery.discover()
  |
  |-- update(path, resource, originator) -> (rsc, dict)
  |       Rejects updates to immutable types (CIN)
  |       Merges provided attrs with existing
  |       Updates lt (lastModifiedTime)
  |
  |-- delete(path, originator) -> (rsc, None)
  |       Wrapped in db.transaction() for atomicity
  |       Cascading delete via SQL foreign keys
  |       Updates parent container counters
  |
  |-- set_notification_callback(cb)
  |-- _notify(target_ri, operation, resource)
  |       Finds matching subscriptions
  |       Calls callback with m2m:sgn payload
  |
  |-- _resolve(path) -> row | None
  |-- _parse_attrs(raw) -> dict               [static]
  |       Safely handles JSONB dict or str
  |-- _update_container_on_cin_add_tx(tx, ...)
  |-- _update_container_on_cin_delete_tx(tx, ...)
  |-- _delete_oldest_cin_tx(tx, ...)
  |       Transaction-aware versions using _TxHelper
```

**Transaction wrapping for atomicity:**
```
create():
  with self.db.transaction() as tx:
    tx.execute(INSERT resource)
    if CIN:
      _update_container_on_cin_add_tx(tx, ...)   # counter update
      if cni > mni:
        _delete_oldest_cin_tx(tx, ...)            # prune oldest
    if SUB:
      tx.execute(INSERT subscription)
    # auto-commit on success, rollback on exception
```

**Container Retention Algorithm:**
```
on CIN create under container C (within transaction):
  1. C.cni += 1
  2. C.cbs += cin.cs
  3. C.la = cin.ri
  4. if C.ol is None: C.ol = cin.ri
  5. while C.cni > C.mni:
       oldest = SELECT ri, cs FROM resources WHERE pi=C.ri ORDER BY ct ASC LIMIT 1
       DELETE oldest
       C.cni -= 1
       C.cbs -= oldest.cs
       C.ol = next oldest (or None)
```

**JSONB attrs handling:**
```python
@staticmethod
def _parse_attrs(raw) -> dict:
    """Handle both dict (JSONB auto-conversion) and str inputs."""
    if isinstance(raw, dict):
        return raw                    # psycopg2 already converted JSONB
    if isinstance(raw, str):
        return json.loads(raw)        # string format fallback
    return {}
```

### 5.2 onem2m/db.py - PostgreSQL Database Layer

**Design decisions:**
- **PostgreSQL** chosen for production-grade persistence, JSONB support, and concurrent access
- **`ThreadedConnectionPool`** from psycopg2 for safe multi-threaded connection management
- **`RealDictCursor`** returns rows as Python dicts (replaces `sqlite3.Row`)
- **`transaction()` context manager** batches multiple SQL operations on a single connection with atomic commit/rollback
- **`_TxHelper` class** provides the same `execute()`/`fetchone()`/`fetchall()` API scoped to one connection within a transaction
- **JSONB column** for `attrs` enables native JSON querying and auto-conversion to Python dicts
- **`ws_subscriptions` table** tracks WebSocket subscription mappings for persistent notification routing

**Schema:**

```sql
CREATE TABLE resources (
    ri      TEXT PRIMARY KEY,
    rn      TEXT NOT NULL,
    ty      INTEGER NOT NULL,
    pi      TEXT,
    ct      TEXT NOT NULL,
    lt      TEXT NOT NULL,
    et      TEXT,
    lbl     TEXT,          -- JSON array (text)
    acpi    TEXT,          -- JSON array (text)
    path    TEXT NOT NULL UNIQUE,
    attrs   JSONB NOT NULL DEFAULT '{}',
    FOREIGN KEY (pi) REFERENCES resources(ri) ON DELETE CASCADE
);

CREATE TABLE subscriptions (
    ri          TEXT PRIMARY KEY,
    target_ri   TEXT NOT NULL,
    nu          TEXT NOT NULL,      -- JSON array of notification URIs
    nct         INTEGER DEFAULT 1,
    enc_net     TEXT,               -- JSON array of event types
    creator     TEXT,
    FOREIGN KEY (ri) REFERENCES resources(ri) ON DELETE CASCADE,
    FOREIGN KEY (target_ri) REFERENCES resources(ri) ON DELETE CASCADE
);

CREATE TABLE ws_subscriptions (
    id          SERIAL PRIMARY KEY,
    conn_id     TEXT NOT NULL,
    sub_ri      TEXT NOT NULL,
    target_path TEXT NOT NULL,
    created_at  TIMESTAMP DEFAULT NOW(),
    FOREIGN KEY (sub_ri) REFERENCES resources(ri) ON DELETE CASCADE
);

-- Indices for common query patterns
CREATE INDEX idx_res_pi   ON resources(pi);
CREATE INDEX idx_res_ty   ON resources(ty);
CREATE INDEX idx_res_path ON resources(path);
CREATE INDEX idx_res_pity ON resources(pi, ty);
CREATE INDEX idx_res_ct   ON resources(ct);
CREATE INDEX idx_sub_target ON subscriptions(target_ri);
CREATE INDEX idx_wssub_conn ON ws_subscriptions(conn_id);
```

**Design rationale for hybrid schema:**
- Universal attributes (ri, rn, ty, pi, ct, lt) stored as named columns for efficient queries
- Type-specific attributes (con, mni, api, nu, etc.) stored in a `JSONB` column for flexibility and native JSON querying
- `JSONB` enables PostgreSQL-native operators (`->`, `->>`, `@>`) for future query optimizations
- psycopg2 automatically converts JSONB to Python dicts on read; `psycopg2.extras.Json()` wrapper used for writes

**Connection management:**
```
Database
  |-- __init__(dsn, min_conn, max_conn)
  |       Creates ThreadedConnectionPool
  |       Runs _init_schema()
  |
  |-- connection()             Context manager: raw connection from pool
  |-- transaction()            Context manager: yields _TxHelper
  |                            Auto-commits on success, rollback on exception
  |-- execute(sql, params)     Single statement, auto-commit
  |-- fetchone(sql, params)    Returns dict or None
  |-- fetchall(sql, params)    Returns list of dicts
  |-- commit()                 No-op (backward compatibility)
  |-- close()                  Close all pool connections
```

### 5.3 onem2m/discovery.py - Resource Discovery

Implements FilterCriteria-based search per TS-0004.

**Supported filter parameters:**

| Parameter | Description | SQL Mapping |
|-----------|-------------|-------------|
| `fu` | Filter usage (1=discovery) | Triggers discovery mode |
| `ty` | Resource type | `WHERE ty = %s` |
| `lbl` | Label match | `WHERE lbl LIKE '%"value"%'` |
| `cra` | Created after | `WHERE ct >= %s` |
| `crb` | Created before | `WHERE ct <= %s` |
| `lim` | Result limit | `LIMIT %s` |
| `ofst` | Result offset | `OFFSET %s` |
| `lvl` | Depth level | `WHERE depth(path) <= root_depth + lvl` (parameterized) |

**Algorithm:**
```
discover(db, root_path, criteria):
  1. Build SQL: SELECT path FROM resources WHERE path LIKE '{root_path}/%'
  2. Append type filter, label filter, time range (all using %s params)
  3. Append depth filter (count '/' separators, parameterized)
  4. Apply LIMIT/OFFSET
  5. Return list of matching paths
```

### 5.4 httpbinding/ - HTTP Protocol Binding

**Design pattern:** Single catch-all route handles all oneM2M CRUD via HTTP method dispatch.

**Request processing pipeline:**
```
HTTP Request
  -> headers.parse_request_headers()     # Extract X-M2M-Origin, X-M2M-RI, X-M2M-RVI
  -> headers.extract_resource_type()     # From Content-Type: ty=N
  -> routes.onem2m_crud()               # Method dispatch
     -> POST:   tree.create()
     -> GET:    tree.retrieve() or discovery
     -> PUT:    tree.update()
     -> DELETE: tree.delete()
  -> responses.build_response()          # Map RSC to HTTP status, add headers
  -> JSONResponse
```

**Header mapping (TS-0009):**

| Request Header | Purpose |
|---------------|---------|
| `X-M2M-Origin` | Originator (who is making the request) |
| `X-M2M-RI` | Request identifier (echoed in response) |
| `X-M2M-RVI` | Release version indicator |

| Response Header | Purpose |
|----------------|---------|
| `X-M2M-RSC` | oneM2M response status code |
| `X-M2M-RI` | Echoed request identifier |

**Application startup/shutdown (app.py):**
```
create_app():
  1. Initialize Database(DATABASE_URL, min_conn, max_conn)
  2. Create ResourceTree with PostgreSQL-backed DB
  3. Set WebSocket notification callback
  4. Give WebSocketManager access to DB (persistent subscriptions)
  5. Mount routes and static files

  on_startup:
    - bootstrap(tree)  — CSEBase auto-created; example AEs only if BOOTSTRAP_EXAMPLES=true

  on_shutdown:
    - db.close()  — release all pool connections

  root endpoint (/):
    - Returns {cse, csi, gateway_id, ui, api}
```

### 5.7 httpbinding/websocket_handler.py - Real-time Notifications

**WebSocketManager** maintains a registry of active WebSocket connections and dispatches oneM2M notifications. Now includes persistent subscription tracking via PostgreSQL.

**Connection lifecycle:**
```
1. Client connects to ws://HOST:8000/ws
2. Manager assigns connection ID
3. Client sends subscription request:
   {"action": "subscribe", "target": "/id-in/CAgri/farm1/soil_1/data", "events": [1,3,4]}
4. Manager creates SUB resource in tree
5. Manager records subscription in ws_subscriptions table (persistent)
6. When CIN is created under target:
   a. ResourceTree._notify() fires callback
   b. WebSocketManager.dispatch_notification() sends to matching connections
   c. Payload: m2m:sgn with operation, resource data
7. On disconnect:
   a. Manager cleans up connection registry
   b. Deletes ws_subscriptions rows for that conn_id
```

**Notification payload format:**
```json
{
  "m2m:sgn": {
    "nev": {
      "net": 1,
      "rep": { "m2m:cin": { "ri": "...", "con": {...}, ... } }
    },
    "sur": "/id-in/CAgri/farm1/soil_1/data/sub_xxx"
  }
}
```

---

## 6. Data Model

### 6.1 How the Data is Organized — A Simple Explanation

Think of the CSE as a **filing cabinet**. The filing cabinet has drawers (customers), each drawer has folders (gateways, applications), each folder has sub-folders (nodes, sensors), and inside each sub-folder are the actual paper sheets (sensor readings).

```
┌──────────────────────────────────────────────────────────────────────────┐
│  MMT oneM2M CSE  (the filing cabinet)                                   │
│  m2m.makemytechnology.com                                               │
│                                                                          │
│  /id-in                              ← The cabinet itself (CSEBase)     │
│    │                                                                     │
│    ├── farmco/                        ← CUSTOMER: FarmCo Agritech       │
│    │   │                                                                 │
│    │   ├── Crpi-gw01/                 ← GATEWAY: RPi in north field     │
│    │   │   │                                                             │
│    │   │   ├── node-0001/             ← IoT NODE: soil sensor post #1   │
│    │   │   │   └── data/              ← READINGS folder                 │
│    │   │   │       ├── cin_a1b2c3     ← Reading: temp=25.3, moisture=65%│
│    │   │   │       ├── cin_d4e5f6     ← Reading: temp=26.1, moisture=63%│
│    │   │   │       └── ...            ← (keeps last 200, oldest removed)│
│    │   │   │                                                             │
│    │   │   ├── node-0002/             ← IoT NODE: borewell monitor      │
│    │   │   │   └── data/              ← READINGS folder                 │
│    │   │   │       ├── cin_...        ← Reading: water_level=3.2m       │
│    │   │   │       └── ...                                               │
│    │   │   │                                                             │
│    │   │   └── node-0003/             ← IoT NODE: pump controller       │
│    │   │       └── data/              ← READINGS folder                 │
│    │   │           └── ...            ← Reading: pump_on=true, flow=12.8│
│    │   │                                                                 │
│    │   ├── Crpi-gw02/                 ← GATEWAY: RPi in south field     │
│    │   │   ├── node-0010/             ← Another set of nodes            │
│    │   │   │   └── data/                                                 │
│    │   │   └── halow-0020/            ← Wi-Fi HaLow node               │
│    │   │       └── data/                                                 │
│    │   │                                                                 │
│    │   └── CAgri/                     ← APPLICATION: Farm analytics app │
│    │       └── farm1/                                                    │
│    │           ├── soil_1/data        ← Processed soil analysis          │
│    │           └── pump_1/status      ← Pump control commands            │
│    │                                                                     │
│    ├── logistics-inc/                 ← CUSTOMER: Logistics Inc         │
│    │   │                                                                 │
│    │   ├── Crpi-gw10/                 ← GATEWAY: RPi in delivery truck  │
│    │   │   └── node-0100/             ← IoT NODE: vehicle tracker       │
│    │   │       └── data/              ← GPS, fuel, engine readings      │
│    │   │                                                                 │
│    │   └── CTransport/                ← APPLICATION: Fleet management   │
│    │       └── vehicle1/                                                  │
│    │           ├── gps/data           ← Real-time GPS tracking          │
│    │           ├── fuel/data          ← Fuel level monitoring           │
│    │           └── engine/data        ← Engine diagnostics              │
│    │                                                                     │
│    └── smart-city-corp/               ← CUSTOMER: Smart City Corp      │
│        └── Crpi-gw20/                 ← GATEWAY: RPi on street pole    │
│            ├── halow-0200/            ← IoT NODE: air quality sensor    │
│            │   └── data/              ← CO2, humidity, pressure         │
│            └── halow-0201/            ← IoT NODE: light sensor          │
│                └── data/              ← Light level readings            │
│                                                                          │
└──────────────────────────────────────────────────────────────────────────┘
```

### 6.2 Understanding the Hierarchy Levels

The system has **5 levels**, each serving a clear purpose:

```
Level 1:  CSEBase (/id-in)
             │
             │  "The system itself — one per deployment"
             │
Level 2:  Customer / Tenant
             │
             │  "Who owns this data — each customer has their own space"
             │  (Currently using AE names with customer prefix)
             │
Level 3:  Gateway (AE) or Application (AE)
             │
             │  "Which physical device or software app is producing/consuming data"
             │  Gateways: Crpi-gw01, Crpi-gw02 (RPi devices in the field)
             │  Apps: CAgri, CTransport (software that processes data)
             │
Level 4:  IoT Node (Container)
             │
             │  "Which sensor device in the field"
             │  node-0001 = soil probe on post #1
             │  node-0002 = borewell water level monitor
             │  halow-0010 = Wi-Fi HaLow air quality box
             │
Level 5:  Data (Container + ContentInstances)
             │
             │  "The actual sensor readings"
             │  Each reading is a ContentInstance (CIN) with a timestamp
             │  Container keeps the last 200 readings (configurable)
             │  Oldest readings are automatically deleted when limit is reached
```

**In plain words:**

| Question | Answer | Example |
|----------|--------|---------|
| **Whose data is it?** | The Customer | FarmCo, Logistics Inc |
| **Where is the data coming from?** | The Gateway (Raspberry Pi) | rpi-gw01 in north field |
| **Which device sent it?** | The IoT Node | node-0001 (soil sensor post #1) |
| **What is the data?** | The sensor reading (CIN) | temperature=25.3°C, moisture=65% |
| **How do I find it?** | The full path | `/id-in/Crpi-gw01/node-0001/data` |

### 6.3 How Each Piece is Uniquely Identified

Every piece of data has a **unique address** — like a postal address:

```
Country  /  City           /  Street       /  House  /  Letter
─────────────────────────────────────────────────────────────────
CSE      /  Gateway (AE)   /  Node         /  data   /  Reading (CIN)
/id-in   /  Crpi-gw01      /  node-0001    /  data   /  cin_a1b2c3d4
```

**Real examples:**

| What you want | URL path |
|---------------|----------|
| Everything in the system | `GET /id-in` |
| All nodes under gateway 1 | `GET /id-in/Crpi-gw01` |
| All readings from node-0001 | `GET /id-in/Crpi-gw01/node-0001/data?fu=1&ty=4` |
| Latest reading from node-0001 | `GET /id-in/Crpi-gw01/node-0001/data` → look at `la` (latest) |
| A specific reading | `GET /id-in/Crpi-gw01/node-0001/data/cin_a1b2c3d4` |

### 6.4 What a Sensor Reading Looks Like

When an IoT node sends a reading, it arrives at the CSE as a **ContentInstance (CIN)**:

```json
{
  "ri": "ri_1ee98b649e",
  "rn": "cin_a1b2c3d4",
  "ty": 4,
  "ct": "20260216T103000",
  "path": "/id-in/Crpi-gw01/node-0001/data/cin_a1b2c3d4",
  "cs": 182,
  "con": {
    "temperature_c": 25.3,
    "humidity_pct": 65.0,
    "soil_moisture_pct": 37.6,
    "node_id": "node-0001",
    "radio": "lora",
    "rssi": -72.2,
    "snr": 7.9,
    "ts": "2026-02-16T10:30:00.123456+00:00"
  }
}
```

| Field | What it means |
|-------|---------------|
| `ri` | Unique ID (auto-generated, never changes) |
| `rn` | Name (auto-generated for readings) |
| `ty` | Type = 4 (ContentInstance = a data reading) |
| `ct` | When it was stored in the CSE |
| `path` | Full address in the system |
| `cs` | Size of the data in bytes |
| `con` | **The actual sensor values** — this is the real data |
| `con.node_id` | Which IoT node sent this |
| `con.radio` | How it was transmitted (LoRa or HaLow) |
| `con.rssi` | Signal strength (more negative = weaker signal) |
| `con.ts` | When the node actually measured the values |

### 6.5 Resource Hierarchy (Technical View)

For developers — the oneM2M resource types used at each level:

```
CSEBase (ty=5, ri="id-in")
│
├── AE: Crpi-gw01 (ty=2)                    ← Gateway registers itself at startup
│   │   api: "N.com.makemytechnology.gateway"
│   │   aei: "CAE_Crpi-gw01"                ← Auto-generated entity ID
│   │   lbl: ["gateway", "iot", "rpi"]
│   │
│   ├── CNT: node-0001 (ty=3)               ← Auto-created on first data arrival
│   │   └── CNT: data (ty=3, mni=200)       ← Holds sensor readings
│   │       ├── CIN: cin_xxx (ty=4)          ← Individual reading
│   │       │   con: {temperature_c, humidity_pct, soil_moisture_pct, ts, ...}
│   │       ├── CIN: cin_yyy (ty=4)
│   │       └── ...                          ← Max 200, oldest auto-deleted
│   │
│   ├── CNT: node-0002 (ty=3)
│   │   └── CNT: data (ty=3, mni=200)
│   │
│   └── CNT: halow-0010 (ty=3)
│       └── CNT: data (ty=3, mni=200)
│
├── AE: Crpi-gw02 (ty=2)                    ← Second gateway, different location
│   └── CNT: node-0010/data
│
├── AE: CAgri (ty=2)                        ← Application AE (farm analytics)
│   │   api: "N.com.makemytechnology.agri"
│   └── CNT: farm1/
│       ├── CNT: soil_1/data (mni=200)
│       ├── CNT: bore_1/data (mni=200)
│       └── CNT: pump_1/status (mni=50)
│
└── AE: CTransport (ty=2)                   ← Application AE (fleet management)
    │   api: "N.com.makemytechnology.transport"
    └── CNT: vehicle1/
        ├── CNT: gps/data (mni=500)
        ├── CNT: fuel/data (mni=200)
        └── CNT: engine/data (mni=200)
```

### 6.6 Example Bootstrap Mode

When `BOOTSTRAP_EXAMPLES=true`, the CSE pre-creates example Agriculture and Transportation AEs with full container hierarchies and layout data for the dashboard. This is for demo/testing purposes only — in production, all AEs register dynamically.

### 6.7 Pydantic Models

All resource models inherit from `ResourceBase` which defines universal oneM2M attributes:

| Model | Key Attributes | Constraints |
|-------|---------------|-------------|
| `ResourceBase` | ri, rn, ty, pi, ct, lt, et, lbl, acpi | ri/ct/lt auto-generated |
| `CSEBase` | csi, cst, srt, poa | cst=1 (IN-CSE) |
| `AE` | api, aei, poa, rr | aei auto-generated on create |
| `Container` | mni, mbs, cni, cbs, ol, la | cni/cbs/ol/la managed by tree |
| `ContentInstance` | con, cs, cnf | cs computed, immutable after create |
| `Subscription` | nu, nct, enc (net) | nu: array of callback URIs |
| `Group` | mid, mnm, mt, cnm | Schema defined |

### 6.8 Telemetry Payloads

**Agriculture - Soil Sensor:**
```json
{
  "soil_moisture_pct": 65.3,
  "temperature_c": 28.5,
  "ts": "2026-02-16T10:30:00Z"
}
```

**Agriculture - Borewell:**
```json
{
  "water_level_m": 12.4,
  "pump_on": true,
  "ts": "2026-02-16T10:30:00Z"
}
```

**Transportation - GPS:**
```json
{
  "lat": 12.9716,
  "lng": 77.5946,
  "speed_kmh": 45.2,
  "heading": 180,
  "ts": "2026-02-16T10:30:00Z"
}
```

**Transportation - Engine:**
```json
{
  "rpm": 2400,
  "temp_c": 92.1,
  "oil_pressure_bar": 3.8,
  "ts": "2026-02-16T10:30:00Z"
}
```

---

## 7. Protocol Bindings

### 7.1 HTTP Binding (TS-0009)

| Aspect | Details |
|--------|---------|
| Base URL | Production: `https://m2m.makemytechnology.com/{cse_id}/` Local: `http://localhost:8000/{cse_id}/` |
| Content-Type | `application/json; ty={resource_type}` |
| Create | `POST /{parent_path}` with body `{"m2m:{type}": {...}}` |
| Retrieve | `GET /{resource_path}` |
| Update | `PUT /{resource_path}` with body |
| Delete | `DELETE /{resource_path}` |
| Discovery | `GET /{root_path}?fu=1&ty=4&lbl=sensor` |

**Example - Dynamic AE Registration:**
```http
POST /id-in HTTP/1.1
Host: m2m.makemytechnology.com   (or localhost:8000 for local dev)
X-M2M-Origin: CMyApp
X-M2M-RI: req-001
X-M2M-RVI: 3
Content-Type: application/json; ty=2

{
  "ty": 2,
  "rn": "MyApp",
  "api": "N.org.example",
  "rr": true,
  "lbl": ["custom", "iot"]
}
```

**Example - Create ContentInstance:**
```http
POST /id-in/CAgri/farm1/soil_1/data HTTP/1.1
Host: m2m.makemytechnology.com   (or localhost:8000 for local dev)
X-M2M-Origin: CAdmin
X-M2M-RI: req-002
X-M2M-RVI: 3
Content-Type: application/json; ty=4

{
  "m2m:cin": {
    "con": {"soil_moisture_pct": 65.3, "temperature_c": 28.5},
    "cnf": "application/json:0"
  }
}
```

**Example - Discover all CINs under farm1:**
```http
GET /id-in/CAgri/farm1?fu=1&ty=4&lim=50 HTTP/1.1
X-M2M-Origin: CAdmin
X-M2M-RI: req-003
```

### 7.2 WebSocket Binding (Notifications)

| Aspect | Details |
|--------|---------|
| Endpoint | `ws://{host}:8000/ws` |
| Subscribe | `{"action":"subscribe", "target":"/{path}", "events":[1,3,4]}` |
| Notification | `{"m2m:sgn": {"nev": {"net":1, "rep":{...}}, "sur":"..."}}` |
| Keep-alive | Client-initiated ping |
| Reconnect | Client-side auto-reconnect logic |
| Persistence | Subscriptions tracked in `ws_subscriptions` table |

---

## 8. Application Entities

### 8.1 Dynamic AE Registration (Default Mode)

In the default mode (`BOOTSTRAP_EXAMPLES=false`), no example AEs are pre-created. Applications register themselves dynamically:

1. **Register AE**: `POST /{cse_id}` with `ty=2`, `rn`, `api`, `rr`
2. **Create containers**: `POST /{cse_id}/{ae_name}` with `ty=3`, `rn`, `mni`
3. **Start publishing**: Gateway HTTP POSTs CINs to container paths
4. **Auto-discovery**: Dashboard discovers new AE via resource tree and subscribes to data containers

This model supports unlimited applications without CSE code changes.

### 8.2 Smart Agriculture AE (CSmartAgri)

**Domain:** Precision agriculture with soil monitoring, borewell management, drone spraying, and surveillance.

The Smart Agriculture application uses a **sensor-centric** resource hierarchy. Instead of grouping data by node, each sensor type gets its own container directly under the AE. The gateway's `SENSOR_CONTAINER_MAP` splits each node's multi-sensor reading into individual per-sensor ContentInstances.

**Node types (4) and their sensor containers (17):**

| Node Type | Radio | Sensors → CSE Containers |
|-----------|-------|--------------------------|
| **lora-field-sensor** | LoRa | temperature → `temperature`, moisture → `soil-moisture`, light → `light`, npk → `npk` |
| **lora-borewell** | LoRa | water-level → `water-level`, motor → `pump-motor`, flow → `water-flow`, tank → `tank-level` |
| **lora-drone** | LoRa | gps → `drone-gps`, battery → `drone-battery`, spray → `drone-spray`, mission → `drone-mission` |
| **halow-camera** | HaLow | motion → `motion-detection`, power → `camera-power`, network → `camera-network`, camera → `camera-status` |

**CSE resource tree (sensor-centric):**
```
/id-in
  └── CSmartAgri  (AE)
        ├── temperature/data       ← Field sensor: temp readings
        ├── soil-moisture/data     ← Field sensor: soil moisture
        ├── light/data             ← Field sensor: ambient light
        ├── npk/data               ← Field sensor: N/P/K soil nutrients
        ├── water-level/data       ← Borewell: water depth
        ├── pump-motor/data        ← Borewell: pump ON/OFF state
        ├── water-flow/data        ← Borewell: flow rate
        ├── tank-level/data        ← Borewell: tank fill percentage
        ├── drone-gps/data         ← Drone: lat/lng position
        ├── drone-battery/data     ← Drone: battery percentage
        ├── drone-spray/data       ← Drone: spray tank state
        ├── drone-mission/data     ← Drone: mission progress
        ├── motion-detection/data  ← Camera: motion alerts
        ├── camera-power/data      ← Camera: battery/solar
        ├── camera-network/data    ← Camera: RSSI, link quality
        └── camera-status/data     ← Camera: resolution, FPS
```

**CIN payload structure (each CIN wraps sensor data with metadata):**
```json
{
  "con": {
    "sensor": "temperature",
    "data": { "value": 28.5, "unit": "°C" },
    "node_id": "field-sensor-01",
    "gateway": "gw01",
    "ts": "2026-02-20T10:30:00.123456+00:00"
  }
}
```

**Layout configuration (farm1.json):**
- `map.center`: `[12.9716, 77.5946]` — Lat/Lng of farm center (Bangalore)
- `map.zoom`: `18` — Default satellite zoom level
- `nodes[]`: Sensor positions with type classification (`soil`, `borewell`, `camera`, `drone`)
- `assets[]`: Actuator positions (pumps)
- `pipes[]`: Irrigation pipe network (polyline path segments)
- `field_boundary`: Polygon coordinates defining the farm perimeter
- `sensor_to_node`: Maps each of the 17 sensor container names to its source node_id (used by the Field View map to position data on the correct marker)

**Simulated sensor nodes (nodes/ directory):**

The project includes fully simulated sensor nodes that generate realistic data and POST it to the gateway:

| Node | Directory | Simulated Sensors |
|------|-----------|-------------------|
| Field Sensor | `nodes/lora-field-sensor/` | BME280 (temp/humidity), soil capacitive, BH1750 (light), NPK RS485 |
| Borewell | `nodes/lora-borewell/` | Ultrasonic water level, pump motor state, flow meter, tank level |
| Drone | `nodes/lora-drone/` | GPS (Lissajous flight path), battery discharge, spray tank, mission FSM |
| Camera | `nodes/halow-camera/` | PIR motion detection, battery/solar power, Wi-Fi HaLow RSSI, camera status |

All nodes share a common base (`nodes/shared/base_node.py`) and communicate via HTTP POST to the gateway.

### 8.3 Bootstrap Process

On application startup, `bootstrap.py` behavior depends on the `BOOTSTRAP_EXAMPLES` flag:

**Dynamic mode (default, `BOOTSTRAP_EXAMPLES=false`):**
```
1. CSEBase is auto-created by ResourceTree.__init__() if not exists
2. Log: "CSEBase ready at /{cse_id} (dynamic AE registration mode)"
3. No AEs created — applications register themselves via HTTP API
```

**Example mode (`BOOTSTRAP_EXAMPLES=true`):**
```
1. CSEBase auto-created by ResourceTree.__init__()
2. Import agriculture.py -> create CAgri AE + farm containers
3. Import transportation.py -> create CTransport AE + vehicle containers
4. Inject layout CINs from layouts/*.json
5. All creation is idempotent (CONFLICT = already exists, skip)
```

---

## 9. Web Dashboard

### 9.1 Architecture

The dashboard is a single-page application served by FastAPI's static file middleware at `/ui/`. All view logic is **inline in `index.html`** — there are no separate view JS files. It features **dynamic CSE discovery** — all CSE identifiers and subscription paths are fetched at runtime rather than hardcoded.

**Components:**

| File | Purpose |
|------|---------|
| `index.html` | Tab-based SPA with all view logic inline (Dashboard, Field View, Resource Tree) |
| `css/dashboard.css` | Dark theme, responsive layout, animated elements (pipe flow, drone pulse) |
| `js/onem2m_client.js` | HTTP CRUD client with oneM2M header management and JWT auth support |
| `js/ws_client.js` | WebSocket client with auto-reconnect and subscription management |

**Three tabs:**

| Tab | Description |
|-----|-------------|
| **Dashboard** | Live sensor cards (17 containers) with inline Chart.js sparkline graphs |
| **Field View** | Leaflet satellite map with GPS-positioned sensor markers and live overlays |
| **Resource Tree** | Interactive oneM2M resource hierarchy browser |

**Dynamic bootstrap sequence:**
```
1. Fetch CSE info from root endpoint (GET /)
2. Extract cse_id dynamically
3. Connect WebSocket (ws://{host}/ws)
4. Discover AEs under CSEBase (GET /{cseId}?fu=1&ty=2)
5. For each AE, discover data containers (GET {aePath}?fu=1&ty=3)
6. Subscribe to all containers ending in /data
7. On each CIN notification:
   a. Update sensor card value + push to Chart.js sparkline
   b. Feed updateMapSensor() for Field View markers
8. Fallback to known paths (CSmartAgri) if discovery fails
```

### 9.2 Dashboard View (Sensor Cards)

- **Sensor card grid** — one card per sensor container (17 cards for Smart Agriculture)
- **Each card shows**: sensor name, latest value with unit, color-coded status indicator
- **Inline Chart.js sparkline** per card — time-series line chart of recent values (last 30 points)
- **Smart formatting** — per-sensor type formatting (e.g., NPK shows N/P/K breakdown, GPS shows lat/lng, pump shows ON/OFF badge)
- **Auto-subscribe** — discovers all `/data` containers under the AE and subscribes via WebSocket
- **Real-time updates** — values and charts update on each WebSocket CIN notification

### 9.3 Field View (Satellite Map)

- **Leaflet satellite map** with Esri World Imagery tiles (free, no API key)
- **Centered on farm** coordinates from `layouts/farm1.json`
- **Emoji markers** positioned at GPS coordinates for each node:
  - 🌱 Soil sensor, 💧 Borewell, 📷 Camera, 🚁 Drone, ⚙️ Pump
- **Dark-themed popups** — clicking a marker shows all sensor readings for that node with live values
- **Drone flight tracking** — drone marker moves in real-time as GPS updates arrive; yellow dashed polyline trail (last 500 points)
- **Pipe network** — blue dashed polyline with CSS flow animation when pump is ON
- **Field boundary** — semi-transparent green polygon showing farm perimeter
- **Lazy initialization** — map is created only on first tab click, then `invalidateSize()` on re-show
- **sensor_to_node mapping** — maps each of the 17 sensor containers to a node_id for correct marker positioning

### 9.4 Resource Tree Browser

- **Hierarchical tree view** of the entire CSE resource structure
- **Click to inspect** resource attributes (ri, rn, ty, ct, lt, type-specific attrs)
- **Dynamically loaded** from CSE API at runtime
- **Scrollable panel** with overflow-y auto for deep trees
- Shows all registered AEs including dynamically registered ones

---

## 10. Deployment & Configuration

### 10.1 Configuration (config.py)

All settings configurable via environment variables with sensible defaults:

| Setting | Env Variable | Default | Description |
|---------|-------------|---------|-------------|
| CSE ID | `CSE_ID` | `id-in` | oneM2M CSE identifier |
| CSE Name | `CSE_NAME` | `MMT-IoT-CSE` | Display name |
| CSE Type | - | 1 (IN-CSE) | Infrastructure node CSE |
| Gateway ID | `GATEWAY_ID` | `gw01` | Unique identifier per physical gateway |
| DB Host | `DB_HOST` | `127.0.0.1` | PostgreSQL host address |
| DB Port | `DB_PORT` | `5432` | PostgreSQL port |
| DB Name | `DB_NAME` | `onem2m_cse` | PostgreSQL database name |
| DB User | `DB_USER` | `onem2m` | PostgreSQL role/user |
| DB Password | `DB_PASSWORD` | `onem2m` | PostgreSQL password |
| DB Min Connections | `DB_MIN_CONN` | `2` | Connection pool minimum |
| DB Max Connections | `DB_MAX_CONN` | `10` | Connection pool maximum |
| Database URL | `DATABASE_URL` | (computed) | Full PostgreSQL DSN (overrides individual params) |
| HTTP Host | `HTTP_HOST` | `0.0.0.0` | Bind address |
| HTTP Port | `HTTP_PORT` | `8000` | HTTP/WS port |
| CSE Base URL | `CSE_BASE_URL` | `http://localhost:8000` | Public URL for clients (production: `https://m2m.makemytechnology.com`) |
| Default MNI | - | 200 | Default max instances per container |
| Default MBS | - | 10240 | Default max byte size |
| Bootstrap Examples | `BOOTSTRAP_EXAMPLES` | `false` | Create example AEs on startup |

### 10.2 Dependencies

```
fastapi           # Web framework
uvicorn[standard] # ASGI server with WebSocket support
pydantic>=2.0     # Data validation
psycopg2-binary   # PostgreSQL adapter with connection pooling
requests          # HTTP client (for simulator --register)
```

### 10.3 Project Setup (Virtual Environment)

The project uses a self-contained Python virtual environment (`.venv/`) to manage all dependencies. Convenience scripts are provided for Windows and Linux/macOS.

**Quick start (Windows):**
```cmd
setup.bat          REM one-time: creates .venv and installs dependencies
start.bat          REM launches the CSE server
```

**Quick start (Linux / macOS):**
```bash
chmod +x setup.sh start.sh
./setup.sh         # one-time: creates .venv and installs dependencies
./start.sh         # launches the CSE server
```

**Manual setup:**
```bash
# Create virtual environment
python -m venv .venv

# Activate it
# Windows:
.venv\Scripts\activate.bat
# Linux/macOS:
source .venv/bin/activate

# Install dependencies
pip install -r requirements.txt
```

### 10.4 PostgreSQL Setup

**Option A: Using the init_db.py helper:**
```bash
# Create database and user (requires PostgreSQL superuser)
python scripts/init_db.py --admin-user postgres --admin-password secret

# With custom settings
python scripts/init_db.py --db-host 192.168.1.100 --db-name my_cse --db-user myapp
```

**Option B: Manual setup:**
```bash
# Create user and database
createuser -P onem2m
createdb -O onem2m onem2m_cse
```

The CSE auto-creates all tables and indices on first startup.

### 10.5 Startup

```bash
# --- Local Development ---
# Start the CSE (dynamic AE mode, localhost)
python run.py

# --- Production (m2m.makemytechnology.com) ---
# Behind a reverse proxy (nginx/caddy) on port 80/443
CSE_BASE_URL=https://m2m.makemytechnology.com \
  DATABASE_URL=postgresql://onem2m:secret@db-host:5432/onem2m_cse \
  python run.py

# With example AEs bootstrapped
BOOTSTRAP_EXAMPLES=true python run.py

# With custom gateway ID
GATEWAY_ID=gw02 python run.py

# Full custom configuration
CSE_ID=my-cse GATEWAY_ID=gw01 DB_HOST=192.168.1.100 python run.py
```

**Startup sequence:**
1. FastAPI app initialization
2. PostgreSQL connection pool created
3. Database schema creation (idempotent `CREATE TABLE IF NOT EXISTS`)
4. CSEBase resource creation (if not exists)
5. Bootstrap: log CSEBase ready (dynamic mode) or create example AEs
6. WebSocket manager configured with DB for persistent subscriptions
7. HTTP server begins listening

**Windows Ctrl+C handling:**
All Python entry points (`run.py`, `rpi-gateway/run_gateway.py`, `nodes/run_all_nodes.py`) include a `_win_terminate_batch()` helper that sends `CTRL_BREAK_EVENT` instead of relying on `CTRL_C_EVENT`. This prevents Windows CMD from prompting "Terminate batch job (Y/N)?" when running via `.bat` files.

### 10.6 Running Simulators

**Agriculture simulator (multi-gateway):**
```bash
# Local dev — register AE and publish telemetry from gateway gw01
python -m simulators.agri_simulator --gateway gw01 --register --cse-url http://localhost:8000

# Production — register against m2m.makemytechnology.com
python -m simulators.agri_simulator --gateway gw01 --register --cse-url https://m2m.makemytechnology.com

# Second gateway with different farm
python -m simulators.agri_simulator --gateway gw02 --farm farm2 --register

# No registration mode (requires BOOTSTRAP_EXAMPLES=true)
python -m simulators.agri_simulator --broker 127.0.0.1 --interval 5
```

**Transportation simulator (multi-gateway):**
```bash
# Local dev
python -m simulators.transport_simulator --gateway gw01 --register --cse-url http://localhost:8000

# Production
python -m simulators.transport_simulator --gateway gw01 --register --cse-url https://m2m.makemytechnology.com

# Second gateway with different vehicle
python -m simulators.transport_simulator --gateway gw02 --vehicle vehicle2 --register
```

**CRUD test suite (parameterized):**
```bash
# Local dev
python -m simulators.onem2m_http_test --base http://localhost:8000 --cse-id id-in

# Production
python -m simulators.onem2m_http_test --base https://m2m.makemytechnology.com --cse-id id-in

# With example AE verification
python -m simulators.onem2m_http_test --cse-id id-in --with-examples
```

---

## 11. Testing Strategy

### 11.1 HTTP CRUD Test Suite (onem2m_http_test.py)

A comprehensive 18-step parameterized test that validates the entire CRUD lifecycle:

| Step | Test | Validates | Conditional |
|------|------|-----------|-------------|
| 1 | Retrieve CSEBase | Server running, CSEBase exists | Always |
| 2 | Retrieve CAgri AE | Bootstrap created agriculture AE | `--with-examples` |
| 3 | Retrieve CTransport AE | Bootstrap created transport AE | `--with-examples` |
| 4 | Create test AE | Dynamic AE registration, aei generation | Always |
| 5 | Create container | CNT creation under AE | Always |
| 6 | Create ContentInstance | CIN creation, cs computation | Always |
| 7 | Verify container counters | cni=1, la points to CIN | Always |
| 8 | Enforce mni | Create 12 CINs (mni=10), verify oldest pruned | Always |
| 9 | Discovery by type | Find all CINs under root | Always |
| 10 | Discovery by label | Filter resources by label | `--with-examples` |
| 11 | Update container | Modify mni attribute | Always |
| 12 | CIN immutability | Reject PUT on CIN (4005) | Always |
| 13 | Create second AE | Multi-app dynamic registration | Always |
| 14 | Verify multiple AEs | Both AEs visible in CSEBase children | Always |
| 15 | Delete SecondApp | Clean up second AE | Always |
| 16 | Delete TestAE | Cascading delete of tree | Always |
| 17 | Verify deletion | Confirm 404 on deleted path | Always |
| 18 | Verify bootstrap intact | CAgri/CTransport still exist after test cleanup | `--with-examples` |

**CLI arguments:**
- `--base`: CSE base URL (default: `http://localhost:8000`, production: `https://m2m.makemytechnology.com`)
- `--cse-id`: CSE identifier (default: `id-in`)
- `--with-examples`: Include tests for bootstrapped example AEs

### 11.2 Simulator Testing

The simulators generate realistic telemetry patterns with multi-gateway support:

- **Agriculture:** Sinusoidal soil moisture, pump duty cycles, varying water levels
  - CLI: `--gateway`, `--farm`, `--ae`, `--register`, `--cse-url`, `--cse-id`
- **Transportation:** Route-following GPS with speed variation, fuel depletion, engine dynamics
  - CLI: `--gateway`, `--vehicle`, `--ae`, `--register`, `--cse-url`, `--cse-id`

Both simulators support `--register` mode which creates the AE and container hierarchy via HTTP API before starting telemetry — enabling fully dynamic operation without `BOOTSTRAP_EXAMPLES=true`.

---

## 12. Security Considerations

### 12.1 Current State

The system includes a **multi-tenant authentication system** (`auth/`) with API key management:

| Area | Status | Notes |
|------|--------|-------|
| Authentication | **Implemented** | API key + JWT token auth via `auth/middleware.py` |
| Tenant isolation | **Implemented** | Per-tenant API keys; admin creates apps via `scripts/create_app.py` |
| Admin management | **Implemented** | Admin user creation via `scripts/create_admin.py` |
| Login UI | **Implemented** | Dedicated `ui/login.html` page with token-based auth |
| Authorization | Partial | ACP resources defined but not fully enforced |
| Transport security | None | HTTP only (no TLS) |
| Input validation | Partial | Pydantic validates structure, not content |
| Database security | Basic | PostgreSQL role-based access, default credentials |

**Auth module (`auth/`):**
- `middleware.py` — FastAPI middleware that validates API keys and JWT tokens on protected routes
- `service.py` — Authentication service (token generation, validation, API key management)
- `models.py` — User and tenant database models
- `routes.py` — Login/logout endpoints (`/auth/login`, `/auth/token`)

**Admin scripts:**
- `scripts/create_admin.py` — Create admin user with full access
- `scripts/create_app.py` — Register a new application with tenant-scoped API key

### 12.2 Production Hardening (Recommended)

For production deployment, the following should be addressed:

1. **TLS/HTTPS** - Enable TLS on the HTTP server via uvicorn SSL options
2. **ACP Enforcement** - Implement access control policy checking in ResourceTree
4. **Originator Validation** - Verify X-M2M-Origin against registered AE credentials
5. **Rate Limiting** - Add rate limiting to HTTP endpoints
6. **Input Sanitization** - Validate CIN content payloads
7. **Database Credentials** - Use strong passwords and restrict PostgreSQL network access
8. **Connection Encryption** - Enable PostgreSQL SSL (`sslmode=require` in DSN)
9. **Connection Pool Limits** - Tune `DB_MAX_CONN` based on expected concurrency

---

## 13. Future Roadmap

### 13.1 Planned Enhancements

| Feature | Priority | Description |
|---------|----------|-------------|
| CoAP Binding (TS-0008) | Medium | Constrained device protocol support |
| ACP Enforcement | High | Access control policy validation |
| CSE-to-CSE Registration | Medium | Inter-CSE communication (Mcc interface) |
| TimeSeries Resource | Medium | Efficient time-series data handling |
| Semantic Discovery | Low | Semantic annotation and ontology-based search |
| Prometheus Metrics | Low | Operational monitoring and alerting |
| AsyncIO Migration | Medium | Replace psycopg2 with asyncpg for full async |
| Connection Encryption | High | PostgreSQL SSL + HTTPS |
| API Key Authentication | High | Per-AE API key management |

### 13.2 Scalability Considerations

- **Database**: Add read replicas for high-volume read workloads; consider TimescaleDB for CIN time-series optimization
- **Connection Pool**: Tune `DB_MIN_CONN`/`DB_MAX_CONN` based on gateway count and request patterns
- **Message Queue**: Add Redis or RabbitMQ between HTTP ingestion and resource tree for buffering during peak loads
- **Horizontal Scaling**: Stateless HTTP layer with shared PostgreSQL supports multiple CSE instances behind a load balancer
- **Edge Federation**: Multiple CSEs with inter-CSE resource synchronization via Mcc reference point
- **Partitioning**: PostgreSQL table partitioning on `ct` (creation time) for efficient CIN lifecycle management

---

## Appendix A: API Quick Reference

```
# Retrieve CSE info
GET /
-> {"cse": "MMT-IoT-CSE", "csi": "/id-in", "gateway_id": "gw01", ...}

# Retrieve CSEBase
GET /id-in
X-M2M-Origin: CAdmin
X-M2M-RI: {uuid}

# Register AE (dynamic)
POST /id-in
X-M2M-Origin: CMyApp
X-M2M-RI: {uuid}
Content-Type: application/json; ty=2
Body: {"ty": 2, "rn": "MyApp", "api": "N.org.example", "rr": true}

# Create Container
POST /id-in/MyApp
Content-Type: application/json; ty=3
Body: {"ty": 3, "rn": "data", "mni": 100}

# Create ContentInstance
POST /id-in/MyApp/data
Content-Type: application/json; ty=4
Body: {"ty": 4, "con": {"value": 42}}

# Retrieve Latest CIN
GET /id-in/MyApp/data/la

# Discover all CINs by type
GET /id-in?fu=1&ty=4

# Discover all AEs
GET /id-in?fu=1&ty=2

# Create Subscription
POST /id-in/MyApp/data
Content-Type: application/json; ty=23
Body: {"ty": 23, "rn": "mySub", "nu": ["wss://m2m.makemytechnology.com/ws"], "enc": {"net": [1,3,4]}}

# Delete Resource
DELETE /id-in/MyApp
X-M2M-Origin: CAdmin
X-M2M-RI: {uuid}
```

## Appendix B: File Inventory

| File | Category | Purpose |
|------|----------|---------|
| `setup.bat` | Setup | Windows: create .venv and install dependencies |
| `setup.sh` | Setup | Linux/macOS: create .venv and install dependencies |
| `start.bat` | Setup | Windows: activate venv and run CSE |
| `start.sh` | Setup | Linux/macOS: activate venv and run CSE |
| `.gitignore` | Config | Excludes .venv, __pycache__, .db, .claude/, .env |
| `run.py` | Entry | FastAPI + Uvicorn startup with `_win_terminate_batch()` |
| `config.py` | Config | Environment-based configuration (PostgreSQL, gateway, bootstrap) |
| **onem2m/** | | **oneM2M Core Engine** |
| `onem2m/constants.py` | Core | Resource types, response codes, hierarchy rules |
| `onem2m/models.py` | Core | Pydantic models for all resource types |
| `onem2m/db.py` | Core | PostgreSQL database layer with ThreadedConnectionPool |
| `onem2m/resource_tree.py` | Core | CRUD engine, container management, atomic transactions, notifications |
| `onem2m/discovery.py` | Core | FilterCriteria-based resource discovery |
| **httpbinding/** | | **HTTP Protocol Binding** |
| `httpbinding/app.py` | HTTP | FastAPI app factory, static file mounts (`/ui`, `/layouts`), shutdown hook |
| `httpbinding/routes.py` | HTTP | Catch-all CRUD endpoint |
| `httpbinding/headers.py` | HTTP | X-M2M header parsing |
| `httpbinding/responses.py` | HTTP | Response envelope builder |
| `httpbinding/websocket_handler.py` | HTTP | WebSocket notification manager with persistent subscriptions |
| **auth/** | | **Authentication & Tenant Management** |
| `auth/__init__.py` | Auth | Package initialization |
| `auth/middleware.py` | Auth | FastAPI middleware for API key and JWT validation |
| `auth/service.py` | Auth | Token generation, validation, API key management |
| `auth/models.py` | Auth | User and tenant database models |
| `auth/routes.py` | Auth | Login/logout/token endpoints |
| **ae/** | | **Application Entity Bootstrap** |
| `ae/bootstrap.py` | AE | Conditional resource hierarchy setup (dynamic or example mode) |
| **layouts/** | | **Layout Configuration** |
| `layouts/farm1.json` | Config | Farm sensor map layout (nodes, pipes, field boundary, sensor_to_node) |
| **scripts/** | | **Admin Tools** |
| `scripts/init_db.py` | Tools | PostgreSQL database initialization helper |
| `scripts/create_admin.py` | Tools | Admin user creation |
| `scripts/create_app.py` | Tools | Application entity registration with tenant-scoped API key |
| **simulators/** | | **Test & Simulation** |
| `simulators/onem2m_http_test.py` | Test | Parameterized CRUD test suite |
| **ui/** | | **Web Dashboard** |
| `ui/index.html` | UI | Dashboard SPA: sensor cards, Field View map, resource tree (all inline) |
| `ui/login.html` | UI | Authentication login page |
| `ui/css/dashboard.css` | UI | Dark theme styles, pipe flow animation, map overrides |
| `ui/js/onem2m_client.js` | UI | HTTP CRUD client with JWT auth support |
| `ui/js/ws_client.js` | UI | WebSocket notification client with auto-reconnect |
| **nodes/** | | **Simulated IoT Sensor Nodes** |
| `nodes/run_all_nodes.py` | Entry | Launches all 4 node types in separate threads |
| `nodes/start-all-nodes.bat` | Setup | Windows batch launcher for all nodes |
| `nodes/requirements.txt` | Setup | Node dependencies (requests) |
| `nodes/shared/base_node.py` | Shared | Base node class (sensor loop, HTTP POST to gateway) |
| `nodes/shared/gateway_client.py` | Shared | Gateway HTTP client |
| `nodes/shared/onem2m_client.py` | Shared | Direct CSE HTTP client |
| `nodes/lora-field-sensor/` | Node | Soil temp, moisture, light, NPK sensor simulator |
| `nodes/lora-borewell/` | Node | Water level, pump motor, flow, tank simulator |
| `nodes/lora-drone/` | Node | GPS flight path, battery, spray, mission FSM simulator |
| `nodes/halow-camera/` | Node | Motion detection, power, network, camera status simulator |
| **rpi-gateway/** | | **Raspberry Pi IoT Gateway (data forwarder)** |
| `rpi-gateway/DESIGN_DOCUMENT.md` | Docs | Full gateway architecture and design document |
| `rpi-gateway/config.py` | Config | Gateway settings with platform auto-detection (RPi vs dev) |
| `rpi-gateway/run_gateway.py` | Entry | Main orchestrator, startup, signal handling, `_win_terminate_batch()` |
| `rpi-gateway/onem2m_client.py` | Client | oneM2M HTTP client (AE registration, container creation, CIN push) |
| `rpi-gateway/forwarder.py` | Core | Queue-draining forwarder with SENSOR_CONTAINER_MAP per-sensor splitting |
| `rpi-gateway/packet_parser.py` | Core | JSON and binary TLV payload decoder |
| `rpi-gateway/radios/base.py` | Radio | Abstract RadioReceiver ABC, RadioPacket dataclass |
| `rpi-gateway/radios/lora_receiver.py` | Radio | SX1276/SX1278 SPI register-level driver |
| `rpi-gateway/radios/halow_receiver.py` | Radio | UDP socket receiver for Wi-Fi HaLow nodes |
| `rpi-gateway/radios/http_receiver.py` | Radio | HTTP receiver for dev/testing (auto-enabled on Windows/Mac) |
| `rpi-gateway/start-gateway.bat` | Setup | Windows batch launcher for gateway |
| `rpi-gateway/requirements.txt` | Setup | Python dependencies (platform-conditional for RPi) |
| `rpi-gateway/setup.sh` | Setup | RPi one-time setup (SPI, venv, deps, systemd) |
| `rpi-gateway/mmt-gateway.service` | Deploy | systemd unit file for auto-start on boot |

## Appendix C: Environment Variable Quick Reference

```bash
# Core identity
CSE_ID=id-in                    # oneM2M CSE identifier
CSE_NAME=MMT-IoT-CSE         # Display name
GATEWAY_ID=gw01                 # Unique per physical gateway

# PostgreSQL
DATABASE_URL=postgresql://onem2m:onem2m@127.0.0.1:5432/onem2m_cse
DB_HOST=127.0.0.1
DB_PORT=5432
DB_NAME=onem2m_cse
DB_USER=onem2m
DB_PASSWORD=onem2m
DB_MIN_CONN=2
DB_MAX_CONN=10

# Network
HTTP_HOST=0.0.0.0
HTTP_PORT=8000

# Public URL (used by simulators and external clients)
# Local dev:
CSE_BASE_URL=http://localhost:8000
# Production:
# CSE_BASE_URL=https://m2m.makemytechnology.com

# Feature flags
BOOTSTRAP_EXAMPLES=false         # Set true for example AE creation
```
