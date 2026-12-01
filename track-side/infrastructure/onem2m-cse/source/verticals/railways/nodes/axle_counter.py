"""LoRa axle counter — counts wheelsets, speed, direction, gross weight."""

import random

from nodes.shared.simlib import EventSeries, gauss
from nodes.shared.vertical_node import declare


class Sim:
    def __init__(self):
        self.train = EventSeries(rate_per_step=0.05, min_gap_steps=15)
        self.total_axles = 0
        self.trains_today = 0
        self.last_dir = "UP"
        self.last_speed = 0
        self.last_weight = 0
        self.passing = 0

    def read_all(self):
        new_train = self.train.step()
        if new_train:
            n_cars = random.randint(8, 24)
            axles = n_cars * 4
            self.total_axles += axles
            self.trains_today += 1
            self.last_dir = random.choice(["UP", "DOWN"])
            self.last_speed = random.randint(45, 110)
            self.last_weight = random.randint(800, 3200)
            self.passing = 3

        if self.passing > 0:
            self.passing -= 1

        return {
            "axle-counter": {
                "total_axles": self.total_axles,
                "trains_today": self.trains_today,
                "section_occupied": self.passing > 0,
                "last_train_direction": self.last_dir,
                "last_speed_kmh": self.last_speed,
                "last_gross_tons": self.last_weight,
                "head_proximity_dbm": round(-55 + gauss(0, 2), 1) if self.passing else None,
                "sensor": "wheel-inductive-2x",
            }
        }


def _summary(r):
    c = r["axle-counter"]
    occ = "OCC" if c["section_occupied"] else "FREE"
    return f"axle {occ} trains:{c['trains_today']} last:{c['last_speed_kmh']}km/h {c['last_train_direction']}"


NODE = declare(
    node_type="lora-axle-counter",
    radio_type="lora",
    interval=20.0,
    sim_cls=Sim,
    log_prefix="axle",
    summary_fn=_summary,
)
