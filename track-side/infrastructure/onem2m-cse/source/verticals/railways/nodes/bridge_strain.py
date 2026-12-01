"""LoRa bridge strain gauge cluster — strain, tilt, displacement, temp."""

from nodes.shared.simlib import EventSeries, RandomWalk, gauss
from nodes.shared.vertical_node import declare


class Sim:
    def __init__(self):
        self.strain_a = RandomWalk(start=180.0, lo=50, hi=1500, sigma=2.5)
        self.strain_b = RandomWalk(start=210.0, lo=50, hi=1500, sigma=2.5)
        self.strain_c = RandomWalk(start=165.0, lo=50, hi=1500, sigma=2.5)
        self.tilt = RandomWalk(start=0.02, lo=-1.5, hi=1.5, sigma=0.01)
        self.disp_mm = RandomWalk(start=0.0, lo=-12, hi=12, sigma=0.04)
        self.train = EventSeries(rate_per_step=0.08, min_gap_steps=8)
        self._in_pass = 0

    def read_all(self):
        passing = self.train.step() or self._in_pass > 0
        if passing:
            if self._in_pass == 0:
                self._in_pass = 3
            self._in_pass -= 1
            self.strain_a.value += gauss(120, 30)
            self.strain_b.value += gauss(140, 30)
            self.strain_c.value += gauss(110, 30)
            self.disp_mm.value += gauss(2, 0.5)
        else:
            # Relax back
            for s in (self.strain_a, self.strain_b, self.strain_c):
                s.value *= 0.95
                s.value += s.value * 0  # noop

        return {
            "bridge-strain": {
                "strain_a_µε": round(self.strain_a.step(), 0),
                "strain_b_µε": round(self.strain_b.step(), 0),
                "strain_c_µε": round(self.strain_c.step(), 0),
                "tilt_deg": round(self.tilt.step(), 3),
                "displacement_mm": round(self.disp_mm.step(), 2),
                "deck_temp_c": round(22.0 + gauss(0, 0.5), 1),
                "train_load": bool(passing),
                "sensor": "SG-RS485-cluster",
            }
        }


def _summary(r):
    b = r["bridge-strain"]
    load = "LOAD" if b["train_load"] else "idle"
    return (f"bridge {load} a:{b['strain_a_µε']:.0f}µε b:{b['strain_b_µε']:.0f}µε "
            f"disp:{b['displacement_mm']:.2f}mm")


NODE = declare(
    node_type="lora-bridge-strain",
    radio_type="lora",
    interval=30.0,
    sim_cls=Sim,
    log_prefix="bridge",
    summary_fn=_summary,
)
