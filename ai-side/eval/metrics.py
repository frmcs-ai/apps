#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Model-quality metrics — tier 3 of the AI test strategy.

Pure-Python, dependency-free implementations so the quality gates run
on any box (the *inference* producing the predictions may need a GPU;
scoring never does). Each metric is exercised by the aiapps tester
suite (TC-AI-321) against hand-computed golden values before any gate
relies on it.
"""

import re


def precision_recall(tp, fp, fn):
    """Classic detection PR from match counts."""
    precision = tp / (tp + fp) if (tp + fp) else 0.0
    recall = tp / (tp + fn) if (tp + fn) else 0.0
    return precision, recall


def wilson(k, n, z=1.96):
    """95% Wilson score interval for a proportion — (low, point, high).

    Reported alongside every precision and recall the benchmark publishes,
    because the corpus is small and will stay small for a while. "Recall
    0.93" from 30 events and "recall 0.93" from 3,000 are different claims,
    and only one of them survives a reviewer asking how many. Wilson rather
    than the normal approximation because the latter misbehaves badly near
    0 and 1 at small n — exactly where a detector's numbers live.

    n is INDEPENDENT EVENTS, not frames: 1,500 frames of one person walking
    is one observation of whether that person was found, not 1,500.
    """
    if n <= 0:
        return 0.0, 0.0, 1.0
    p = k / n
    d = 1 + z * z / n
    centre = (p + z * z / (2 * n)) / d
    half = z * ((p * (1 - p) / n + z * z / (4 * n * n)) ** 0.5) / d
    return max(0.0, centre - half), p, min(1.0, centre + half)


def precision_recall_ci(tp, fp, fn):
    """PR with intervals: {'precision': (lo, p, hi), 'recall': (...), 'n': …}"""
    return {
        "precision": wilson(tp, tp + fp),
        "recall": wilson(tp, tp + fn),
        "n_predicted": tp + fp,
        "n_actual": tp + fn,
    }


def match_detections(preds, labels, tol_ms=500):
    """Greedy one-to-one matching of predictions to ground-truth
    labels on (camera, class, |tsMs delta| <= tol_ms). Returns
    (tp, fp, fn). preds/labels: dicts with camera, class, tsMs."""
    unmatched = list(labels)
    tp = fp = 0
    for p in preds:
        hit = None
        for i, l in enumerate(unmatched):
            if (l["camera"] == p["camera"] and l["class"] == p["class"]
                    and abs(l["tsMs"] - p["tsMs"]) <= tol_ms):
                hit = i
                break
        if hit is None:
            fp += 1
        else:
            tp += 1
            unmatched.pop(hit)
    return tp, fp, len(unmatched)


def wer(ref_words, hyp_words):
    """Word error rate: Levenshtein distance over words / len(ref)."""
    n, m = len(ref_words), len(hyp_words)
    if n == 0:
        return 0.0 if m == 0 else 1.0
    prev = list(range(m + 1))
    for i in range(1, n + 1):
        cur = [i] + [0] * m
        for j in range(1, m + 1):
            cost = 0 if ref_words[i - 1] == hyp_words[j - 1] else 1
            cur[j] = min(prev[j] + 1,        # deletion
                         cur[j - 1] + 1,     # insertion
                         prev[j - 1] + cost)  # substitution
        prev = cur
    return prev[m] / float(n)


def auc(scores, labels):
    """ROC AUC via the rank-sum (Mann-Whitney U) formulation with
    midrank tie handling."""
    pairs = sorted(zip(scores, labels), key=lambda p: p[0])
    n = len(pairs)
    ranks = [0.0] * n
    i = 0
    while i < n:
        j = i
        while j + 1 < n and pairs[j + 1][0] == pairs[i][0]:
            j += 1
        rank = (i + j) / 2.0 + 1.0
        for k in range(i, j + 1):
            ranks[k] = rank
        i = j + 1
    pos = sum(1 for _, l in pairs if l)
    neg = n - pos
    if not pos or not neg:
        return 0.0
    rank_sum = sum(r for r, (_, l) in zip(ranks, pairs) if l)
    return (rank_sum - pos * (pos + 1) / 2.0) / (pos * neg)


_DIGIT_WORDS = ("zero", "one", "two", "three", "four",
                "five", "six", "seven", "eight", "nine")
_SMALL_NUMBERS = _DIGIT_WORDS + ("ten", "eleven", "twelve", "thirteen",
                                 "fourteen", "fifteen", "sixteen",
                                 "seventeen", "eighteen", "nineteen")
_TENS = ("", "", "twenty", "thirty", "forty", "fifty",
         "sixty", "seventy", "eighty", "ninety")


def _spoken_integer(digits):
    """Canonical spoken form for the numeric tokens ASR commonly emits.

    Four-or-more-digit railway identifiers are read digit by digit; shorter
    values are cardinal numbers (87 -> "eighty seven").
    """
    if len(digits) >= 4:
        return [_DIGIT_WORDS[int(digit)] for digit in digits]
    value = int(digits)
    if value < 20:
        return [_SMALL_NUMBERS[value]]
    if value < 100:
        words = [_TENS[value // 10]]
        return words + ([] if value % 10 == 0
                        else [_SMALL_NUMBERS[value % 10]])
    words = [_SMALL_NUMBERS[value // 100], "hundred"]
    return words + ([] if value % 100 == 0
                    else _spoken_integer(str(value % 100)))


def normalize_words(text):
    """Canonical WER words, including written/spoken railway numbers.

    ASR engines legitimately render "eighty seven" as ``87`` and a train
    identifier such as "IC one two zero four" as ``IC1204``.  Treat those
    as equivalent instead of charging semantic matches as word errors.
    """
    out = []
    spelling = {"kilometre": "kilometer", "kilometres": "kilometers"}
    for raw in text.lower().split():
        word = "".join(c for c in raw if c.isalnum() or c in "'.")
        word = word.strip(".")
        word = re.sub(r"(?<!\d)\.|\.(?!\d)", "", word)
        if not word:
            continue
        fused = re.fullmatch(r"([a-z']+)(\d+)", word)
        if fused:
            out.append(spelling.get(fused.group(1), fused.group(1)))
            out.extend(_DIGIT_WORDS[int(digit)]
                       for digit in fused.group(2))
            continue
        numeric = re.fullmatch(r"(\d+)(?:\.(\d+))?", word)
        if numeric:
            out.extend(_spoken_integer(numeric.group(1)))
            if numeric.group(2) is not None:
                out.append("point")
                out.extend(_DIGIT_WORDS[int(digit)]
                           for digit in numeric.group(2))
            continue
        out.append(spelling.get(word, word))
    return out

def mae(labels, preds):
    """Mean absolute error — crowd counting's plain-language metric."""
    if not labels:
        return 0.0
    return sum(abs(l - p) for l, p in zip(labels, preds)) / len(labels)


def mape(labels, preds):
    """Mean absolute percentage error. Crowd counts span two orders of
    magnitude across a station, so the relative error is the honest gate;
    zero-labelled frames are skipped rather than dividing by zero."""
    pairs = [(l, p) for l, p in zip(labels, preds) if l > 0]
    if not pairs:
        return 0.0
    return sum(abs(l - p) / l for l, p in pairs) / len(pairs)
