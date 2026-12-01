"""LoRa Field Sensor Node -- Main Entry Point.

Simulates a LoRa-connected multi-sensor agriculture device that reads
temperature, soil moisture, ambient light, and NPK nutrients, then
sends readings to the RPi gateway over HTTP (replacing RF for testing).

Flow: sensors -> HTTP POST -> gateway:5680 -> CSE

Usage:
    cd nodes/lora-field-sensor
    python run_node.py
    python run_node.py --node-id field-sensor-02 --interval 5
    python run_node.py --gateway-url http://192.168.1.100:5680
"""

import argparse
import sys
import os

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
sys.path.insert(0, os.path.dirname(__file__))

import config
from sensors import FieldSensors
from shared.base_node import BaseNode


class FieldSensorNode(BaseNode):
    """LoRa field sensor: temperature + moisture + light + NPK."""

    NODE_TYPE = "lora-field-sensor"
    RADIO_TYPE = "lora"

    def __init__(self, cfg: dict):
        super().__init__(cfg)
        self.sensors = FieldSensors()

    def read_sensors(self) -> dict:
        readings = self.sensors.read_all()
        # Log summary line
        parts = []
        for name, val in readings.items():
            if val is None:
                continue
            if name == "npk":
                parts.append(f"N:{val['nitrogen']} P:{val['phosphorus']} K:{val['potassium']}")
            elif name == "light":
                parts.append(f"light:{val['value']:.0f}lux")
            else:
                parts.append(f"{name}:{val['value']}{val.get('unit', '')}")
        print(f"  [field] {' | '.join(parts)}", flush=True)
        return readings


def main():
    parser = argparse.ArgumentParser(description="LoRa Field Sensor Node")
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

    node = FieldSensorNode(cfg)
    node.run()


if __name__ == "__main__":
    main()
