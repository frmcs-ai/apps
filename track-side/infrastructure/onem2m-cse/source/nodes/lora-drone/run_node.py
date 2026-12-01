"""LoRa Drone Node -- Main Entry Point.

Simulates an agricultural spray drone connected via LoRa.
Reports GPS telemetry, battery status, spray tank level,
and mission progress to the RPi gateway over HTTP.

The drone runs autonomous spray missions in a lawn-mower pattern:
  IDLE -> PRE_FLIGHT -> TAKEOFF -> SPRAYING -> RTL -> LANDING -> IDLE

Flow: sensors -> HTTP POST -> gateway:5680 -> CSE

Usage:
    cd nodes/lora-drone
    python run_node.py
    python run_node.py --node-id drone-02 --interval 3
"""

import argparse
import sys
import os

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
sys.path.insert(0, os.path.dirname(__file__))

import config
from sensors import DroneTelemetry
from shared.base_node import BaseNode


class DroneNode(BaseNode):
    """LoRa drone node: GPS + battery + spray + mission."""

    NODE_TYPE = "lora-drone"
    RADIO_TYPE = "lora"

    def __init__(self, cfg: dict):
        super().__init__(cfg)
        self.drone = DroneTelemetry()
        self._last_time = None

    def read_sensors(self) -> dict:
        import time
        now = time.time()
        dt = self.interval if self._last_time is None else (now - self._last_time)
        self._last_time = now

        readings = self.drone.read_all(dt)

        g = readings["gps"]
        b = readings["battery"]
        s = readings["spray"]
        m = readings["mission"]

        print(f"  [drone] {m['state']:12s} | "
              f"alt:{g['altitude_m']}m spd:{g['speed_ms']}m/s | "
              f"bat:{b['percent']}% | "
              f"tank:{s['tank_percent']}% | "
              f"mission:{m['progress_pct']}%", flush=True)
        return readings


def main():
    parser = argparse.ArgumentParser(description="LoRa Spray Drone Node")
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

    node = DroneNode(cfg)
    node.run()


if __name__ == "__main__":
    main()
