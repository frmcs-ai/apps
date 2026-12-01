#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Append Gst-nvmsgconv debug payload files to a JSON-lines stream.

DeepStream 7.1 does not ship a file protocol adapter for nvmsgbroker.
The supported Gst-nvmsgconv ``debug-payload-dir`` property writes each
real converter payload as a JSON file.  This collector turns those files
into the append-only JSONL seam consumed by adapter.py.
"""
import argparse
import json
from pathlib import Path
import sys
import time


def collect(source_dir, output, follow=False, poll=0.2, truncate=False):
    source_dir = Path(source_dir)
    output = Path(output)
    source_dir.mkdir(parents=True, exist_ok=True)
    output.parent.mkdir(parents=True, exist_ok=True)
    seen = {}
    payload_count = object_count = 0

    with output.open("w" if truncate else "a", encoding="utf-8",
                     newline="\n") as stream:
        while True:
            for path in sorted(p for p in source_dir.rglob("*")
                               if p.is_file()):
                try:
                    stat = path.stat()
                    signature = (stat.st_mtime_ns, stat.st_size)
                    if seen.get(path) == signature:
                        continue
                    payload = json.loads(path.read_text(encoding="utf-8"))
                except (OSError, ValueError):
                    # nvmsgconv may still be writing this file; retry it.
                    continue
                if not isinstance(payload, dict) or \
                        "sensorId" not in payload or \
                        not isinstance(payload.get("objects", []), list):
                    seen[path] = signature
                    continue
                stream.write(json.dumps(payload, separators=(",", ":")) + "\n")
                stream.flush()
                seen[path] = signature
                payload_count += 1
                object_count += len(payload["objects"])
            if not follow:
                break
            time.sleep(poll)
    return payload_count, object_count


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--source-dir", required=True)
    ap.add_argument("--output", required=True)
    ap.add_argument("--follow", action="store_true")
    ap.add_argument("--truncate", action="store_true",
                    help="start a new JSONL instead of appending")
    ap.add_argument("--poll", type=float, default=0.2)
    args = ap.parse_args()
    if args.poll <= 0:
        ap.error("--poll must be positive")
    try:
        payloads, objects = collect(args.source_dir, args.output,
                                    args.follow, args.poll, args.truncate)
    except KeyboardInterrupt:
        return 0
    print("payload_collector: payloads=%d objects=%d output=%s" %
          (payloads, objects, args.output))
    return 0


if __name__ == "__main__":
    sys.exit(main())
