"""
oneM2M HTTP CRUD test — exercises the full lifecycle against the CSE.

Supports configurable CSE-ID and optional tests for bootstrapped example AEs.

Usage:
    python -m simulators.onem2m_http_test
    python -m simulators.onem2m_http_test --base http://192.168.1.100:8000
    python -m simulators.onem2m_http_test --cse-id my-cse --with-examples
"""

import argparse
import json
import uuid

import requests


class OneM2MTest:
    def __init__(self, base_url: str):
        self.base = base_url.rstrip("/")
        self.origin = "CTest"

    def _headers(self, ty=None):
        h = {
            "X-M2M-Origin": self.origin,
            "X-M2M-RI": uuid.uuid4().hex[:12],
            "X-M2M-RVI": "3",
        }
        if ty is not None:
            h["Content-Type"] = f"application/json; ty={ty}"
        else:
            h["Content-Type"] = "application/json"
        return h

    def create(self, parent_path, resource):
        ty = resource.get("ty")
        r = requests.post(f"{self.base}{parent_path}", headers=self._headers(ty),
                          json=resource)
        return r.status_code, int(r.headers.get("X-M2M-RSC", 0)), r.json()

    def retrieve(self, path, params=None):
        r = requests.get(f"{self.base}{path}", headers=self._headers(), params=params)
        return r.status_code, int(r.headers.get("X-M2M-RSC", 0)), r.json()

    def update(self, path, resource):
        r = requests.put(f"{self.base}{path}", headers=self._headers(), json=resource)
        return r.status_code, int(r.headers.get("X-M2M-RSC", 0)), r.json()

    def delete(self, path):
        r = requests.delete(f"{self.base}{path}", headers=self._headers())
        return r.status_code, int(r.headers.get("X-M2M-RSC", 0)), r.json()


