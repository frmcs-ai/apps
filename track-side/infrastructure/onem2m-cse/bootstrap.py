#!/usr/bin/env python3
"""Idempotently create the Railway oneM2M resource path used by the bridge."""

import argparse
import json
import urllib.error
import urllib.request


def create(url, token, parent, resource_type, wrapper, attributes):
    target = "%s/%s" % (url.rstrip("/"), parent.strip("/"))
    body = json.dumps({wrapper: attributes}).encode("utf-8")
    request = urllib.request.Request(
        target,
        data=body,
        method="POST",
        headers={
            "Authorization": "Bearer " + token,
            "Content-Type": "application/json; ty=%d" % resource_type,
            "Accept": "application/json",
            "X-M2M-Origin": "frmcs-railway-bootstrap",
            "X-M2M-RI": "railway-bootstrap-%s" % attributes["rn"],
            "X-M2M-RVI": "3",
        },
    )
    try:
        with urllib.request.urlopen(request, timeout=20) as response:
            if response.status not in (200, 201):
                raise RuntimeError("%s returned HTTP %d" %
                                   (target, response.status))
    except urllib.error.HTTPError as exc:
        if exc.code != 409:
            detail = exc.read().decode("utf-8", "replace")
            raise RuntimeError("%s returned HTTP %d: %s" %
                               (target, exc.code, detail)) from exc


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:18001")
    parser.add_argument("--token", required=True)
    args = parser.parse_args()

    resources = [
        ("id-in", 2, "m2m:ae",
         {"rn": "railway-sensors", "api": "N.mmt.frmcs.railway", "rr": True}),
        ("id-in/railway-sensors", 3, "m2m:cnt", {"rn": "wayside"}),
        ("id-in/railway-sensors/wayside", 3, "m2m:cnt", {"rn": "points"}),
        ("id-in/railway-sensors/wayside/points", 3, "m2m:cnt", {"rn": "P42"}),
        ("id-in/railway-sensors/wayside/points/P42", 3, "m2m:cnt",
         {"rn": "status", "mni": 1000, "lbl": ["section=S12", "depot=north"]}),
    ]
    for parent, resource_type, wrapper, attributes in resources:
        create(args.url, args.token, parent, resource_type, wrapper, attributes)

    print(json.dumps({
        "cse": args.url.rstrip("/"),
        "cseBase": "id-in",
        "container": "railway-sensors/wayside/points/P42/status",
        "contentInstanceUrl": args.url.rstrip("/") +
        "/id-in/railway-sensors/wayside/points/P42/status",
    }))


if __name__ == "__main__":
    main()

