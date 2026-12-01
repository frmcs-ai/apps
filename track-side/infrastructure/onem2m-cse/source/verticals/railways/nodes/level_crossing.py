"""LoRa level-crossing controller — barrier, vehicle detect, audio alarm."""

import random

from nodes.shared.simlib import EventSeries, StateMachine, gauss
from nodes.shared.vertical_node import declare


class Sim:
    def __init__(self):
        self.barrier = StateMachine("UP", {
            "UP":      {"LOWERING": 0.04},
            "LOWERING":{"DOWN": 0.50},
            "DOWN":    {"RAISING": 0.30},
            "RAISING": {"UP": 0.55},
        })
        self.vehicle_event = EventSeries(rate_per_step=0.2, min_gap_steps=1)
        self.vehicle_count = 0
        self.train_audio = False

    def read_all(self):
        st = self.barrier.step()
        v = self.vehicle_event.step()
        if v:
            self.vehicle_count += 1
        # Audio alarm is on while barrier is moving or down
        self.train_audio = st in ("LOWERING", "DOWN", "RAISING")
        approach_signal = "RED" if st != "UP" else "GREEN"

        return {
            "level-crossing": {
                "barrier_state": st,
                "approach_signal": approach_signal,
                "audio_alarm": "ON" if self.train_audio else "OFF",
                "vehicle_waiting": bool(v),
                "vehicles_total": self.vehicle_count,
                "barrier_amps": round(2.4 + gauss(0, 0.1)
                                      + (4.0 if st in ("LOWERING","RAISING") else 0), 2),
                "fault": False,
                "sensor": "loop+limit-sw+amp-clamp",
            }
        }


def _summary(r):
    c = r["level-crossing"]
    return f"crossing barrier:{c['barrier_state']:9s} sig:{c['approach_signal']} vehicles:{c['vehicles_total']}"


NODE = declare(
    node_type="lora-level-crossing",
    radio_type="lora",
    interval=10.0,
    sim_cls=Sim,
    log_prefix="crossing",
    summary_fn=_summary,
)
