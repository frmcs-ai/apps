"""Thin helper that lets a vertical sensor module declare itself in ~30 lines.

Each vertical node file under verticals/<vert>/nodes/ declares a
`SensorSim` class with `read_all() -> dict` and metadata constants
(NODE_TYPE, RADIO_TYPE, INTERVAL_DEFAULT). `build_node(cfg)` wraps these
into a runnable BaseNode without per-file boilerplate.

Example node file:
    from nodes.shared.simlib import Vibration
    from nodes.shared.vertical_node import declare

    class Sim:
        def __init__(self):
            self.vib = Vibration(0.08, 22.0)
        def read_all(self):
            return {"track-vibration": self.vib.step(0.05)}

    NODE = declare(
        node_type="lora-track-monitor",
        radio_type="lora",
        interval=10.0,
        sim_cls=Sim,
        log_prefix="track",
    )
"""

from __future__ import annotations

import logging
from dataclasses import dataclass, field
from typing import Callable

from .base_node import BaseNode


@dataclass
class NodeSpec:
    node_type: str
    radio_type: str
    interval: float
    sim_cls: type
    log_prefix: str
    summary_fn: Callable[[dict], str] | None = None
    extra_meta: dict = field(default_factory=dict)

    def build(self, cfg: dict) -> BaseNode:
        spec = self

        class _N(BaseNode):
            NODE_TYPE = spec.node_type
            RADIO_TYPE = spec.radio_type

            def __init__(self, c):
                # Honor caller-supplied interval first; fall back to spec default
                c.setdefault("interval", spec.interval)
                c.setdefault("radio_type", spec.radio_type)
                super().__init__(c)
                self._log = logging.getLogger(spec.log_prefix)
                self.sim = spec.sim_cls()

            def read_sensors(self):
                readings = self.sim.read_all()
                if spec.summary_fn:
                    try:
                        self._log.info(spec.summary_fn(readings))
                    except Exception:
                        pass
                return readings

        return _N(cfg)


def declare(node_type: str, radio_type: str, interval: float,
            sim_cls: type, log_prefix: str,
            summary_fn: Callable[[dict], str] | None = None,
            **extra) -> NodeSpec:
    """Create a NodeSpec for a vertical sensor module."""
    return NodeSpec(
        node_type=node_type,
        radio_type=radio_type,
        interval=interval,
        sim_cls=sim_cls,
        log_prefix=log_prefix,
        summary_fn=summary_fn,
        extra_meta=extra,
    )
