"""HaLow predictive maintenance — bogie bearing temp, oil, wheel flats."""

from nodes.shared.simlib import RandomWalk, coin, gauss
from nodes.shared.vertical_node import declare


class Sim:
    def __init__(self):
        self.bearing_temp_left = RandomWalk(start=42.0, lo=20, hi=130, sigma=0.4)
        self.bearing_temp_right = RandomWalk(start=44.0, lo=20, hi=130, sigma=0.4)
        self.gearbox_oil_c = RandomWalk(start=58.0, lo=25, hi=140, sigma=0.6)
        self.wheel_flat_score = RandomWalk(start=0.2, lo=0.0, hi=10.0, sigma=0.02)
        self.km_run = 142_000.0
        self.fault_brewing = False

    def read_all(self):
        # Small chance of starting a fault progression on one bearing
        if not self.fault_brewing and coin(0.003):
            self.fault_brewing = True
        if self.fault_brewing:
            self.bearing_temp_right.value += 0.4
            self.gearbox_oil_c.value += 0.1
            self.wheel_flat_score.value += 0.02

        bl = self.bearing_temp_left.step()
        br = self.bearing_temp_right.step()
        oil = self.gearbox_oil_c.step()
        wfs = self.wheel_flat_score.step()
        self.km_run += 0.5

        # Health score (0..100)
        health = 100.0
        for x, lim in ((bl, 90), (br, 90), (oil, 110)):
            if x > lim:
                health -= (x - lim) * 1.5
        health -= max(0, wfs - 3) * 8
        health = max(0.0, min(100.0, health))

        return {
            "predictive-maintenance": {
                "bearing_left_c": round(bl, 1),
                "bearing_right_c": round(br, 1),
                "gearbox_oil_c": round(oil, 1),
                "wheel_flat_score": round(wfs, 2),
                "km_run": round(self.km_run, 0),
                "health_score": round(health, 1),
                "alarm": health < 60,
                "fault_brewing": self.fault_brewing,
                "sensor": "IR-temp+accel+oil-probe",
            }
        }


def _summary(r):
    p = r["predictive-maintenance"]
    al = " ALARM" if p["alarm"] else ""
    return (f"PdM bl:{p['bearing_left_c']:.0f}°C br:{p['bearing_right_c']:.0f}°C "
            f"oil:{p['gearbox_oil_c']:.0f}°C health:{p['health_score']:.0f}{al}")


NODE = declare(
    node_type="halow-predictive-maintenance",
    radio_type="halow",
    interval=20.0,
    sim_cls=Sim,
    log_prefix="pdm",
    summary_fn=_summary,
)
