"""LoRa signal-light health — lamp current, temperature, fault detect."""

import random

from nodes.shared.simlib import RandomWalk, StateMachine, clamp, coin, gauss
from nodes.shared.vertical_node import declare


class Sim:
    def __init__(self):
        self.sig = StateMachine("GREEN", {
            "GREEN":  {"YELLOW": 0.05},
            "YELLOW": {"RED": 0.6},
            "RED":    {"GREEN": 0.10},
        })
        self.lamp_temp = RandomWalk(start=42.0, lo=15, hi=95, sigma=0.5)
        self.lamp_hours = random.uniform(2000, 14000)
        self.fault = False

    def read_all(self):
        aspect = self.sig.step()
        # Hot when lit; cooler when standby
        lit = aspect in ("GREEN", "YELLOW", "RED")
        target = 55 if lit else 25
        self.lamp_temp.value += (target - self.lamp_temp.value) * 0.2
        temp = self.lamp_temp.step()
        # Current draw depends on aspect
        nominal = {"GREEN": 0.62, "YELLOW": 0.61, "RED": 0.65}[aspect]
        current = clamp(nominal + gauss(0, 0.02), 0, 1.2)

        # Lamp ageing → small chance of fault
        self.lamp_hours += 0.01
        if not self.fault and coin(0.0005):
            self.fault = True
            current *= 0.05

        return {
            "signal-light": {
                "aspect": aspect,
                "current_a": round(current, 3),
                "voltage_v": round(110.0 + gauss(0, 0.4), 1),
                "lamp_temp_c": round(temp, 1),
                "lamp_hours": round(self.lamp_hours, 1),
                "fault": self.fault,
                "sensor": "LED-driver+thermocouple",
            }
        }


def _summary(r):
    s = r["signal-light"]
    flag = " FAULT" if s["fault"] else ""
    return f"signal {s['aspect']:6s} I:{s['current_a']:.2f}A T:{s['lamp_temp_c']:.0f}°C{flag}"


NODE = declare(
    node_type="lora-signal-light",
    radio_type="lora",
    interval=20.0,
    sim_cls=Sim,
    log_prefix="signal",
    summary_fn=_summary,
)
