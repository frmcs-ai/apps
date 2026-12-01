"""Unit tests for httpbinding.notifier and onem2m.remote_cse.

These tests do not require a running PostgreSQL or FastAPI process —
they substitute a tiny in-memory fake DB plus an http.server fixture
for the HTTP transport.

Run from the mmt-iot repo root:

    python -m pytest tests/ -v

Or directly:

    python -m unittest tests.test_notifier
"""

import json
import sys
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

# Allow running from anywhere — make repo root importable.
REPO = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO))

from httpbinding.notifier import CompoundNotifier, _http_post  # noqa: E402
from onem2m.remote_cse import RemoteCseClient  # noqa: E402


# ─────────────────────────── HTTP fixture ────────────────────────────

class _RecordingHandler(BaseHTTPRequestHandler):
    """Records every request; replies per scripted responses on the server."""

    def log_message(self, fmt, *args):
        pass  # suppress noisy default logs

    def _handle(self):
        length = int(self.headers.get("Content-Length", "0") or 0)
        body = self.rfile.read(length) if length else b""
        try:
            parsed = json.loads(body) if body else None
        except Exception:
            parsed = None
        rec = {
            "method": self.command,
            "path":   self.path,
            "headers": {k.lower(): v for k, v in self.headers.items()},
            "body":   parsed or body,
        }
        self.server.requests.append(rec)
        # Pull the next scripted response.
        if self.server.responses:
            resp = self.server.responses.pop(0)
        else:
            resp = (200, b"{}")
        code, payload = resp
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def do_GET(self):    self._handle()
    def do_POST(self):   self._handle()
    def do_DELETE(self): self._handle()


def _make_server() -> HTTPServer:
    srv = HTTPServer(("127.0.0.1", 0), _RecordingHandler)
    srv.requests = []   # type: ignore[attr-defined]
    srv.responses = []  # type: ignore[attr-defined]
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv


# ─────────────────────────── In-memory DB ────────────────────────────

class FakeDB:
    """Stands in for onem2m.db.Database — enough for notifier S&F."""

    def __init__(self):
        self.queue = []  # list of dicts
        self._next_id = 1

    def execute(self, sql: str, params: tuple = ()):
        sql_n = " ".join(sql.split())
        if sql_n.startswith("INSERT INTO notifications_queue"):
            nu, body, attempts, next_retry, last_err = params
            # Json wrapper: extract .adapted if psycopg2 Json wrapper
            body_dict = body.adapted if hasattr(body, "adapted") else body
            self.queue.append({
                "id": self._next_id, "nu": nu, "body": body_dict,
                "attempts": attempts, "next_retry_at": next_retry,
                "last_error": last_err,
            })
            self._next_id += 1
        elif sql_n.startswith("DELETE FROM notifications_queue WHERE id"):
            (i,) = params
            self.queue = [r for r in self.queue if r["id"] != i]
        elif sql_n.startswith("UPDATE notifications_queue SET attempts="):
            attempts, next_retry, last_err, i = params
            for r in self.queue:
                if r["id"] == i:
                    r["attempts"] = attempts
                    r["next_retry_at"] = next_retry
                    r["last_error"] = last_err

    def fetchall(self, sql: str, params: tuple = ()):
        sql_n = " ".join(sql.split())
        if sql_n.startswith("SELECT id, nu, body, attempts FROM notifications_queue"):
            # Return every row whose next_retry_at <= now.
            from datetime import datetime
            now = datetime.utcnow()
            return [dict(r) for r in self.queue if r["next_retry_at"] <= now][:50]
        return []


class FakeWSManager:
    def __init__(self):
        self.calls = []

    def dispatch_notification(self, uri, notification):
        self.calls.append((uri, notification))


# ─────────────────────────── tests ──────────────────────────────────

class HttpPostTest(unittest.TestCase):

    def test_post_success(self):
        srv = _make_server()
        try:
            url = f"http://127.0.0.1:{srv.server_address[1]}/notify"
            ok, err = _http_post(url, {"hello": "world"})
            self.assertTrue(ok, err)
            self.assertEqual(len(srv.requests), 1)
            self.assertEqual(srv.requests[0]["method"], "POST")
            self.assertEqual(srv.requests[0]["path"], "/notify")
            self.assertEqual(srv.requests[0]["body"], {"hello": "world"})
            self.assertEqual(srv.requests[0]["headers"]["content-type"], "application/json")
        finally:
            srv.shutdown()

    def test_post_4xx(self):
        srv = _make_server()
        srv.responses.append((404, b'{"err":"nope"}'))
        try:
            url = f"http://127.0.0.1:{srv.server_address[1]}/notify"
            ok, err = _http_post(url, {})
            self.assertFalse(ok)
            self.assertIn("404", err)
        finally:
            srv.shutdown()


