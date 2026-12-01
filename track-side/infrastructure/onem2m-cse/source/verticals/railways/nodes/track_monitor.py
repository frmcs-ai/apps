"""LoRa track-side monitor — rail vibration, strain, tilt, rail temp.

Sees a train pass every ~5 minutes (in sim); spikes occur during pass.
"""

import random

from nodes.shared.simlib import (EventSeries, RandomWalk, Vibration, clamp,
                                 coin, gauss)
from nodes.shared.vertical_node import declare


class Sim:
    def __init__(self):
        self.vib = Vibration(base_rms_g=0.04, base_freq_hz=22.0)
        self.rail_temp = RandomWalk(start=24.0, lo=-15, hi=68, sigma=0.4)
        self.strain = RandomWalk(start=120.0, lo=20, hi=900, sigma=2.0)
        self.tilt = RandomWalk(start=0.05, lo=-2.0, hi=2.0, sigma=0.02)
        # Train pass event ~ every 5min @ 30s ticks → p=0.1
        self.train = EventSeries(rate_per_step=0.1, min_gap_steps=6)
        self._in_pass = 0

    def read_all(self):
        train_passing = self.train.step() or self._in_pass > 0
        if train_passing:
            if self._in_pass == 0:
                self._in_pass = random.randint(2, 5)  # ticks of activity
            self._in_pass -= 1

        v = self.vib.step(spike_probability=0.6 if train_passing else 0.005)
        # Train pass: strain spikes, tilt jiggles
        if train_passing:
            self.strain.value += random.uniform(150, 400)
            self.tilt.value += gauss(0, 0.4)

        return {
            "track-vibration": {
                **v,
                "rail_temp_c": round(self.rail_temp.step(), 1),
                "strain_microstrain": round(self.strain.step(), 0),
                "tilt_deg": round(self.tilt.step(), 3),
                "train_passing": bool(train_passing),
                "sensor": "ADXL355+SG-RS485",
            }
        }


def _summary(r):
    v = r["track-vibration"]
    return (f"track rms:{v['rms_g']:.3f}g peak:{v['peak_g']:.2f}g "
            f"strain:{v['strain_microstrain']:.0f}µε temp:{v['rail_temp_c']:.1f}°C "
            f"{'TRAIN' if v['train_passing'] else ''}")


NODE = declare(
    node_type="lora-track-monitor",
    radio_type="lora",
    interval=30.0,
    sim_cls=Sim,
    log_prefix="track",
    summary_fn=_summary,
)
