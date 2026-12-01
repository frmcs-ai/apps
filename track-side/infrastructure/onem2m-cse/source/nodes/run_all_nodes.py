"""Run all Smart Agriculture sensor nodes simultaneously.

Launches all 4 node types in separate threads, each sending data
to the RPi gateway over HTTP. The gateway forwards to the CSE.

Flow: nodes -> HTTP POST -> gateway:5680 -> CSE:8000

Usage:
    cd nodes
    python run_all_nodes.py
    python run_all_nodes.py --gateway-url http://localhost:5680
"""

import argparse
import importlib.util
import logging
import os
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(__file__))


def _win_terminate_batch():
    """Exit on Windows without the 'Terminate batch job (Y/N)?' prompt.

    Sends CTRL_BREAK_EVENT to the process group.  CMD terminates a batch
    immediately on CTRL_BREAK (unlike CTRL_C which always prompts).
    """
    if sys.platform != "win32":
        return
    import ctypes
    kernel32 = ctypes.windll.kernel32
    kernel32.SetConsoleCtrlHandler(None, 1)   # ignore events for this process
    kernel32.GenerateConsoleCtrlEvent(1, 0)   # 1 = CTRL_BREAK_EVENT
    os._exit(0)


def _load_sensors(subdir, module_name):
    """Dynamically load a sensors module from a node subdirectory.

    Each node's sensors.py does ``import config`` expecting its own
    local config.py.  We load the node-specific config first under a
    unique name, then temporarily alias it as ``config`` in
    sys.modules so that ``import config`` inside sensors.py resolves
    to the correct file.
    """
    base = os.path.dirname(__file__)
    node_dir = os.path.join(base, subdir)

    # 1. Load node-specific config.py under a unique module name
    cfg_path = os.path.join(node_dir, "config.py")
    cfg_mod_name = f"_nodeconfig_{subdir.replace('-', '_')}"
    cfg_spec = importlib.util.spec_from_file_location(cfg_mod_name, cfg_path)
    cfg_mod = importlib.util.module_from_spec(cfg_spec)
    cfg_spec.loader.exec_module(cfg_mod)
    sys.modules[cfg_mod_name] = cfg_mod

    # 2. Temporarily alias as "config" so sensors.py's `import config` works
    old_config = sys.modules.get("config")
    sys.modules["config"] = cfg_mod

    # 3. Load sensors.py
    sensors_path = os.path.join(node_dir, "sensors.py")
    spec = importlib.util.spec_from_file_location(module_name, sensors_path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)

    # 4. Restore previous "config" entry (or remove it)
    if old_config is not None:
        sys.modules["config"] = old_config
    else:
        sys.modules.pop("config", None)

    return mod


def run_field_sensor(cfg):
    sensors_mod = _load_sensors("lora-field-sensor", "field_sensors")
    from shared.base_node import BaseNode

    class Node(BaseNode):
        NODE_TYPE = "lora-field-sensor"
        RADIO_TYPE = "lora"
        def __init__(self, c):
            super().__init__(c)
            self.sensors = sensors_mod.FieldSensors()
        def read_sensors(self):
            r = self.sensors.read_all()
            parts = []
            for n, v in r.items():
                if v is None: continue
                if n == "npk": parts.append(f"N:{v['nitrogen']} P:{v['phosphorus']} K:{v['potassium']}")
                elif n == "light": parts.append(f"light:{v['value']:.0f}lux")
                else: parts.append(f"{n}:{v['value']}{v.get('unit','')}")
            print(f"  [field] {' | '.join(parts)}", flush=True)
            return r

    Node(cfg).run()


def run_borewell(cfg):
    sensors_mod = _load_sensors("lora-borewell", "borewell_sensors")
    from shared.base_node import BaseNode

    class Node(BaseNode):
        NODE_TYPE = "lora-borewell"
        RADIO_TYPE = "lora"
        def __init__(self, c):
            super().__init__(c)
            self.borewell = sensors_mod.BorewellSystem()
            self._last = None
        def read_sensors(self):
            import time as t
            now = t.time()
            dt = self.interval if self._last is None else (now - self._last)
            self._last = now
            r = self.borewell.read_all(dt)
            wl, m = r["water-level"], r["motor"]
            print(f"  [borewell] pump:{m['state']} | water:{wl['depth_m']}m | tank:{r['tank']['level_pct']}%", flush=True)
            return r

    Node(cfg).run()


