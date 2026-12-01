"""Outbound Mcc (CSE↔CSE) registration helper.

A child CSE (typically an ASN-CSE running on TOBA, or a MN-CSE at a
station) registers with a parent CSE (typically the IN-CSE at central
control) by POSTing a ``<remoteCSE>`` (TS-0001 §9.6.4) under the parent's
CSEBase. This module is the small client that performs that handshake.

The parent CSE accepts the create through the same standard CRUD path —
no special endpoint required, because ``REMOTE_CSE`` is now in
``ALLOWED_CHILDREN[CSE_BASE]`` (see ``onem2m/constants.py``).

Usage::

    client = RemoteCseClient(
        parent_url="https://in-cse.control.example",
        parent_cse_base="id-in",
        local_cse_id="id-train-417",
        local_cse_name="ASN-Train-417",
        local_poa=["http://10.0.0.5:8000"],
        origin="id-train-417",
        token=os.environ.get("MMT_CSE_TOKEN"),
    )
    info = client.register()  # returns the created m2m:csr resource
"""

from __future__ import annotations

import json
import logging
import urllib.error
import urllib.request
from dataclasses import dataclass
from typing import Any

log = logging.getLogger("mmt-iot.remote_cse")


@dataclass
class RemoteCseClient:
    parent_url: str           # e.g. https://in-cse.control.example
    parent_cse_base: str      # parent's CSE-ID, e.g. "id-in"
    local_cse_id: str         # this CSE's ID, e.g. "id-train-417"
    local_cse_name: str       # display name registered as rn under parent
    local_poa: list[str]      # this CSE's points of access (URIs)
    origin: str               # X-M2M-Origin (typically local_cse_id)
    token: str | None = None  # optional Bearer token for the parent
    request_reachability: bool = True
    timeout_s: int = 10

    def register(self) -> dict[str, Any]:
        """POST a ``<remoteCSE>`` create under the parent's CSEBase.

        Idempotent against the parent: a 409 Conflict from the parent
        is treated as success (the registration already exists). The
        existing resource is then retrieved via GET and returned.
        """
        body = {
            "m2m:csr": {
                "rn":  self.local_cse_name,
                "cb":  f"/{self.parent_cse_base}",
                "csi": f"/{self.local_cse_id}",
                "rr":  self.request_reachability,
                "poa": list(self.local_poa),
            }
        }
        create_url = self.parent_url.rstrip("/") + "/" + self.parent_cse_base
        rc, payload = self._do(create_url, method="POST", body=body, content_type_ty=16)
        if 200 <= rc < 300:
            log.info("remote_cse: registered with %s as %s", self.parent_url, self.local_cse_name)
            return payload
        if rc == 409:
            log.info("remote_cse: already registered with %s; fetching existing", self.parent_url)
            get_url = create_url + "/" + self.local_cse_name
            rc2, existing = self._do(get_url, method="GET")
            if 200 <= rc2 < 300:
                return existing
            raise RuntimeError(f"remote_cse: GET existing failed rc={rc2}: {existing}")
        raise RuntimeError(f"remote_cse: register failed rc={rc}: {payload}")

    def deregister(self) -> None:
        """DELETE the local CSE's ``<remoteCSE>`` from the parent (best-effort)."""
        url = self.parent_url.rstrip("/") + "/" + self.parent_cse_base + "/" + self.local_cse_name
        try:
            self._do(url, method="DELETE")
        except Exception as e:  # noqa: BLE001
            log.warning("remote_cse: deregister failed: %s", e)

    # ------------------------------------------------------------------

    def _do(self, url: str, *, method: str, body: dict | None = None,
            content_type_ty: int | None = None) -> tuple[int, Any]:
        data = json.dumps(body).encode("utf-8") if body is not None else None
        headers = {
            "Accept": "application/json",
            "X-M2M-Origin": self.origin,
            "X-M2M-RI": f"remcse-{id(self)}-{method}",
            "X-M2M-RVI": "3",
        }
        if data is not None:
            ct = "application/json"
            if content_type_ty is not None:
                ct = f"application/json; ty={content_type_ty}"
            headers["Content-Type"] = ct
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        req = urllib.request.Request(url, data=data, method=method, headers=headers)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout_s) as resp:
                raw = resp.read()
                return resp.getcode(), _safe_json(raw)
        except urllib.error.HTTPError as e:
            return e.code, _safe_json(e.read() or b"")


def _safe_json(raw: bytes) -> Any:
    if not raw:
        return None
    try:
        return json.loads(raw.decode("utf-8"))
    except Exception:
        return raw.decode("utf-8", errors="replace")
