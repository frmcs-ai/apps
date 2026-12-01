"""LoRa Borewell Node -- Main Entry Point.

Simulates a LoRa-connected borewell monitoring and control system:
  - Ultrasonic water level sensor
  - Pump motor relay control (auto ON/OFF based on thresholds)
  - Flow meter (liters per minute)
  - Overhead tank level monitoring

Flow: sensors -> HTTP POST -> gateway:5680 -> CSE

Usage:
    cd nodes/lora-borewell
    python run_node.py
    python run_node.py --node-id borewell-02 --interval 10
"""

import argparse
import sys
import os

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
sys.path.insert(0, os.path.dirname(__file__))

import config
from sensors import BorewellSystem
from shared.base_node import BaseNode


class BorewellNode(BaseNode):
    """LoRa borewell node: water level + pump + flow + tank."""

    NODE_TYPE = "lora-borewell"
    RADIO_TYPE = "lora"

    def __init__(self, cfg: dict):
        super().__init__(cfg)
        self.borewell = BorewellSystem()
        self._last_time = None

    def read_sensors(self) -> dict:
        import time
        now = time.time()
        dt = self.interval if self._last_time is None else (now - self._last_time)
        self._last_time = now

        readings = self.borewell.read_all(dt)

        wl = readings["water-level"]
        m = readings["motor"]
        f = readings["flow"]
        t = readings["tank"]
        pump_icon = "ON " if m["state"] == "ON" else "OFF"
        print(f"  [borewell] pump:{pump_icon} | water:{wl['depth_m']}m({wl['percent']}%) | "
              f"flow:{f['rate_lpm']}lpm | tank:{t['level_pct']}%", flush=True)
        return readings


def main():
    parser = argparse.ArgumentParser(description="LoRa Borewell Node")
    parser.add_argument("--node-id", default=config.NODE_ID)
    parser.add_argument("--gateway-url", default=os.getenv("GATEWAY_URL", "http://localhost:5680"))
    parser.add_argument("--interval", type=float, default=config.INTERVAL)
    parser.add_argument("--log-level", default=config.LOG_LEVEL)
    args = parser.parse_args()

    cfg = {
        "node_id": args.node_id,
        "gateway_url": args.gateway_url,
        "interval": args.interval,
        "log_level": args.log_level,
    }

    node = BorewellNode(cfg)
    node.run()


if __name__ == "__main__":
    main()
