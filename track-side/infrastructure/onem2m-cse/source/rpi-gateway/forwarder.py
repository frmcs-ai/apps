"""Data forwarder — drains the packet queue and pushes to CSE via HTTP.

Runs in its own thread. Reads parsed sensor dicts from a queue and:
  1. Splits each node reading into individual sensor CINs
  2. POSTs each sensor CIN to its own container on the CSE

Sensor-centric resource tree:
    /{cse_id}/{ae_name}/{sensor_type}/data/{cin}

    E.g.:  /id-in/CSmartAgri/temperature/data/cin_...
           /id-in/CSmartAgri/soil-moisture/data/cin_...
           /id-in/CSmartAgri/water-level/data/cin_...

The node_id and gateway_id are metadata INSIDE each CIN, not in the
resource tree path. The application cares about sensor types, not which
physical device or gateway produced the data.

Handles CSE being temporarily unreachable by buffering and retrying.
"""

import json
import logging
import threading
import time
from datetime import datetime, timezone
from queue import Empty, Queue
from typing import Any

import config
from onem2m_client import OneM2MClient

log = logging.getLogger("forwarder")

# -----------------------------------------------------------------------
# Sensor-type mapping: keys in the node reading → CSE container name
# -----------------------------------------------------------------------
# Each key in the node's read_all() dict becomes a container under the AE.
# This map normalises key names to cleaner container names.
SENSOR_CONTAINER_MAP = {
    # Field sensor
    "temperature":      "temperature",
    "moisture":         "soil-moisture",
    "light":            "light",
    "npk":              "npk",
    # Borewell
    "water-level":      "water-level",
    "motor":            "pump-motor",
    "flow":             "water-flow",
    "tank":             "tank-level",
    # Drone
    "gps":              "drone-gps",
    "battery":          "drone-battery",
    "spray":            "drone-spray",
    "mission":          "drone-mission",
    # Camera
    "camera":           "camera-status",
    "environment":      "camera-environment",
    "capture":          "camera-capture",
    "motion":           "motion-detection",
    "power":            "camera-power",
    "network":          "camera-network",
}

# Keys in the node reading that are metadata, not sensor data
_META_KEYS = {"node_id", "node_type", "ts", "radio", "rssi", "snr", "gateway"}


