"""Packet parser — decode raw radio payloads into sensor reading dicts.

IoT nodes send data in one of two formats:

1. **JSON** (preferred for HaLow / nodes with more resources):
   The payload is already a UTF-8 JSON object, e.g.:
   {"temperature": 25.3, "humidity": 65.0, "battery": 3.7}

2. **Compact binary** (for LoRa / bandwidth-constrained nodes):
   A TLV (Type-Length-Value) stream where each sensor reading is:
     [1-byte type][2-byte value (big-endian int16, ÷ 10 for float)]

   Type codes:
     0x01 = temperature (°C × 10)
     0x02 = humidity (% × 10)
     0x03 = soil_moisture (% × 10)
     0x04 = water_level (m × 10)
     0x05 = battery_voltage (V × 100)
     0x06 = pressure (hPa, raw uint16)
     0x07 = light_lux (raw uint16)
     0x08 = co2_ppm (raw uint16)
     0x09 = latitude (4-byte float32 BE)
     0x0A = longitude (4-byte float32 BE)
     0x0B = speed_kmh (× 10)
     0x0C = fuel_level_pct (× 10)
     0x0D = rpm (raw uint16)
     0x0E = pump_state (0=OFF, 1=ON — 1 byte, no length)
     0x0F = flow_lpm (× 10)

   This is extensible — unknown types are stored as "type_0xNN": raw_value.
"""

import json
import logging
import struct
from datetime import datetime, timezone
from typing import Any

from radios.base import RadioPacket

log = logging.getLogger("parser")

# Binary TLV type → (name, divisor, byte_length)
# byte_length=2 → int16 BE; byte_length=4 → float32 BE; byte_length=1 → uint8
SENSOR_TYPES: dict[int, tuple[str, float, int]] = {
    0x01: ("temperature_c",      10.0,  2),
    0x02: ("humidity_pct",       10.0,  2),
    0x03: ("soil_moisture_pct",  10.0,  2),
    0x04: ("water_level_m",      10.0,  2),
    0x05: ("battery_v",          100.0, 2),
    0x06: ("pressure_hpa",       1.0,   2),
    0x07: ("light_lux",          1.0,   2),
    0x08: ("co2_ppm",            1.0,   2),
    0x09: ("lat",                1.0,   4),  # float32
    0x0A: ("lng",                1.0,   4),  # float32
    0x0B: ("speed_kmh",          10.0,  2),
    0x0C: ("fuel_level_pct",     10.0,  2),
    0x0D: ("rpm",                1.0,   2),
    0x0E: ("pump_on",            1.0,   1),  # boolean
    0x0F: ("flow_lpm",           10.0,  2),
}


def _parse_binary(payload: bytes) -> dict[str, Any]:
    """Decode a compact binary TLV payload into a sensor dict."""
    readings: dict[str, Any] = {}
    i = 0
    while i < len(payload):
        type_code = payload[i]
        i += 1
        spec = SENSOR_TYPES.get(type_code)
        if spec is None:
            # Unknown type — try 2-byte value
            if i + 2 <= len(payload):
                raw = struct.unpack(">H", payload[i:i + 2])[0]
                readings[f"type_0x{type_code:02X}"] = raw
                i += 2
            else:
                break
            continue

        name, divisor, length = spec
        if i + length > len(payload):
            break

        if length == 1:
            raw = payload[i]
            value = bool(raw) if name == "pump_on" else raw
        elif length == 2:
            raw = struct.unpack(">h", payload[i:i + 2])[0]
            value = round(raw / divisor, 2) if divisor != 1.0 else raw
        elif length == 4:
            value = round(struct.unpack(">f", payload[i:i + 4])[0], 6)
        else:
            raw = int.from_bytes(payload[i:i + length], "big")
            value = raw

        readings[name] = value
        i += length

    return readings


def _parse_json(payload: bytes) -> dict[str, Any]:
    """Decode a JSON payload."""
    return json.loads(payload)


def parse_packet(packet: RadioPacket) -> dict[str, Any] | None:
    """Parse a RadioPacket into a sensor-reading dict ready for CSE upload.

    Returns a dict like:
    {
        "node_id": "node-001A",
        "radio": "lora",
        "rssi": -72.5,
        "temperature_c": 25.3,
        "humidity_pct": 65.0,
        "ts": "2026-02-16T10:30:00.123456+00:00"
    }

    Returns None if the payload cannot be decoded.
    """
    # Try JSON first
    readings = None
    try:
        readings = _parse_json(packet.payload)
    except (json.JSONDecodeError, UnicodeDecodeError):
        pass

    # Fall back to binary TLV
    if readings is None:
        try:
            readings = _parse_binary(packet.payload)
        except Exception:
            log.warning("Cannot decode payload from %s (%d bytes)",
                        packet.node_id, len(packet.payload))
            return None

    if not readings:
        return None

    # Add metadata
    readings["node_id"] = packet.node_id
    readings["radio"] = packet.radio
    if packet.rssi is not None:
        readings["rssi"] = packet.rssi
    if packet.snr is not None:
        readings["snr"] = packet.snr
    readings["ts"] = packet.timestamp.isoformat()

    return readings
