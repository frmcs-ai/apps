"""Parse and build oneM2M HTTP binding headers (TS-0009)."""

import re
import uuid
from dataclasses import dataclass, field
from fastapi import Request


@dataclass
class M2MHeaders:
    origin: str = "admin"
    ri: str = field(default_factory=lambda: uuid.uuid4().hex[:12])
    rvi: str = "3"


def parse_request_headers(request: Request) -> M2MHeaders:
    return M2MHeaders(
        origin=request.headers.get("X-M2M-Origin", "admin"),
        ri=request.headers.get("X-M2M-RI", uuid.uuid4().hex[:12]),
        rvi=request.headers.get("X-M2M-RVI", "3"),
    )


def extract_resource_type(request: Request) -> int | None:
    """Extract resource type from Content-Type header: application/json; ty=N"""
    ct = request.headers.get("Content-Type", "")
    m = re.search(r"ty=(\d+)", ct)
    if m:
        return int(m.group(1))
    return None