class DataForwarder:
    """Queue-draining forwarder that pushes sensor data to the CSE."""

    def __init__(self, data_queue: Queue, client: OneM2MClient):
        self._queue = data_queue
        self._client = client
        self._running = False
        self._thread: threading.Thread = None

        # Retry buffer for when CSE is unreachable
        self._retry_buffer: list[dict] = []

    # ------------------------------------------------------------------
    # Path mapping: sensor type → CSE container path
    # ------------------------------------------------------------------

    def _sensor_container_path(self, sensor_name: str) -> str:
        """Map a sensor type to a CSE container path.

        Pattern: {cse_id}/{ae_name}/{sensor_container}/data
        E.g.:    id-in/CSmartAgri/temperature/data
                 id-in/CSmartAgri/water-level/data
        """
        container = SENSOR_CONTAINER_MAP.get(sensor_name, sensor_name)
        return f"{config.CSE_ID}/{config.AE_NAME}/{container}/data"

    # ------------------------------------------------------------------
    # Build per-sensor CIN content with metadata
    # ------------------------------------------------------------------

    def _build_sensor_cin(self, sensor_name: str, sensor_data: Any,
                          reading: dict[str, Any]) -> dict[str, Any]:
        """Build a CIN content dict for one sensor.

        Wraps the sensor data with metadata (node, gateway, timestamp)
        so the application knows the origin of each reading.
        """
        cin = {
            "sensor": sensor_name,
            "data": sensor_data,
            # Metadata — who sent it, through which gateway
            "node_id": reading.get("node_id", "unknown"),
            "node_type": reading.get("node_type", "unknown"),
            "gateway": config.GATEWAY_ID,
            "ts": reading.get("ts", datetime.now(timezone.utc).isoformat()),
        }
        # Include radio metadata if present
        if "radio" in reading:
            cin["radio"] = reading["radio"]
        if "rssi" in reading:
            cin["rssi"] = reading["rssi"]
        if "snr" in reading:
            cin["snr"] = reading["snr"]
        return cin

    # ------------------------------------------------------------------
    # Forward one node reading → multiple sensor CINs
    # ------------------------------------------------------------------

    def _forward_one(self, reading: dict[str, Any]) -> bool:
        """Split a node reading into per-sensor CINs and push each to CSE.

        A single node reading like:
            { "temperature": {...}, "moisture": {...}, "node_id": "field-sensor-01", ... }

        Becomes multiple CINs:
            /id-in/CSmartAgri/temperature/data  ← { sensor, data, node_id, gateway, ts }
            /id-in/CSmartAgri/soil-moisture/data ← { sensor, data, node_id, gateway, ts }
        """
        node_id = reading.get("node_id", "unknown")
        all_ok = True

        # Iterate sensor keys (skip metadata keys)
        sensor_count = 0
        for key, value in reading.items():
            if key in _META_KEYS:
                continue
            if value is None:
                continue  # sensor disabled

            # Build per-sensor CIN content
            cin_content = self._build_sensor_cin(key, value, reading)
            container_path = self._sensor_container_path(key)

            ok = self._client.push_cin(container_path, cin_content)
            if ok:
                sensor_count += 1
            else:
                all_ok = False

        if sensor_count > 0:
            log.debug("Forwarded %d sensors from %s", sensor_count, node_id)

        return all_ok

    # ------------------------------------------------------------------
    # Retry buffer
    # ------------------------------------------------------------------

    def _flush_retry_buffer(self):
        """Attempt to re-send buffered readings."""
        if not self._retry_buffer:
            return
        remaining = []
        for reading in self._retry_buffer:
            if not self._forward_one(reading):
                remaining.append(reading)
                break  # CSE still down, stop trying
        self._retry_buffer = remaining
        if remaining:
            log.debug("%d readings still in retry buffer", len(remaining))

    # ------------------------------------------------------------------
    # Main loop
    # ------------------------------------------------------------------

    def _run(self):
        log.info("Data forwarder started (queue=%d, retry_interval=%.1fs)",
                 config.FORWARD_QUEUE_SIZE, config.FORWARD_RETRY_INTERVAL)

        while self._running:
            # First, try to flush any buffered retries
            self._flush_retry_buffer()

            # Drain up to BATCH_SIZE items from the queue
            batch: list[dict] = []
            for _ in range(config.FORWARD_BATCH_SIZE):
                try:
                    reading = self._queue.get(timeout=1.0)
                    batch.append(reading)
                except Empty:
                    break

            for reading in batch:
                node = reading.get("node_id", "?")
                if self._forward_one(reading):
                    log.debug("Forwarded: node=%s", node)
                else:
                    log.warning("CSE unreachable, buffering reading from %s", node)
                    self._retry_buffer.append(reading)
                    # Don't overwhelm a down server
                    if len(self._retry_buffer) > config.FORWARD_QUEUE_SIZE:
                        dropped = self._retry_buffer.pop(0)
                        log.warning("Retry buffer full, dropped oldest from %s",
                                    dropped.get("node_id", "?"))

            # If queue was empty and no retries, sleep briefly
            if not batch and not self._retry_buffer:
                time.sleep(0.1)

    def start(self):
        self._running = True
        self._thread = threading.Thread(target=self._run, daemon=True,
                                        name="forwarder")
        self._thread.start()

    def stop(self):
        self._running = False
        if self._thread:
            self._thread.join(timeout=5)
        log.info("Data forwarder stopped (retry_buffer=%d)",
                 len(self._retry_buffer))
