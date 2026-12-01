"""Lightweight oneM2M HTTP client for sensor nodes.

Sends data directly to the CSE over REST (HTTP).
In production, this will be replaced by LoRa/HaLow RF transport
where the rpi-gateway acts as the intermediary.

Usage:
    client = NodeClient(base_url, cse_id, api_key=key)
    client.register_ae("field-sensor-01", labels=["lora", "agriculture"])
    client.ensure_container("id-in/field-sensor-01/sensors/temperature/data")
    client.push_cin("id-in/field-sensor-01/sensors/temperature/data", {"value": 25.3})
"""

import json
import logging
import uuid
from typing import Any, Optional

import requests

log = logging.getLogger("node-client")

# oneM2M Response Status Codes
RSC_OK = 2000
RSC_CREATED = 2001
RSC_DELETED = 2002
RSC_UPDATED = 2004
RSC_BAD_REQUEST = 4000
RSC_NOT_FOUND = 4004
RSC_CONFLICT = 4105


class NodeClient:
    """HTTP client for sensor nodes talking to the MMT oneM2M CSE."""

    def __init__(self, base_url: str, cse_id: str, originator: str,
                 api_key: str = "", timeout: float = 10.0):
        self.base_url = base_url.rstrip("/")
        self.cse_id = cse_id
        self.originator = originator
        self.api_key = api_key
        self.timeout = timeout
        self._session = requests.Session()
        self._known_containers: set[str] = set()

    # ------------------------------------------------------------------
    # Low-level
    # ------------------------------------------------------------------

    def _headers(self, ty: int = None) -> dict:
        h = {
            "X-M2M-Origin": self.originator,
            "X-M2M-RI": uuid.uuid4().hex[:12],
            "X-M2M-RVI": "3",
        }
        ct = "application/json"
        if ty is not None:
            ct += f"; ty={ty}"
        h["Content-Type"] = ct
        if self.api_key:
            h["Authorization"] = f"Bearer {self.api_key}"
        return h

    def _url(self, path: str) -> str:
        return f"{self.base_url}/{path.strip('/')}"

    def _request(self, method: str, path: str, body: dict = None,
                 ty: int = None) -> tuple[int, Optional[dict]]:
        url = self._url(path)
        headers = self._headers(ty)
        try:
            r = self._session.request(
                method, url, json=body,
                headers=headers, timeout=self.timeout,
            )
            rsc = int(r.headers.get("X-M2M-RSC", 0))
            try:
                data = r.json()
            except (ValueError, requests.exceptions.JSONDecodeError):
                data = None
            return rsc, data
        except requests.RequestException as e:
            log.error("HTTP %s %s failed: %s", method, url, e)
            return 0, None

    def retrieve(self, path: str) -> tuple[int, Optional[dict]]:
        return self._request("GET", path)

    def create(self, parent_path: str, body: dict,
               ty: int = None) -> tuple[int, Optional[dict]]:
        ty = ty or body.get("ty")
        return self._request("POST", parent_path, body, ty=ty)

    def update(self, path: str, body: dict) -> tuple[int, Optional[dict]]:
        return self._request("PUT", path, body)

    def delete(self, path: str) -> tuple[int, Optional[dict]]:
        return self._request("DELETE", path)

    # ------------------------------------------------------------------
    # High-level helpers
    # ------------------------------------------------------------------

    def check_cse(self) -> bool:
        """Verify the CSE is reachable."""
        rsc, data = self.retrieve(self.cse_id)
        if rsc == RSC_OK and data:
            log.info("CSE reachable: %s", data.get("rn"))
            return True
        log.error("CSE not reachable at %s/%s (rsc=%s)", self.base_url, self.cse_id, rsc)
        return False

    def wait_for_cse(self, max_retries: int = 30, interval: float = 5.0) -> bool:
        """Wait for CSE to become available."""
        import time
        for attempt in range(1, max_retries + 1):
            if self.check_cse():
                return True
            log.warning("CSE not ready (attempt %d/%d), retrying in %.0fs...",
                        attempt, max_retries, interval)
            time.sleep(interval)
        log.error("CSE not available after %d attempts", max_retries)
        return False

    def register_ae(self, ae_name: str, api: str = "N.com.makemytechnology.node",
                    labels: list = None) -> bool:
        """Register this node as an Application Entity on the CSE."""
        # Check if already registered
        rsc, data = self.retrieve(f"{self.cse_id}/{ae_name}")
        if rsc == RSC_OK:
            log.info("AE already registered: %s (aei=%s)", ae_name, data.get("aei"))
            return True

        body = {
            "ty": 2,
            "rn": ae_name,
            "api": api,
            "rr": True,
            "lbl": labels or [],
        }
        rsc, data = self.create(self.cse_id, body, ty=2)
        if rsc == RSC_CREATED:
            log.info("AE registered: %s (aei=%s)", ae_name, data.get("aei"))
            return True
        if rsc == RSC_CONFLICT:
            log.info("AE already exists: %s", ae_name)
            return True
        log.error("AE registration failed: rsc=%s data=%s", rsc, data)
        return False

    def ensure_container(self, path: str, mni: int = 200,
                         labels: list = None) -> bool:
        """Walk the path and create each missing container."""
        path = path.strip("/")
        if path in self._known_containers:
            return True

        parts = path.split("/")
        # parts[0] = cse_id, parts[1] = ae_name, rest = containers
        if len(parts) < 3:
            return True

        for i in range(2, len(parts)):
            sub_path = "/".join(parts[:i + 1])
            if sub_path in self._known_containers:
                continue

            parent = "/".join(parts[:i])
            rn = parts[i]
            body = {"ty": 3, "rn": rn, "mni": mni}
            if labels and i == len(parts) - 1:
                body["lbl"] = labels

            rsc, _ = self.create(parent, body, ty=3)
            if rsc in (RSC_CREATED, RSC_CONFLICT):
                self._known_containers.add(sub_path)
            else:
                rsc2, _ = self.retrieve(sub_path)
                if rsc2 == RSC_OK:
                    self._known_containers.add(sub_path)
                else:
                    log.error("Cannot ensure container %s: rsc=%s", sub_path, rsc)
                    return False

        self._known_containers.add(path)
        return True

    def push_cin(self, container_path: str, content: Any) -> bool:
        """Push a ContentInstance (sensor reading) to a container."""
        container_path = container_path.strip("/")
        if not self.ensure_container(container_path):
            return False

        body = {"ty": 4, "con": content}
        rsc, data = self.create(container_path, body, ty=4)
        if rsc == RSC_CREATED:
            log.debug("CIN pushed to %s", container_path)
            return True
        log.warning("CIN push failed for %s: rsc=%s", container_path, rsc)
        return False

    def close(self):
        self._session.close()
