#!/usr/bin/env python3
"""Crowd-counting quality gate — tier 3 of the AI test strategy.

A crowd-safety system is only as honest as its count: the whole ladder in
CROWD-APPLICATIONS.md (density, time-to-critical, the calibration that
converts device counts into people) rests on it. This gate refuses a
model whose counts drift beyond the operating tolerance, and it is proven
able to fail — the tester runs it twice, once against the reference model
and once against a degraded one.

    python3 crowd_eval.py --pred golden/crowd-counts.csv
    python3 crowd_eval.py --pred bad.csv --max-mape 0.15   # must FAIL

CSV columns: label (hand-counted people), pred (model estimate).
"""
import argparse
import csv
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from metrics import mae, mape                          # noqa: E402


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--pred", required=True)
    ap.add_argument("--max-mape", type=float, default=0.15,
                    help="mean absolute percentage error gate")
    ap.add_argument("--max-mae", type=float, default=40.0,
                    help="absolute people-count error gate")
    args = ap.parse_args()

    labels, preds = [], []
    with open(args.pred, encoding="utf-8") as f:
        rows = (ln for ln in f if not ln.lstrip().startswith("#"))
        for row in csv.DictReader(rows):
            labels.append(float(row["label"]))
            preds.append(float(row["pred"]))

    if not labels:
        print("crowd_eval: FAIL — no rows", file=sys.stderr)
        return 1

    m, pct = mae(labels, preds), mape(labels, preds)
    print("crowd_eval: n=%d mae=%.1f people mape=%.3f "
          "(gates mae <= %.1f, mape <= %.2f)"
          % (len(labels), m, pct, args.max_mae, args.max_mape))
    if pct > args.max_mape or m > args.max_mae:
        print("crowd_eval: FAIL — counter below quality gate; the density "
              "ladder and the device calibration both inherit this error",
              file=sys.stderr)
        return 1
    print("crowd_eval: PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
