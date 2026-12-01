#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Generic sensor-anomaly engine -> wayside-ml bridge.

The estate-wide sibling of point_machine.py: the same three engine
choices (GPU cuML k-NN distance / sklearn IsolationForest / pure robust
z-score), the same normalized 0..1 scores, and the same bridge/eval
outputs — but the feature columns come from the command line, so ANY
wayside or on-train sensor stream with numeric summary features rides
the same code:

    hot-box bearings:   --features bearing_c,ambient_c,delta_c \
                        --kind hot-box-bearing
    TCMS door cycles:   --features cycle_ms,current_a,vibration_mm_s \
                        --kind tcms-door-cycle

Input CSV columns: sensor,ts,<features...>[,label] (label 1 = known
anomaly, used only by tier-3 eval). See data/hotbox_bearings.csv and
data/tcms_doors.csv for the bundled reference datasets.

    sensor_anomaly.py --csv data/hotbox_bearings.csv \
        --features bearing_c,ambient_c,delta_c --kind hot-box-bearing \
        --engine auto --bridge http://127.0.0.1:8303 --out pred.csv
"""
import argparse
import csv
import json
import math
import sys
import urllib.request


def read_rows(path, features):
    with open(path, encoding="utf-8") as f:
        rows = []
        for row in csv.DictReader(f):
            r = {"sensor": row["sensor"], "ts": row["ts"],
                 "label": int(row.get("label") or 0)}
            for feat in features:
                r[feat] = float(row[feat])
            rows.append(r)
        return rows


def scores_pure(rows, features):
    """Robust z-score (median/MAD) per feature; score = squashed max
    z. Deterministic, dependency-free."""
    def median(xs):
        s = sorted(xs)
        n = len(s)
        return s[n // 2] if n % 2 else (s[n // 2 - 1] + s[n // 2]) / 2.0

    stats = {}
    for f in features:
        xs = [r[f] for r in rows]
        med = median(xs)
        mad = median([abs(x - med) for x in xs]) or 1e-9
        stats[f] = (med, mad)
    out = []
    for r in rows:
        z = max(abs(r[f] - stats[f][0]) / (1.4826 * stats[f][1])
                for f in features)
        out.append(1.0 - math.exp(-z / 3.0))
    return out, "pure:robust-zscore"


def _iforest_scores(rows, features, iforest_cls, tag):
    X = [[r[f] for f in features] for r in rows]
    clf = iforest_cls(n_estimators=100, random_state=42,
                      contamination="auto").fit(X)
    raw = [-s for s in clf.score_samples(X)]
    lo, hi = min(raw), max(raw)
    span = (hi - lo) or 1e-9
    return [(s - lo) / span for s in raw], tag


def scores_sklearn(rows, features):
    from sklearn.ensemble import IsolationForest
    return _iforest_scores(rows, features, IsolationForest,
                           "sklearn:isolation-forest")


def scores_cuml(rows, features):
    """Native GPU k-NN distance fitted to the earliest 80% baseline."""
    import cupy as cp
    from cuml.neighbors import NearestNeighbors

    x = cp.asarray([[r[f] for f in features] for r in rows],
                   dtype=cp.float32)
    baseline_len = min(len(rows), max(2, int(len(rows) * 0.8)))
    baseline = x[:baseline_len]

    median = cp.median(baseline, axis=0)
    mad = cp.median(cp.abs(baseline - median), axis=0)
    scale = cp.maximum(cp.float32(1.4826) * mad, cp.float32(1e-6))
    baseline_scaled = (baseline - median) / scale
    x_scaled = (x - median) / scale

    neighbours = min(5, baseline_len)
    model = NearestNeighbors(n_neighbors=neighbours,
                             metric="euclidean",
                             output_type="cupy")
    model.fit(baseline_scaled)
    distances, _ = model.kneighbors(x_scaled,
                                    n_neighbors=neighbours,
                                    return_distance=True)
    raw = distances[:, -1]
    reference = cp.maximum(cp.median(raw[:baseline_len]),
                           cp.float32(1e-6))
    scores = cp.float32(1.0) - cp.exp(-raw / (cp.float32(3.0) * reference))
    return [float(v) for v in cp.asnumpy(scores)], "cuml:knn-distance"


def pick_engine(name):
    if name in ("cuml", "auto"):
        try:
            import cupy  # noqa: F401
            from cuml.neighbors import NearestNeighbors  # noqa: F401
            return scores_cuml
        except ImportError:
            if name == "cuml":
                raise
    if name in ("sklearn", "auto"):
        try:
            import sklearn  # noqa: F401
            return scores_sklearn
        except ImportError:
            if name == "sklearn":
                raise
    return scores_pure


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--csv", required=True)
    ap.add_argument("--features", required=True,
                    help="comma-separated numeric feature columns")
    ap.add_argument("--kind", required=True,
                    help="anomaly kind reported to the bridge, "
                         "e.g. hot-box-bearing")
    ap.add_argument("--engine", choices=["auto", "cuml", "sklearn", "pure"],
                    default="auto")
    ap.add_argument("--bridge",
                    help="wayside-ml base URL; omit for score-only runs")
    ap.add_argument("--out", help="write sensor,ts,score,label CSV "
                                  "(tier-3 eval predictions)")
    args = ap.parse_args()

    features = [f.strip() for f in args.features.split(",") if f.strip()]
    if not features:
        print("no feature columns given", file=sys.stderr)
        return 2
    rows = read_rows(args.csv, features)
    if not rows:
        print("no rows in %s" % args.csv, file=sys.stderr)
        return 2
    engine = pick_engine(args.engine)
    scores, model = engine(rows, features)
    print("engine=%s kind=%s rows=%d" % (model, args.kind, len(rows)))

    if args.bridge:
        posted = 0
        for r, s in zip(rows, scores):
            details = {"model": model}
            for f in features:
                details[f] = str(r[f])
            payload = {"sensor": r["sensor"], "kind": args.kind,
                       "score": round(s, 4), "window": r["ts"],
                       "details": details}
            req = urllib.request.Request(
                args.bridge.rstrip("/") + "/event",
                data=json.dumps(payload).encode(),
                headers={"Content-Type": "application/json"})
            with urllib.request.urlopen(req, timeout=5) as resp:
                out = json.loads(resp.read() or b"{}")
            posted += 1
            if out.get("action") == "advised":
                print("-> ADVISED %s %s score=%.2f" % (r["sensor"],
                                                       r["ts"], s))
        print("posted %d scored events" % posted)

    if args.out:
        with open(args.out, "w", newline="", encoding="utf-8") as f:
            w = csv.writer(f)
            w.writerow(["sensor", "ts", "score", "label"])
            for r, s in zip(rows, scores):
                w.writerow([r["sensor"], r["ts"], "%.4f" % s, r["label"]])
        print("predictions -> %s" % args.out)
    return 0


if __name__ == "__main__":
    sys.exit(main())