def run_tests(base_url, cse_id, with_examples):
    t = OneM2MTest(base_url)
    passed = 0
    failed = 0
    cse = f"/{cse_id}"

    def check(name, condition, detail=""):
        nonlocal passed, failed
        if condition:
            passed += 1
            print(f"  PASS  {name}")
        else:
            failed += 1
            print(f"  FAIL  {name}  {detail}")

    print(f"\n=== oneM2M CSE HTTP CRUD Tests (cse={cse}) ===\n")

    # 1. Retrieve CSEBase
    print("[1] Retrieve CSEBase")
    http, rsc, data = t.retrieve(cse)
    check(f"GET {cse}", rsc == 2000, f"rsc={rsc}")
    check("CSEBase ty=5", data.get("ty") == 5, f"ty={data.get('ty')}")

    # 2-3. Bootstrapped AEs (only if --with-examples)
    if with_examples:
        print("\n[2] Retrieve Agriculture AE (bootstrapped)")
        http, rsc, data = t.retrieve(f"{cse}/CAgri")
        check(f"GET {cse}/CAgri", rsc == 2000, f"rsc={rsc}")
        check("AE api", data.get("api") == "N.com.makemytechnology.agri", f"api={data.get('api')}")

        print("\n[3] Retrieve Transportation AE (bootstrapped)")
        http, rsc, data = t.retrieve(f"{cse}/CTransport")
        check(f"GET {cse}/CTransport", rsc == 2000, f"rsc={rsc}")
    else:
        print("\n[2-3] Skipped (bootstrapped AE tests require --with-examples)")

    # 4. Dynamic AE registration
    print("\n[4] Create test AE (dynamic registration)")
    http, rsc, data = t.create(cse, {
        "ty": 2, "rn": "TestAE", "api": "N.test.app", "rr": True,
    })
    check("POST AE", rsc == 2001, f"rsc={rsc}")
    check("AE has aei", data.get("aei") is not None, f"aei={data.get('aei')}")

    # 5. Create container
    print("\n[5] Create container under TestAE")
    http, rsc, data = t.create(f"{cse}/TestAE", {
        "ty": 3, "rn": "testCnt", "mni": 10,
    })
    check("POST CNT", rsc == 2001, f"rsc={rsc}")

    # 6. Create ContentInstance
    print("\n[6] Create ContentInstance")
    http, rsc, data = t.create(f"{cse}/TestAE/testCnt", {
        "ty": 4, "con": {"value": 42, "unit": "test"},
    })
    check("POST CIN", rsc == 2001, f"rsc={rsc}")
    check("CIN has cs", data.get("cs", 0) > 0, f"cs={data.get('cs')}")

    # 7. Retrieve container — check cni updated
    print("\n[7] Retrieve container (check counters)")
    http, rsc, data = t.retrieve(f"{cse}/TestAE/testCnt")
    check("CNT cni=1", data.get("cni") == 1, f"cni={data.get('cni')}")
    check("CNT la set", data.get("la") is not None)

    # 8. Create more CINs to test mni enforcement
    print("\n[8] Create 12 CINs (mni=10, expect oldest pruned)")
    for i in range(12):
        t.create(f"{cse}/TestAE/testCnt", {
            "ty": 4, "con": {"seq": i},
        })
    http, rsc, data = t.retrieve(f"{cse}/TestAE/testCnt")
    check("CNT cni<=10 after overflow", data.get("cni", 999) <= 10,
          f"cni={data.get('cni')}")

    # 9. Discovery
    print("\n[9] Discovery -- find all CINs under TestAE")
    http, rsc, data = t.retrieve(f"{cse}/TestAE", {"fu": "1", "ty": "4", "lim": "50"})
    check("Discovery returns list", "m2m:uril" in data, f"keys={list(data.keys())}")
    cin_uris = data.get("m2m:uril", [])
    check("Found CINs", len(cin_uris) > 0, f"count={len(cin_uris)}")

    # 10. Discovery by label (only meaningful with bootstrapped AEs)
    if with_examples:
        print("\n[10] Discovery by label")
        http, rsc, data = t.retrieve(cse, {"fu": "1", "lbl": "sensor", "lim": "20"})
        check("Label discovery", "m2m:uril" in data)
        uris = data.get("m2m:uril", [])
        check("Found sensor-labeled resources", len(uris) > 0, f"count={len(uris)}")
    else:
        print("\n[10] Skipped (label discovery requires --with-examples)")

    # 11. Update container
    print("\n[11] Update container mni")
    http, rsc, data = t.update(f"{cse}/TestAE/testCnt", {"mni": 50})
    check("PUT CNT", rsc == 2004, f"rsc={rsc}")
    check("mni updated", data.get("mni") == 50, f"mni={data.get('mni')}")

    # 12. CIN immutability
    print("\n[12] Attempt to update CIN (should fail)")
    cin_path = cin_uris[0] if cin_uris else f"{cse}/TestAE/testCnt/cin_test"
    http, rsc, data = t.update(cin_path, {"con": "modified"})
    check("CIN update rejected", rsc == 4005, f"rsc={rsc}")

    # 13. Dynamic AE: create a second AE to verify multi-app support
    print("\n[13] Create second dynamic AE (multi-app)")
    http, rsc, data = t.create(cse, {
        "ty": 2, "rn": "SecondApp", "api": "N.test.second", "rr": True,
        "lbl": ["testing", "multi-app"],
    })
    check("POST second AE", rsc == 2001, f"rsc={rsc}")

    # 14. Verify both AEs visible from CSEBase children
    print("\n[14] Verify multiple AEs in CSEBase")
    http, rsc, data = t.retrieve(cse)
    children = data.get("ch", [])
    ae_names = [c["rn"] for c in children if c.get("ty") == 2]
    check("TestAE in children", "TestAE" in ae_names, f"aes={ae_names}")
    check("SecondApp in children", "SecondApp" in ae_names, f"aes={ae_names}")

    # 15. Delete SecondApp
    print("\n[15] Delete SecondApp")
    http, rsc, data = t.delete(f"{cse}/SecondApp")
    check("DELETE SecondApp", rsc == 2002, f"rsc={rsc}")

    # 16. Delete TestAE (cascading)
    print("\n[16] Delete TestAE (cascade)")
    http, rsc, data = t.delete(f"{cse}/TestAE")
    check("DELETE TestAE", rsc == 2002, f"rsc={rsc}")

    # 17. Verify deletion
    print("\n[17] Verify TestAE deleted")
    http, rsc, data = t.retrieve(f"{cse}/TestAE")
    check("TestAE gone", rsc == 4004, f"rsc={rsc}")

    # 18. Verify bootstrapped AEs still intact (if applicable)
    if with_examples:
        print("\n[18] Verify bootstrapped AEs still exist")
        http, rsc, _ = t.retrieve(f"{cse}/CAgri")
        check("CAgri intact", rsc == 2000)
        http, rsc, _ = t.retrieve(f"{cse}/CTransport")
        check("CTransport intact", rsc == 2000)
    else:
        print("\n[18] Skipped (bootstrapped AE verification requires --with-examples)")

    print(f"\n{'='*40}")
    print(f"Results: {passed} passed, {failed} failed, {passed+failed} total")
    print(f"{'='*40}\n")
    return failed == 0


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="oneM2M HTTP CRUD test suite")
    parser.add_argument("--base", default="http://localhost:8000",
                        help="CSE base URL (production: https://m2m.makemytechnology.com)")
    parser.add_argument("--cse-id", default="id-in", help="CSE identifier")
    parser.add_argument("--with-examples", action="store_true",
                        help="Include tests for bootstrapped example AEs (CAgri, CTransport)")
    args = parser.parse_args()
    success = run_tests(args.base, args.cse_id, args.with_examples)
    exit(0 if success else 1)
