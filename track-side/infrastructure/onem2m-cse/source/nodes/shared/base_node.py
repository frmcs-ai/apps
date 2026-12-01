"""Base class for all MMT IoT sensor nodes.

Nodes send sensor data to the RPi gateway over HTTP (test mode).
In production, the HTTP transport is replaced by LoRa/HaLow RF.

Flow: Node.read_sensors() -> HTTP POST -> Gateway -> CSE

Subclass and implement `read_sensors()`.
"""

import logging
import signal
import sys
import threading
import time
from abc import ABC, abstractmethod
from datetime import datetime, timezone
from typing import Any

from .gateway_client import GatewayClient

log = logging.getLogger("base-node")


class BaseNode(ABC):
    """Abstract base for sensor node devices.

    Subclasses must define:
        NODE_TYPE:    str       -- e.g. "lora-field-sensor"
        RADIO_TYPE:   str       -- "lora" or "halow"

    And implement:
        read_sensors() -> dict[str, Any]   -- return all sensor readings
    """

    NODE_TYPE: str = "generic"
    RADIO_TYPE: str = "lora"

    def __init__(self, config: dict):
        """
        config keys:
            gateway_url, node_id, radio_type,
            interval (seconds), log_level
        """
        self.config = config
        self.node_id = config["node_id"]
        self.interval = config.get("interval", 10.0)
        self._running = False

        # Setup logging (force=True so it works even from worker threads
        # where basicConfig may already have been called by another node)
        level = getattr(logging, config.get("log_level", "INFO").upper(), logging.INFO)
        logging.basicConfig(
            level=level,
            format=f"%(asctime)s [%(name)-14s] %(levelname)-5s %(message)s",
            datefmt="%H:%M:%S",
            force=True,
        )

        # Gateway client (HTTP transport for testing)
        self.client = GatewayClient(
            gateway_url=config["gateway_url"],
            node_id=self.node_id,
            radio_type=config.get("radio_type", self.RADIO_TYPE),
            timeout=config.get("timeout", 10.0),
        )

    def _setup_signals(self):
        """Handle Ctrl+C gracefully.

        Signal handlers can only be registered from the main thread.
        When nodes run inside worker threads (e.g. run_all_nodes.py),
        the main thread owns Ctrl+C; we just skip registration here.
        """
        if threading.current_thread() is not threading.main_thread():
            return
        def _handler(sig, frame):
            log.info("Shutting down %s...", self.node_id)
            self._running = False
        signal.signal(signal.SIGINT, _handler)
        signal.signal(signal.SIGTERM, _handler)

    @abstractmethod
    def read_sensors(self) -> dict[str, Any]:
        """Read all sensors and return a dict of readings.

        Example return:
            {
                "temperature": {"value": 25.3, "unit": "C"},
                "moisture":    {"value": 68.2, "unit": "%"},
            }

        This entire dict is sent to the gateway as one packet.
        The gateway will forward it to the CSE as a ContentInstance.
        """
        ...

    def _send_readings(self, readings: dict[str, Any]):
        """Send sensor readings to the gateway."""
        ts = datetime.now(timezone.utc).isoformat()
        readings["ts"] = ts
        readings["node_id"] = self.node_id
        readings["node_type"] = self.NODE_TYPE

        if self.client.send(readings):
            log.debug("  -> sent to gateway")
        else:
            log.warning("  x failed to send to gateway")

    def run(self):
        """Main lifecycle: connect to gateway -> loop(read -> send)."""
        self._setup_signals()

        log.info("=" * 60)
        log.info("  MMT IoT Node: %s", self.node_id)
        log.info("  Type: %s", self.NODE_TYPE)
        log.info("  Radio: %s (HTTP test transport)", self.RADIO_TYPE)
        log.info("  Gateway: %s", self.client.gateway_url)
        log.info("  Interval: %.1fs", self.interval)
        log.info("=" * 60)

        # Wait for gateway
        if not self.client.wait_for_gateway(max_retries=20, interval=3.0):
            log.error("Cannot reach gateway. Exiting.")
            return

        log.info("Node running. Sending to gateway every %.1fs. Ctrl+C to stop.", self.interval)
        self._running = True
        cycle = 0

        while self._running:
            try:
                readings = self.read_sensors()
                self._send_readings(readings)
                cycle += 1
                if cycle % 10 == 0:
                    log.info("Cycle %d complete", cycle)
            except Exception as e:
                log.error("Sensor read error: %s", e)

            # Sleep in small increments for responsive shutdown
            waited = 0.0
            while waited < self.interval and self._running:
                time.sleep(min(0.5, self.interval - waited))
                waited += 0.5

        self.client.close()
        log.info("Node %s stopped.", self.node_id)
