#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""DeepStream -> cctv-analytics bridge adapter.

Feeds object detections into the bridge's /event seam. Two sources:

  --source FILE[.jsonl]   JSON-lines detections. With --follow, tails
                          the file as payload_collector.py appends real
                          nvmsgconv payloads (the production wiring on
                          a GPU box); without, replays it once (demos
                          and tier-2/3 test data).
  --source -              read JSON-lines from stdin.

Two input schemas are accepted per line:

  bridge-native:   {"camera": "...", "class": "...", "confidence": 0.93, ...}
  nvmsgconv-lite:  {"sensorId": "...", "objects": ["...|person|0.93", ...]}
                   (DeepStream msgconv "minimal" payload: each object
                   string is pipe-separated with class at index -2 and
                   confidence at index -1 when numeric.)

Every accepted detection is POSTed to --bridge /event. Exit code 0
only if all posts succeeded.

Production wiring on a GPU box (see README.md): run DeepStream with
nvmsgconv debug payloads plus payload_collector.py, then
    adapter.py --source /var/run/ds/detections.jsonl --follow \
               --bridge http://127.0.0.1:8301
"""
import argparse
import datetime
import json
import sys
import time
import urllib.request


def _timestamp_ms(value):
    """Map DeepStream's ISO-8601 timestamp to the bridge's integer ms."""
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return int(value)
    if isinstance(value, str):
        try:
            return int(value)
        except ValueError:
            try:
                parsed = datetime.datetime.fromisoformat(
                    value.replace("Z", "+00:00"))
                return int(parsed.timestamp() * 1000)
            except ValueError:
                pass
    return 0


def _class_name(value):
    """DeepStream labels are commonly title-cased; zones are canonical lower."""
    label = str(value).strip().lower()
    if label in {"car", "automobile", "bus", "truck"}:
        return "vehicle"
    return label


def parse_line(line):
    """Return a list of bridge-native detection dicts from one line."""
    line = line.strip()
    if not line:
        return []
    try:
        obj = json.loads(line)
    except ValueError:
        return []
    if "camera" in obj and "class" in obj:
        obj["class"] = _class_name(obj["class"])
        obj["tsMs"] = _timestamp_ms(obj.get("tsMs", 0))
        return [obj]
    # nvmsgconv minimal schema
    if "sensorId" in obj and "objects" in obj:
        out = []
        for o in obj.get("objects", []):
            parts = str(o).split("|")
            if len(parts) < 2:
                continue
            cls = parts[-2] if len(parts) >= 2 else ""
            try:
                conf = float(parts[-1])
            except ValueError:
                cls, conf = parts[-1], 1.0
            out.append({"camera": obj["sensorId"],
                        "class": _class_name(cls),
                        "confidence": conf,
                        "tsMs": _timestamp_ms(
                            obj.get("@timestamp", obj.get("timestamp", 0))),
                        "source": "deepstream:msgconv"})
        return out
    return []


def post(bridge, det, timeout=5):
    req = urllib.request.Request(
        bridge.rstrip("/") + "/event",
        data=json.dumps(det).encode(),
        headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read() or b"{}")


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--source", required=True,
                    help="JSON-lines file, or - for stdin")
    ap.add_argument("--bridge", required=True,
                    help="cctv-analytics base URL, e.g. http://127.0.0.1:8301")
    ap.add_argument("--follow", action="store_true",
                    help="tail the file (production: DeepStream appends)")
    ap.add_argument("--rate", type=float, default=0.0,
                    help="replay pacing in events/second (0 = flat out)")
    args = ap.parse_args()

    posted = failed = 0

    def emit(line):
        nonlocal posted, failed
        for det in parse_line(line):
            try:
                resp = post(args.bridge, det)
                posted += 1
                print("-> %s %s conf=%.2f action=%s" % (
                    det.get("camera"), det.get("class"),
                    det.get("confidence", 0), resp.get("action")))
            except OSError as e:
                failed += 1
                print("!! post failed: %s" % e, file=sys.stderr)
            if args.rate > 0:
                time.sleep(1.0 / args.rate)

    if args.source == "-":
        for line in sys.stdin:
            emit(line)
    elif args.follow:
        while True:
            try:
                source = open(args.source, encoding="utf-8")
                break
            except FileNotFoundError:
                time.sleep(0.2)
        with source:
            while True:
                line = source.readline()
                if line:
                    emit(line)
                else:
                    time.sleep(0.2)
    else:
        with open(args.source, encoding="utf-8") as f:
            for line in f:
                emit(line)

    print("adapter: %d posted, %d failed" % (posted, failed))
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
