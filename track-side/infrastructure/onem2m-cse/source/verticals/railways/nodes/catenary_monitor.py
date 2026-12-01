"""HaLow catenary (overhead line) monitor — voltage, current, tension, wear."""

from nodes.shared.simlib import RandomWalk, clamp, coin, gauss
from nodes.shared.vertical_node import declare


class Sim:
    def __init__(self):
        self.voltage_kv = RandomWalk(start=25.0, lo=21, hi=28, sigma=0.05)
        self.current_a = RandomWalk(start=180.0, lo=0, hi=2200, sigma=12.0)
        self.tension_kn = RandomWalk(start=14.5, lo=11, hi=18, sigma=0.04)
        self.contact_wear_mm = 1.4   # millimetres of wear on contact wire
        self.arc_recent = False

    def read_all(self):
        v = self.voltage_kv.step()
        i = max(0, self.current_a.step())
        t = self.tension_kn.step()
        # Contact wire wears ~ 0.001 mm/step proportional to current
        self.contact_wear_mm += i * 0.0000008
        # Arc detection (rare)
        arc = coin(0.001)
        return {
            "catenary": {
                "voltage_kv": round(v, 2),
                "current_a": round(i, 1),
                "tension_kn": round(t, 2),
                "contact_wear_mm": round(self.contact_wear_mm, 3),
                "wear_pct": round(clamp(self.contact_wear_mm / 6.0, 0, 1) * 100, 1),
                "arc_event": bool(arc),
                "icing_risk": gauss(0, 1) > 1.8,
                "sensor": "PT-CT+laser-distance",
            }
        }


def _summary(r):
    c = r["catenary"]
    arc = " ARC" if c["arc_event"] else ""
    return (f"catenary V:{c['voltage_kv']:.1f}kV I:{c['current_a']:.0f}A "
            f"wear:{c['wear_pct']:.1f}%{arc}")


NODE = declare(
    node_type="halow-catenary-monitor",
    radio_type="halow",
    interval=15.0,
    sim_cls=Sim,
    log_prefix="catenary",
    summary_fn=_summary,
)
