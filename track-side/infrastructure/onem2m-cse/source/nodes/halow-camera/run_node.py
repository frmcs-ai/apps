"""Wi-Fi HaLow Camera Node -- Main Entry Point.

Simulates an 802.11ah (Wi-Fi HaLow) connected surveillance camera
for agricultural monitoring. Reports camera status, image captures,
motion detection, environment data, and power/network telemetry
to the RPi gateway over HTTP (replacing HaLow UDP for testing).

Flow: sensors -> HTTP POST -> gateway:5680 -> CSE

Usage:
    cd nodes/halow-camera
    python run_node.py
    python run_node.py --node-id camera-02 --interval 15
"""

import argparse
import sys
import os

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
sys.path.insert(0, os.path.dirname(__file__))

import config
from sensors import CameraSystem
from shared.base_node import BaseNode


class CameraNode(BaseNode):
    """Wi-Fi HaLow camera node: camera + env + motion + power + network."""

    NODE_TYPE = "halow-camera"
    RADIO_TYPE = "halow"

    def __init__(self, cfg: dict):
        super().__init__(cfg)
        self.camera = CameraSystem()
        self._last_time = None

    def read_sensors(self) -> dict:
        import time
        now = time.time()
        dt = self.interval if self._last_time is None else (now - self._last_time)
        self._last_time = now

        readings = self.camera.read_all(dt)

        c = readings["camera"]
        e = readings["environment"]
        m = readings["motion"]
        p = readings["power"]
        n = readings["network"]

        ir_mode = "IR" if c["ir_active"] else "DAY"
        motion_flag = "!" if m["detected"] else " "

        print(f"  [camera] {ir_mode} cam:{'REC' if c['recording'] else 'OFF'} | "
              f"temp:{e['temperature_c']}C hum:{e['humidity_pct']}% | "
              f"{motion_flag}motion:{m['type']:10s} | "
              f"bat:{p['battery_pct']}% solar:{'ON' if p['solar_generating'] else 'OFF'} | "
              f"rssi:{n['rssi_dbm']}dBm", flush=True)
        return readings


def main():
    parser = argparse.ArgumentParser(description="Wi-Fi HaLow Camera Node")
    parser.add_argument("--node-id", default=config.NODE_ID)
    parser.add_argument("--gateway-url", default=os.getenv("GATEWAY_URL", "http://localhost:5680"))
    parser.add_argument("--interval", type=float, default=config.INTERVAL)
    parser.add_argument("--log-level", default=config.LOG_LEVEL)
    args = parser.parse_args()

    cfg = {
        "node_id": args.node_id,
        "gateway_url": args.gateway_url,
        "radio_type": "halow",
        "interval": args.interval,
        "log_level": args.log_level,
    }

    node = CameraNode(cfg)
    node.run()


if __name__ == "__main__":
    main()
