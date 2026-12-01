#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Point-machine anomaly engine -> wayside-ml bridge.

Scores point-machine throw events (current-curve summary features:
peak current, throw duration, energy) for anomalies and posts scored
events to the bridge's /event seam. Three engines, best available
wins with --engine auto:

  cuml     RAPIDS cuML k-nearest-neighbour distance on GPU (tier 2;
           requires the RAPIDS container / conda env — the production
           accelerated engine)
  sklearn  scikit-learn IsolationForest (independent CPU engine)
  pure     dependency-free robust z-score over the three features —
           deterministic, runs anywhere (tier 1/3; also the honest
           on-box fallback when no GPU is fitted at a site)

Input CSV columns: sensor,ts,duration_ms,peak_a,energy_j[,label]
(label 1 = known-anomalous throw; used only by tier-3 eval, never by
the engines). Scores are normalized to 0..1 (higher = more anomalous).

    point_machine.py --csv data/point_machine_current.csv \
        --engine auto --bridge http://127.0.0.1:8303 \
        --out predictions.csv
"""
import argparse
import csv
import json
import math
import sys
import urllib.request


def read_rows(path):
    with open(path, encoding="utf-8") as f:
        rows = []
        for row in csv.DictReader(f):
            rows.append({
                "sensor": row["sensor"], "ts": row["ts"],
                "duration_ms": float(row["duration_ms"]),
                "peak_a": float(row["peak_a"]),
                "energy_j": float(row["energy_j"]),
                "label": int(row.get("label") or 0),
            })
        return rows


FEATURES = ("duration_ms", "peak_a", "energy_j")


def scores_pure(rows):
    """Robust z-score (median/MAD) per feature; score = squashed max z.
    Deterministic, dependency-free."""
    def median(xs):
        s = sorted(xs)
        n = len(s)
        return s[n // 2] if n % 2 else (s[n // 2 - 1] + s[n // 2]) / 2.0

    stats = {}
    for f in FEATURES:
        xs = [r[f] for r in rows]
        med = median(xs)
        mad = median([abs(x - med) for x in xs]) or 1e-9
        stats[f] = (med, mad)
    out = []
    for r in rows:
        z = max(abs(r[f] - stats[f][0]) / (1.4826 * stats[f][1])
                for f in FEATURES)
        out.append(1.0 - math.exp(-z / 3.0))  # squash to 0..1
    return out, "pure:robust-zscore"


def _iforest_scores(rows, iforest_cls, tag):
    X = [[r[f] for f in FEATURES] for r in rows]
    clf = iforest_cls(n_estimators=100, random_state=42,
                      contamination="auto").fit(X)
    raw = [-s for s in clf.score_samples(X)]      # higher = more anomalous
    lo, hi = min(raw), max(raw)
    span = (hi - lo) or 1e-9
    return [(s - lo) / span for s in raw], tag


def scores_sklearn(rows):
    from sklearn.ensemble import IsolationForest
    return _iforest_scores(rows, IsolationForest, "sklearn:isolation-forest")


def scores_cuml(rows):
    """GPU k-NN distance against the earliest healthy baseline.

    cuML does not provide IsolationForest.  NearestNeighbors is a native
    cuML GPU estimator, and all preprocessing/scoring remains in CuPy
    device arrays until the final small result is copied to the caller.
    Labels are deliberately not inspected.  Railway sensor CSVs are
    chronological, so the earliest 80 percent is the fitted baseline.
    """
    import cupy as cp
    from cuml.neighbors import NearestNeighbors

    x = cp.asarray([[r[f] for f in FEATURES] for r in rows],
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

    # Turn distance into a stable 0..1 anomaly score.  The reference scale
    # is learned only from baseline distances; 3x keeps ordinary variation
    # below the bridge's 0.8 advisory threshold while remote points saturate.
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
    ap.add_argument("--engine", choices=["auto", "cuml", "sklearn", "pure"],
                    default="auto")
    ap.add_argument("--bridge",
                    help="wayside-ml base URL; omit for score-only runs")
    ap.add_argument("--kind", default="point-machine-current")
    ap.add_argument("--out", help="write sensor,ts,score,label CSV "
                                  "(tier-3 eval predictions)")
    args = ap.parse_args()

    rows = read_rows(args.csv)
    if not rows:
        print("no rows in %s" % args.csv, file=sys.stderr)
        return 2
    engine = pick_engine(args.engine)
    scores, model = engine(rows)
    print("engine=%s rows=%d" % (model, len(rows)))

    posted = 0
    if args.bridge:
        for r, s in zip(rows, scores):
            payload = {
                "sensor": r["sensor"], "kind": args.kind,
                "score": round(s, 4), "window": r["ts"],
                "details": {"model": model,
                            "peak_a": str(r["peak_a"]),
                            "duration_ms": str(r["duration_ms"]),
                            "energy_j": str(r["energy_j"])},
            }
            req = urllib.request.Request(
                args.bridge.rstrip("/") + "/event",
                data=json.dumps(payload).encode(),
                headers={"Content-Type": "application/json"})
            with urllib.request.urlopen(req, timeout=5) as resp:
                out = json.loads(resp.read() or b"{}")
            posted += 1
            if out.get("action") == "advised":
                print("-> ADVISED %s %s score=%.2f" % (r["sensor"], r["ts"], s))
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