class CompoundNotifierTest(unittest.TestCase):

    def test_ws_route(self):
        ws = FakeWSManager()
        db = FakeDB()
        n = CompoundNotifier(ws, db)
        n.dispatch("ws://conn_42", {"x": 1})
        self.assertEqual(ws.calls, [("ws://conn_42", {"x": 1})])

    def test_broadcast_route(self):
        ws = FakeWSManager()
        n = CompoundNotifier(ws, FakeDB())
        n.dispatch("broadcast", {"y": 2})
        self.assertEqual(ws.calls, [("broadcast", {"y": 2})])

    def test_http_success_no_enqueue(self):
        srv = _make_server()
        db = FakeDB()
        ws = FakeWSManager()
        n = CompoundNotifier(ws, db)
        try:
            url = f"http://127.0.0.1:{srv.server_address[1]}/notify"
            n.dispatch(url, {"m2m:sgn": {"sur": "/cse/sub-1"}})
            self.assertEqual(len(srv.requests), 1)
            self.assertEqual(len(db.queue), 0, "no S&F entry on success")
        finally:
            srv.shutdown()

    def test_http_failure_enqueues_with_store_and_forward(self):
        # Talk to a closed port to force a connection-refused failure.
        srv = _make_server()
        addr = srv.server_address
        srv.shutdown()
        time.sleep(0.05)
        db = FakeDB()
        n = CompoundNotifier(FakeWSManager(), db, store_and_forward=True)
        n.dispatch(f"http://127.0.0.1:{addr[1]}/notify", {"q": "z"})
        self.assertEqual(len(db.queue), 1)
        row = db.queue[0]
        self.assertEqual(row["attempts"], 1)
        self.assertEqual(row["body"], {"q": "z"})

    def test_http_failure_no_enqueue_when_sf_disabled(self):
        srv = _make_server()
        addr = srv.server_address
        srv.shutdown()
        time.sleep(0.05)
        db = FakeDB()
        n = CompoundNotifier(FakeWSManager(), db, store_and_forward=False)
        n.dispatch(f"http://127.0.0.1:{addr[1]}/notify", {"q": "z"})
        self.assertEqual(len(db.queue), 0)

    def test_drain_once_delivers_then_removes(self):
        srv = _make_server()
        db = FakeDB()
        n = CompoundNotifier(FakeWSManager(), db)
        # Manually enqueue a row that's due.
        from datetime import datetime
        db.queue.append({
            "id": 1,
            "nu": f"http://127.0.0.1:{srv.server_address[1]}/notify",
            "body": {"x": 9},
            "attempts": 1,
            "next_retry_at": datetime.utcnow(),
            "last_error": "first attempt failed",
        })
        db._next_id = 2
        try:
            n._drain_once()
            self.assertEqual(len(db.queue), 0)
            self.assertEqual(len(srv.requests), 1)
        finally:
            srv.shutdown()

    def test_drain_once_reschedules_on_failure(self):
        # Unreachable port — every drain attempt fails.
        srv = _make_server()
        addr = srv.server_address
        srv.shutdown()
        time.sleep(0.05)
        from datetime import datetime
        db = FakeDB()
        db.queue.append({
            "id": 1,
            "nu": f"http://127.0.0.1:{addr[1]}/notify",
            "body": {"x": 9},
            "attempts": 1,
            "next_retry_at": datetime.utcnow(),
            "last_error": "fail 1",
        })
        n = CompoundNotifier(FakeWSManager(), db)
        n._drain_once()
        self.assertEqual(len(db.queue), 1)
        self.assertEqual(db.queue[0]["attempts"], 2)
        # next_retry_at should be in the future.
        from datetime import datetime as DT
        self.assertGreater(db.queue[0]["next_retry_at"], DT.utcnow())


class RemoteCseClientTest(unittest.TestCase):

    def test_register_201(self):
        srv = _make_server()
        srv.responses.append((201, json.dumps({
            "m2m:csr": {"rn": "ASN-Train-417", "csi": "/id-train-417"}
        }).encode()))
        try:
            c = RemoteCseClient(
                parent_url=f"http://127.0.0.1:{srv.server_address[1]}",
                parent_cse_base="id-in",
                local_cse_id="id-train-417",
                local_cse_name="ASN-Train-417",
                local_poa=["http://10.0.0.5:8000"],
                origin="id-train-417",
            )
            payload = c.register()
            self.assertIn("m2m:csr", payload)
            self.assertEqual(len(srv.requests), 1)
            req = srv.requests[0]
            self.assertEqual(req["method"], "POST")
            self.assertEqual(req["path"], "/id-in")
            self.assertEqual(req["headers"]["content-type"], "application/json; ty=16")
            body = req["body"]
            self.assertIn("m2m:csr", body)
            self.assertEqual(body["m2m:csr"]["csi"], "/id-train-417")
            self.assertTrue(body["m2m:csr"]["rr"])
            self.assertEqual(body["m2m:csr"]["poa"], ["http://10.0.0.5:8000"])
        finally:
            srv.shutdown()

    def test_register_409_falls_back_to_get(self):
        srv = _make_server()
        srv.responses.append((409, b'{"error":"exists"}'))
        srv.responses.append((200, json.dumps({
            "m2m:csr": {"rn": "ASN-Train-417", "csi": "/id-train-417"}
        }).encode()))
        try:
            c = RemoteCseClient(
                parent_url=f"http://127.0.0.1:{srv.server_address[1]}",
                parent_cse_base="id-in",
                local_cse_id="id-train-417",
                local_cse_name="ASN-Train-417",
                local_poa=[],
                origin="id-train-417",
            )
            payload = c.register()
            self.assertIn("m2m:csr", payload)
            self.assertEqual(len(srv.requests), 2)
            self.assertEqual(srv.requests[0]["method"], "POST")
            self.assertEqual(srv.requests[1]["method"], "GET")
            self.assertEqual(srv.requests[1]["path"], "/id-in/ASN-Train-417")
        finally:
            srv.shutdown()

    def test_register_other_error_raises(self):
        srv = _make_server()
        srv.responses.append((500, b'{"error":"boom"}'))
        try:
            c = RemoteCseClient(
                parent_url=f"http://127.0.0.1:{srv.server_address[1]}",
                parent_cse_base="id-in",
                local_cse_id="x",
                local_cse_name="x",
                local_poa=[],
                origin="x",
            )
            with self.assertRaises(RuntimeError):
                c.register()
        finally:
            srv.shutdown()


if __name__ == "__main__":
    unittest.main()
