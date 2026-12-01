"""Create AEs for all MMT verticals in one shot.

The CSE requires an AE to exist before its gateway can forward data.
This script creates: CSmartAgri, CSmartRail, CSmartDefense,
CSmartCity, CSmartFactory, CSmartHealth under the same tenant.

Usage:
    python scripts/create_vertical_aes.py --api-key mmt_xxxx
    python scripts/create_vertical_aes.py --api-key mmt_xxxx --only railways defense

(Re-running is safe — existing AEs are treated as success.)
"""

import argparse
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import config  # noqa
from scripts.create_app import create_app


VERTICALS = [
    ("agriculture", "CSmartAgri",     "N.com.makemytechnology.smart-agriculture",
        ["agriculture", "iot", "smart-farm"]),
    ("railways",    "CSmartRail",     "N.com.makemytechnology.smart-railways",
        ["railways", "iot", "track-monitoring"]),
    ("defense",     "CSmartDefense",  "N.com.makemytechnology.defense",
        ["defense", "iot", "border-surveillance"]),
    ("smartcity",   "CSmartCity",     "N.com.makemytechnology.smart-city",
        ["smartcity", "iot", "urban"]),
    ("industrial",  "CSmartFactory",  "N.com.makemytechnology.smart-factory",
        ["industrial", "iot", "factory"]),
    ("healthcare",  "CSmartHealth",   "N.com.makemytechnology.smart-healthcare",
        ["healthcare", "iot", "patient-monitoring"]),
]


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--api-key", required=True)
    p.add_argument("--only", nargs="*", default=None,
                   help="Subset of vertical ids to create")
    p.add_argument("--cse-url", default=config.CSE_BASE_URL)
    p.add_argument("--cse-id", default=config.CSE_ID)
    args = p.parse_args()

    targets = VERTICALS
    if args.only:
        targets = [v for v in VERTICALS if v[0] in args.only]
    if not targets:
        print("No matching verticals.")
        sys.exit(1)

    print(f"Creating {len(targets)} AEs on CSE {args.cse_url}/{args.cse_id} ...")
    ok = True
    for vert_id, ae_name, ae_api, labels in targets:
        print(f"\n--- {vert_id} → {ae_name} ---")
        if not create_app(args.cse_url, args.cse_id, ae_name, ae_api, labels,
                          api_key=args.api_key):
            ok = False
    sys.exit(0 if ok else 2)


if __name__ == "__main__":
    main()
