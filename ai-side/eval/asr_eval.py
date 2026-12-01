#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""ASR-quality gate (tier 3): word error rate of the transcription
engine against a reference transcript.

    asr_eval.py --ref <reference.txt> --hyp <hypothesis.txt> \
        [--max-wer 0.25]

hyp is produced by the Riva/NIM adapter (--out) on a GPU/NIM box, or
the bundled reference-model output for a deterministic gate-logic
check. Railway REC calls are short and safety-phrase-heavy, so the
gate default is stricter than broadcast-ASR norms.
"""
import argparse
import sys

from metrics import normalize_words, wer


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--ref", required=True)
    ap.add_argument("--hyp", required=True)
    ap.add_argument("--max-wer", type=float, default=0.25)
    args = ap.parse_args()

    with open(args.ref, encoding="utf-8") as f:
        ref = normalize_words(f.read())
    with open(args.hyp, encoding="utf-8") as f:
        hyp = normalize_words(f.read())

    rate = wer(ref, hyp)
    print("asr_eval: ref=%d words hyp=%d words wer=%.3f (gate <= %.2f)"
          % (len(ref), len(hyp), rate, args.max_wer))
    if rate > args.max_wer:
        print("asr_eval: FAIL — ASR below quality gate", file=sys.stderr)
        return 1
    print("asr_eval: PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
