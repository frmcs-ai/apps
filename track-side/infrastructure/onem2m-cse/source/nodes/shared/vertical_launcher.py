"""Generic multi-threaded launcher for a vertical's node directory.

Each vertical has a `nodes/` folder full of *.py files that each expose
a `NODE` (NodeSpec). This module discovers them and runs each in its
own thread, all pointing at the same gateway URL.

Usage from a vertical's run_all.py:

    from nodes.shared.vertical_launcher import launch
    launch(__file__, default_gateway="http://localhost:5681",
           vertical_name="Railways")
"""

from __future__ import annotations

import argparse
import glob
import importlib.util
import logging
import os
import signal
import sys
import threading
import time


def _load_node_spec(path: str):
    """Load NODE from a node file by direct path import."""
    mod_name = "_vert_node_" + os.path.splitext(os.path.basename(path))[0]
    spec = importlib.util.spec_from_file_location(mod_name, path)
    if spec is None or spec.loader is None:
        return None, None
    mod = importlib.util.module_from_spec(spec)
    try:
        spec.loader.exec_module(mod)
    except Exception as e:
        logging.error("Failed to load %s: %s", path, e)
        return None, None
    node_spec = getattr(mod, "NODE", None)
    return mod_name, node_spec


def _discover_nodes(nodes_dir: str):
    """Find *.py files in nodes_dir (skipping __init__) and load their NODE specs."""
    out = []
    for path in sorted(glob.glob(os.path.join(nodes_dir, "*.py"))):
        name = os.path.basename(path)
        if name.startswith("_") or name == "__init__.py":
            continue
        mod_name, ns = _load_node_spec(path)
        if ns is None:
            continue
        out.append((name[:-3], ns))
    return out


def _win_terminate_batch():
    if sys.platform != "win32":
        return
    import ctypes
    kernel32 = ctypes.windll.kernel32
    kernel32.SetConsoleCtrlHandler(None, 1)
    kernel32.GenerateConsoleCtrlEvent(1, 0)
    os._exit(0)


def launch(run_all_file: str, default_gateway: str, vertical_name: str):
    """Discover and run all nodes for a vertical.

    Args:
        run_all_file: pass __file__ from the vertical's run_all.py
        default_gateway: default gateway URL for this vertical
        vertical_name: display name (e.g. "Railways")
    """
    base = os.path.dirname(os.path.abspath(run_all_file))
    nodes_dir = os.path.join(base, "nodes")

    parser = argparse.ArgumentParser(description=f"Run all {vertical_name} sensor nodes")
    parser.add_argument("--gateway-url", default=default_gateway,
                        help=f"Gateway HTTP URL (default: {default_gateway})")
    parser.add_argument("--interval", type=float, default=None,
                        help="Override per-node default sensor interval (sec)")
    parser.add_argument("--log-level", default="INFO")
    parser.add_argument("--only", default=None,
                        help="Comma-separated list of node module names to run (default: all)")
    args = parser.parse_args()

    level = getattr(logging, args.log_level.upper(), logging.INFO)
    logging.basicConfig(
        level=level,
        format="%(asctime)s [%(name)-16s] %(levelname)-5s %(message)s",
        datefmt="%H:%M:%S",
        force=True,
    )

    # Ensure project root is on sys.path so `nodes.shared.*` imports resolve
    repo_root = os.path.abspath(os.path.join(base, "..", ".."))
    if repo_root not in sys.path:
        sys.path.insert(0, repo_root)

    discovered = _discover_nodes(nodes_dir)
    only = set(s.strip() for s in args.only.split(",")) if args.only else None
    if only:
        discovered = [(n, s) for n, s in discovered if n in only]
    if not discovered:
        print(f"No nodes found in {nodes_dir}")
        return

    print("=" * 64)
    print(f"  MMT {vertical_name} — Sensor Node Launcher")
    print("=" * 64)
    print(f"  Gateway   : {args.gateway_url}")
    print(f"  Nodes     : {len(discovered)}")
    print(f"  Flow      : Node -> HTTP -> Gateway -> CSE")
    print("=" * 64)

    threads: list[threading.Thread] = []
    for node_name, spec in discovered:
        node_id = f"{node_name}-01"
        interval = args.interval if args.interval is not None else spec.interval
        cfg = {
            "node_id": node_id,
            "gateway_url": args.gateway_url,
            "radio_type": spec.radio_type,
            "interval": interval,
            "log_level": args.log_level,
        }

        def _runner(s=spec, c=cfg):
            try:
                s.build(c).run()
            except Exception as e:
                logging.exception("Node %s crashed: %s", c["node_id"], e)

        t = threading.Thread(target=_runner, name=node_id, daemon=True)
        threads.append(t)
        print(f"  Starting {node_id:32s} ({spec.radio_type}, {interval:.0f}s)")
        t.start()
        time.sleep(0.5)

    print(f"\n  All {len(threads)} nodes running. Ctrl+C to stop.\n")

    try:
        while True:
            time.sleep(1.0)
    except KeyboardInterrupt:
        print("\n  Shutting down all nodes...")
        _win_terminate_batch()
        sys.exit(0)
