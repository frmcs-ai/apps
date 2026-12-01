"""
Create an Application Entity (AE) on the MMT oneM2M CSE.

The AE must be created before gateways can forward data to it.
The AE is owned by the tenant whose API key is used to create it.

IMPORTANT: Use the tenant's API key (--api-key) so the AE is owned
by the correct tenant. If you use admin login instead, the AE will
be owned by the admin tenant and the gateway won't be able to see it.

Usage:
    python scripts/create_app.py --name CSmartAgri --api-key mmt_xxxx
    python scripts/create_app.py --name CTransport --api-key mmt_yyyy

This creates:
    /{cse_id}/{ae_name}   (e.g. /id-in/CSmartAgri)

Then gateways push sensor data to:
    /{cse_id}/{ae_name}/{sensor_type}/data
"""

import argparse
import json
import sys
import os

import requests

# Add parent directory to path so we can import project modules
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import config


def create_app(cse_url: str, cse_id: str, ae_name: str, api: str,
               labels: list, api_key: str = ""):
    """Create an AE on the CSE via the oneM2M HTTP API."""

    url = f"{cse_url.rstrip('/')}/{cse_id}"
    headers = {
        "X-M2M-Origin": ae_name,
        "X-M2M-RI": "create-app-001",
        "X-M2M-RVI": "3",
        "Content-Type": "application/json; ty=2",
    }
    if api_key:
        headers["Authorization"] = f"Bearer {api_key}"

    body = {
        "ty": 2,
        "rn": ae_name,
        "api": api,
        "rr": True,
        "lbl": labels,
    }

    print(f"[create-app] POST {url}")
    print(f"[create-app] Body: {json.dumps(body, indent=2)}")

    try:
        r = requests.post(url, json=body, headers=headers, timeout=10)
    except requests.RequestException as e:
        print(f"[create-app] ERROR: Cannot connect to CSE: {e}")
        print(f"[create-app] Make sure the CSE is running at {cse_url}")
        sys.exit(1)

    rsc = int(r.headers.get("X-M2M-RSC", 0))
    try:
        data = r.json()
    except (ValueError, requests.exceptions.JSONDecodeError):
        data = r.text

    if rsc == 2001:
        print(f"[create-app] AE created successfully!")
        print(f"[create-app]   Name:  {ae_name}")
        print(f"[create-app]   Path:  /{cse_id}/{ae_name}")
        if isinstance(data, dict):
            print(f"[create-app]   AE-ID: {data.get('aei', '?')}")
        return True
    elif rsc == 4105:
        print(f"[create-app] AE '{ae_name}' already exists (CONFLICT). OK.")
        return True
    else:
        print(f"[create-app] ERROR: AE creation failed (rsc={rsc})")
        print(f"[create-app] Response: {json.dumps(data, indent=2) if isinstance(data, dict) else data}")
        if rsc == 4101:
            print(f"[create-app] Hint: Access denied. Provide the tenant's API key with --api-key")
        return False


if __name__ == "__main__":
    parser = argparse.ArgumentParser(
        description="Create an Application Entity (AE) on the MMT oneM2M CSE",
    )
    parser.add_argument("--name", required=True,
                        help="AE resource name (e.g. CSmartAgri)")
    parser.add_argument("--api-key", required=True,
                        help="Tenant API key — the AE will be owned by this tenant")
    parser.add_argument("--api", default=None,
                        help="AE App-ID (default: N.com.makemytechnology.<name>)")
    parser.add_argument("--labels", nargs="*", default=None,
                        help="Labels for the AE (e.g. agriculture iot)")
    parser.add_argument("--cse-url", default=None,
                        help=f"CSE base URL (default: {config.CSE_BASE_URL})")
    parser.add_argument("--cse-id", default=None,
                        help=f"CSE ID (default: {config.CSE_ID})")
    args = parser.parse_args()

    cse_url = args.cse_url or config.CSE_BASE_URL
    cse_id = args.cse_id or config.CSE_ID

    # Default App-ID from name
    ae_api = args.api or f"N.com.makemytechnology.{args.name.lower().lstrip('c')}"

    # Default labels from name
    labels = args.labels or [args.name.lower().lstrip("c"), "iot"]

    print()
    print("=" * 60)
    print("  MMT IoT CSE — Create Application")
    print("=" * 60)
    print(f"  CSE URL : {cse_url}")
    print(f"  CSE ID  : {cse_id}")
    print(f"  AE Name : {args.name}")
    print(f"  App-ID  : {ae_api}")
    print(f"  Labels  : {labels}")
    print(f"  API Key : {args.api_key[:12]}...")
    print("=" * 60)
    print()

    ok = create_app(cse_url, cse_id, args.name, ae_api, labels,
                     api_key=args.api_key)

    if ok:
        print()
        print(f"  Next steps:")
        print(f"  1. Start gateway:  python run_gateway.py --ae-name {args.name} --api-key {args.api_key[:12]}...")
        print(f"  2. Gateway will verify AE exists, then push sensor data to:")
        print(f"     /{cse_id}/{args.name}/{{sensor_type}}/data")
        print()
    else:
        sys.exit(1)