def run_drone(cfg):
    sensors_mod = _load_sensors("lora-drone", "drone_sensors")
    from shared.base_node import BaseNode

    class Node(BaseNode):
        NODE_TYPE = "lora-drone"
        RADIO_TYPE = "lora"
        def __init__(self, c):
            super().__init__(c)
            self.drone = sensors_mod.DroneTelemetry()
            self._last = None
        def read_sensors(self):
            import time as t
            now = t.time()
            dt = self.interval if self._last is None else (now - self._last)
            self._last = now
            r = self.drone.read_all(dt)
            m, b = r["mission"], r["battery"]
            print(f"  [drone] {m['state']:12s} | bat:{b['percent']}% | mission:{m['progress_pct']}%", flush=True)
            return r

    Node(cfg).run()


def run_camera(cfg):
    sensors_mod = _load_sensors("halow-camera", "camera_sensors")
    from shared.base_node import BaseNode

    class Node(BaseNode):
        NODE_TYPE = "halow-camera"
        RADIO_TYPE = "halow"
        def __init__(self, c):
            super().__init__(c)
            self.camera = sensors_mod.CameraSystem()
            self._last = None
        def read_sensors(self):
            import time as t
            now = t.time()
            dt = self.interval if self._last is None else (now - self._last)
            self._last = now
            r = self.camera.read_all(dt)
            m, p = r["motion"], r["power"]
            flag = "!" if m["detected"] else " "
            print(f"  [camera] {flag}motion:{m['type']:10s} | bat:{p['battery_pct']}% | rssi:{r['network']['rssi_dbm']}dBm", flush=True)
            return r

    Node(cfg).run()


def main():
    parser = argparse.ArgumentParser(
        description="Run all Smart Agriculture sensor nodes",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="""
Flow: Node sensors -> HTTP POST -> Gateway:5680 -> CSE:8000

Nodes launched:
  field-sensor-01  LoRa multi-sensor (temp, moisture, light, NPK)
  borewell-01      LoRa borewell (water level, pump, flow, tank)
  drone-01         LoRa spray drone (GPS, battery, spray, mission)
  camera-01        HaLow camera (camera, env, motion, power, network)
        """,
    )
    parser.add_argument("--gateway-url", default="http://localhost:5680",
                        help="Gateway HTTP receiver URL")
    parser.add_argument("--interval", type=float, default=10.0)
    parser.add_argument("--log-level", default="INFO")
    args = parser.parse_args()

    # Configure logging for ALL threads before any are spawned
    level = getattr(logging, args.log_level.upper(), logging.INFO)
    logging.basicConfig(
        level=level,
        format="%(asctime)s [%(name)-14s] %(levelname)-5s %(message)s",
        datefmt="%H:%M:%S",
        force=True,
    )

    print("=" * 60)
    print("  MMT Smart Agriculture -- All Nodes Launcher")
    print("=" * 60)
    print(f"  Gateway: {args.gateway_url}")
    print(f"  Interval: {args.interval}s")
    print("  Flow: Node -> HTTP -> Gateway -> CSE")
    print("=" * 60)

    nodes = [
        ("field-sensor-01", "lora", run_field_sensor, args.interval),
        ("borewell-01",     "lora", run_borewell,     args.interval),
        ("drone-01",        "lora", run_drone,         5.0),
        ("camera-01",       "halow", run_camera,       15.0),
    ]

    threads = []
    for node_id, radio, runner, interval in nodes:
        cfg = {
            "node_id": node_id,
            "gateway_url": args.gateway_url,
            "radio_type": radio,
            "interval": interval,
            "log_level": args.log_level,
        }
        t = threading.Thread(target=runner, args=(cfg,), name=node_id, daemon=True)
        threads.append(t)
        print(f"  Starting {node_id} ({radio})...")
        t.start()
        time.sleep(1.0)

    print(f"\n  All {len(threads)} nodes running. Ctrl+C to stop.\n")

    try:
        while True:
            time.sleep(1.0)
    except KeyboardInterrupt:
        print("\n  Shutting down all nodes...")
        _win_terminate_batch()
        sys.exit(0)


if __name__ == "__main__":
    main()
