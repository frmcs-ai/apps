"""Gateway HTTP client for sensor nodes.

Nodes send their sensor readings to the RPi gateway over HTTP.
The gateway then forwards to the CSE using oneM2M protocol.

In production, this HTTP transport will be replaced by:
  - LoRa RF (SX1276/SX1278)
  - Wi-Fi HaLow (802.11ah) UDP

The gateway HTTP API:
  POST http://gateway:5680/api/v1/node/{node_id}/data
  Body: JSON sensor readings
  Headers:
    X-Radio-Type: lora | halow
"""

import json
import logging
from typing import Any

import requests

log = logging.getLogger("gw-client")


class GatewayClient:
    """HTTP client that sends sensor data to the RPi gateway."""

    def __init__(self, gateway_url: str, node_id: str,
                 radio_type: str = "lora", timeout: float = 10.0):
        self.gateway_url = gateway_url.rstrip("/")
        self.node_id = node_id
        self.radio_type = radio_type
        self.timeout = timeout
        self._session = requests.Session()

    def _endpoint(self) -> str:
        return f"{self.gateway_url}/api/v1/node/{self.node_id}/data"

    def check_gateway(self) -> bool:
        """Verify the gateway is reachable."""
        try:
            r = self._session.get(
                f"{self.gateway_url}/health",
                timeout=self.timeout,
            )
            if r.status_code == 200:
                log.info("Gateway reachable at %s", self.gateway_url)
                return True
        except requests.RequestException:
            pass
        log.error("Gateway not reachable at %s", self.gateway_url)
        return False

    def wait_for_gateway(self, max_retries: int = 30, interval: float = 3.0) -> bool:
        """Wait for gateway to become available."""
        import time
        for attempt in range(1, max_retries + 1):
            if self.check_gateway():
                return True
            log.warning("Gateway not ready (attempt %d/%d), retrying in %.0fs...",
                        attempt, max_retries, interval)
            time.sleep(interval)
        log.error("Gateway not available after %d attempts", max_retries)
        return False

    def send(self, readings: dict[str, Any]) -> bool:
        """Send sensor readings to the gateway.

        Args:
            readings: Dict of sensor data, e.g.:
                {"temperature": {"value": 25.3, "unit": "C"},
                 "moisture": {"value": 68.2, "unit": "%"}}

        The gateway receives this as a RadioPacket and forwards
        to the CSE as ContentInstances under:
            /{cse_id}/{gateway_ae}/{node_id}/data
        """
        headers = {
            "Content-Type": "application/json",
            "X-Radio-Type": self.radio_type,
        }
        try:
            url = self._endpoint()
            r = self._session.post(
                url,
                json=readings,
                headers=headers,
                timeout=self.timeout,
            )
            if r.status_code == 200:
                log.info("-> %s sent OK (%d bytes)", self.node_id, len(json.dumps(readings)))
                return True
            else:
                log.warning("Gateway rejected: %s (HTTP %d) url=%s body=%s",
                            self.node_id, r.status_code, url, r.text[:200])
                return False
        except requests.RequestException as e:
            log.error("Send to gateway failed: %s (url=%s)", e, self._endpoint())
            return False

    def close(self):
        self._session.close()
