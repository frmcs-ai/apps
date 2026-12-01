#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Anomaly-quality gate (tier 3): ROC AUC of the wayside anomaly
engine on a labeled window set.

    anomaly_eval.py --pred <predictions.csv> [--min-auc 0.9]

predictions.csv comes from rapids/point_machine.py --out (columns
sensor,ts,score,label). Run the engine with --engine cuml on the GPU
box for the production-model gate, or --engine pure for the
deterministic fallback gate — both must clear the same AUC bar.
"""
import argparse
import csv
import sys

from metrics import auc


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--pred", required=True)
    ap.add_argument("--min-auc", type=float, default=0.9)
    args = ap.parse_args()

    scores, labels = [], []
    with open(args.pred, encoding="utf-8") as f:
        for row in csv.DictReader(f):
            scores.append(float(row["score"]))
            labels.append(int(row["label"]))

    value = auc(scores, labels)
    print("anomaly_eval: n=%d positives=%d auc=%.3f (gate >= %.2f)"
          % (len(scores), sum(labels), value, args.min_auc))
    if value < args.min_auc:
        print("anomaly_eval: FAIL — engine below quality gate",
              file=sys.stderr)
        return 1
    print("anomaly_eval: PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
