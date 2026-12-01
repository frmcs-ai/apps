"""oneM2M HTTP client — talks to the MMT IoT CSE.

Handles AE verification, container creation, and ContentInstance upload
with proper oneM2M headers (X-M2M-Origin, X-M2M-RI, X-M2M-RVI).

The gateway does NOT create the AE — admin creates it on the CSE first.
The gateway verifies the AE exists, then creates node containers under it
and pushes sensor data as ContentInstances.
"""

import json
import logging
import uuid
from typing import Any, Optional

import requests

import config

log = logging.getLogger("onem2m-client")

# oneM2M Response Status Codes
RSC_OK = 2000
RSC_CREATED = 2001
RSC_DELETED = 2002
RSC_UPDATED = 2004
RSC_BAD_REQUEST = 4000
RSC_NOT_FOUND = 4004
RSC_CONFLICT = 4105


class OneM2MClient:
    """HTTP client for the MMT oneM2M CSE."""

    def __init__(self, base_url: str = None, cse_id: str = None,
                 originator: str = None, timeout: float = None):
        self.base_url = (base_url or config.CSE_BASE_URL).rstrip("/")
        self.cse_id = cse_id or config.CSE_ID
        self.originator = originator or config.ORIGINATOR
        self.timeout = timeout or config.HTTP_TIMEOUT
        self._session = requests.Session()
        # Track which containers have been created so we don't re-create
        self._known_containers: set[str] = set()

    # ------------------------------------------------------------------
    # Low-level request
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
        # API key for multi-tenant authentication
        if config.API_KEY:
            h["Authorization"] = f"Bearer {config.API_KEY}"
        return h

    def _url(self, path: str) -> str:
        path = path.strip("/")
        return f"{self.base_url}/{path}"

    def _request(self, method: str, path: str, body: dict = None,
                 ty: int = None) -> tuple[int, Optional[dict]]:
        """Send an HTTP request and return (rsc, response_body)."""
        url = self._url(path)
        headers = self._headers(ty)
        try:
            r = self._session.request(
                method, url,
                json=body,
                headers=headers,
                timeout=self.timeout,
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

    # ------------------------------------------------------------------
    # oneM2M operations
    # ------------------------------------------------------------------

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
            log.info("CSE reachable: %s (ty=%s)", data.get("rn"), data.get("ty"))
            return True
        log.error("CSE not reachable at %s/%s (rsc=%s)", self.base_url, self.cse_id, rsc)
        return False

    def verify_ae(self, ae_name: str = None) -> bool:
        """Verify that the application AE exists on the CSE.

        The AE must be created by admin BEFORE gateways start.
        Gateways are forwarders, not AE creators.
        """
        ae_name = ae_name or config.AE_NAME
        rsc, data = self.retrieve(f"{self.cse_id}/{ae_name}")
        if rsc == RSC_OK:
            log.info("AE found: %s (aei=%s)", ae_name, data.get("aei"))
            return True
        log.error("AE '%s' NOT found on CSE (rsc=%s)", ae_name, rsc)
        log.error("  Admin must create the application first:")
        log.error("    python scripts/create_app.py --name %s", ae_name)
        return False

    def ensure_container(self, path: str, mni: int = 200,
                         labels: list = None) -> bool:
        """Create a container at the given path if it doesn't exist.

        Walks the full path and creates each intermediate container.
        E.g. for "id-in/CSmartAgri/temperature/data", creates:
            id-in/CSmartAgri/temperature
            id-in/CSmartAgri/temperature/data
        """
        path = path.strip("/")
        if path in self._known_containers:
            return True

        # The AE is the first segment after cse_id — skip cse_id and AE name
        parts = path.split("/")
        # parts[0] = cse_id, parts[1] = ae_name, rest = containers
        if len(parts) < 3:
            return True  # Nothing to create, just AE level

        # Walk from cse_id/ae_name/first_container onward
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
                if rsc == RSC_CREATED:
                    log.debug("Container created: %s", sub_path)
            else:
                # Maybe it already exists — try retrieving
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

        # Ensure the container hierarchy exists
        if not self.ensure_container(container_path):
            return False

        body = {
            "ty": 4,
            "con": content,
        }
        rsc, data = self.create(container_path, body, ty=4)
        if rsc == RSC_CREATED:
            log.debug("CIN pushed to %s (ri=%s)", container_path,
                      data.get("ri") if data else "?")
            return True
        log.warning("CIN push failed for %s: rsc=%s", container_path, rsc)
        return False

    def close(self):
        self._session.close()
