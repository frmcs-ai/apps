#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Detection-quality gate (tier 3): precision/recall of the CCTV
detector against a labeled clip set.

    cctv_eval.py --pred <detections.jsonl> --labels <labels.jsonl> \
        [--classes person,vehicle] [--min-conf 0.5] [--tol-ms 500] \
        [--min-precision 0.9] [--min-recall 0.75]

pred: bridge-native detection lines (the DeepStream adapter's replay
format — regenerate on a GPU box for a live-model gate, or use the
bundled reference-model output). labels: ground-truth lines
{"camera","class","tsMs"}. Exit 0 only when both thresholds hold —
this is the gate a retrained model must pass before deployment.
"""
import argparse
import json
import sys

from metrics import match_detections, precision_recall


def normalize(obj):
    """Mirror deepstream/adapter.py parse_line: accept bridge-native
    lines as-is and expand nvmsgconv-lite lines into detections."""
    if "camera" in obj:
        return [obj]
    if "sensorId" in obj and "objects" in obj:
        out = []
        for o in obj.get("objects", []):
            parts = str(o).split("|")
            if len(parts) < 2:
                continue
            try:
                conf = float(parts[-1])
                cls = parts[-2]
            except ValueError:
                cls, conf = parts[-1], 1.0
            out.append({"camera": obj["sensorId"], "class": cls,
                        "confidence": conf,
                        "tsMs": obj.get("timestamp", 0)})
        return out
    return [obj]


def load_jsonl(path):
    with open(path, encoding="utf-8") as f:
        rows = []
        for ln in f:
            if ln.strip():
                rows.extend(normalize(json.loads(ln)))
        return rows


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--pred", required=True)
    ap.add_argument("--labels", required=True)
    ap.add_argument("--classes", default="person,vehicle")
    ap.add_argument("--min-conf", type=float, default=0.5)
    ap.add_argument("--tol-ms", type=int, default=500)
    ap.add_argument("--min-precision", type=float, default=0.9)
    ap.add_argument("--min-recall", type=float, default=0.75)
    args = ap.parse_args()

    classes = {c.strip() for c in args.classes.split(",") if c.strip()}
    preds = [p for p in load_jsonl(args.pred)
             if p.get("class") in classes
             and p.get("confidence", 0) >= args.min_conf
             and "camera" in p]
    labels = [l for l in load_jsonl(args.labels) if l.get("class") in classes]

    tp, fp, fn = match_detections(preds, labels, args.tol_ms)
    precision, recall = precision_recall(tp, fp, fn)
    print("cctv_eval: tp=%d fp=%d fn=%d precision=%.3f recall=%.3f "
          "(gates: p>=%.2f r>=%.2f)"
          % (tp, fp, fn, precision, recall,
             args.min_precision, args.min_recall))
    if precision < args.min_precision or recall < args.min_recall:
        print("cctv_eval: FAIL — model below quality gate", file=sys.stderr)
        return 1
    print("cctv_eval: PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
