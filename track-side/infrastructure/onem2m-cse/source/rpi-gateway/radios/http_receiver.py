"""HTTP receiver — accepts sensor data from nodes over REST.

This is the **testing transport** that replaces LoRa/HaLow RF.
Sensor nodes POST their readings to the gateway over HTTP instead
of transmitting over radio. Once real hardware is deployed, this
receiver is swapped out for lora_receiver.py / halow_receiver.py.

Endpoints:
    POST /api/v1/node/{node_id}/data
        Body: JSON sensor readings
        Headers (optional):
            X-Radio-Type: lora | halow   (default: lora)
            X-RSSI: -72.5
            X-SNR: 10.2

Example:
    curl -X POST http://gateway:5680/api/v1/node/field-sensor-01/data \
         -H "Content-Type: application/json" \
         -H "X-Radio-Type: lora" \
         -d '{"temperature": {"value": 25.3, "unit": "C"},
              "moisture": {"value": 68.2, "unit": "%"}}'

The gateway then converts this into a RadioPacket and feeds it
into the same pipeline as real LoRa/HaLow packets:
    HTTP POST → RadioPacket → packet_queue → parser → forwarder → CSE
"""

import json
import logging
import socket
import sys
import threading
from http.server import HTTPServer, BaseHTTPRequestHandler
from queue import Queue
from urllib.parse import urlparse

from .base import RadioPacket, RadioReceiver

log = logging.getLogger("radio.http")


class _NodeHTTPHandler(BaseHTTPRequestHandler):
    """HTTP request handler for node data ingestion."""

    # These are set by HTTPReceiver before the server starts
    packet_queue: Queue = None
    receiver_ref = None

    def log_message(self, format, *args):
        """Route HTTP server logs through our logger."""
        log.debug(format, *args)

    def do_POST(self):
        """Handle POST /api/v1/node/{node_id}/data"""
        path = self.path.rstrip("/")
        print(f"  [HTTP-RX] POST {path}", flush=True)

        # Parse: /api/v1/node/{node_id}/data
        parts = path.split("/")
        # Expected: ['', 'api', 'v1', 'node', '{node_id}', 'data']
        if (len(parts) != 6 or parts[1] != "api" or parts[2] != "v1" or
                parts[3] != "node" or parts[5] != "data"):
            print(f"  [HTTP-RX] 404 bad path: {parts}", flush=True)
            self._reply(404, {"error": f"unknown endpoint: {path}",
                              "usage": "POST /api/v1/node/<node_id>/data"})
            return

        node_id = parts[4]

        # Read body
        content_length = int(self.headers.get("Content-Length", 0))
        if content_length == 0:
            print(f"  [HTTP-RX] 400 empty body", flush=True)
            self._reply(400, {"error": "empty body"})
            return

        try:
            body = self.rfile.read(content_length)
            payload = json.loads(body)
        except (json.JSONDecodeError, UnicodeDecodeError) as e:
            print(f"  [HTTP-RX] 400 bad JSON: {e}", flush=True)
            self._reply(400, {"error": f"invalid JSON: {e}"})
            return

        # Extract optional radio metadata from headers
        radio_type = self.headers.get("X-Radio-Type", "lora").lower()
        rssi = None
        snr = None
        try:
            rssi = float(self.headers.get("X-RSSI")) if self.headers.get("X-RSSI") else None
        except ValueError:
            pass
        try:
            snr = float(self.headers.get("X-SNR")) if self.headers.get("X-SNR") else None
        except ValueError:
            pass

        # Convert to RadioPacket (same as LoRa/HaLow would produce)
        pkt = RadioPacket(
            node_id=node_id,
            payload=json.dumps(payload).encode("utf-8"),
            radio=radio_type,
            rssi=rssi or -50.0,   # simulated good signal
            snr=snr,
        )

        # Enqueue into the same pipeline as real radio packets
        try:
            qsize_before = self.receiver_ref.packet_queue.qsize()
            self.receiver_ref.packet_queue.put_nowait(pkt)
            qsize_after = self.receiver_ref.packet_queue.qsize()
            print(f"  [HTTP-RX] QUEUED node={node_id} radio={radio_type} "
                  f"q={qsize_before}->{qsize_after} ({len(body)}B)", flush=True)
            log.info("HTTP RX: node=%s radio=%s (%d bytes)",
                     node_id, radio_type, len(body))
            self._reply(200, {
                "status": "accepted",
                "node_id": node_id,
                "radio": radio_type,
            })
        except Exception as e:
            print(f"  [HTTP-RX] QUEUE ERROR: {e}", flush=True)
            log.warning("Queue full, dropping packet from %s: %s", node_id, e)
            self._reply(503, {"error": "gateway queue full, try again"})

    def do_GET(self):
        """Health check / status endpoint."""
        path = self.path.rstrip("/")
        print(f"  [HTTP-RX] GET {path}", flush=True)
        if path == "" or path == "/" or path == "/health":
            self._reply(200, {
                "status": "ok",
                "gateway": "MMT IoT Gateway",
                "transport": "http (test mode)",
                "endpoint": "POST /api/v1/node/<node_id>/data",
            })
        else:
            self._reply(404, {"error": "not found"})

    def _reply(self, status: int, body: dict):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(body).encode("utf-8"))


class _ExclusiveHTTPServer(HTTPServer):
    """HTTPServer that prevents port sharing on Windows.

    On Windows, SO_REUSEADDR allows multiple processes to bind the
    same port — a stale gateway process would silently steal requests.
    We disable SO_REUSEADDR so a clear 'address already in use' error
    is raised if another process is on the port.
    """
    allow_reuse_address = False      # prevent silent port sharing
    allow_reuse_port = False


class HTTPReceiver(RadioReceiver):
    """HTTP-based receiver for testing without RF hardware.

    Sensor nodes POST readings to this receiver instead of
    transmitting over LoRa/HaLow radio. The gateway processes
    them through the exact same pipeline.
    """

    def __init__(self, packet_queue: Queue,
                 host: str = "0.0.0.0", port: int = 5680):
        super().__init__("http", packet_queue)
        self._host = host
        self._port = port
        self._server: HTTPServer = None
        self._thread: threading.Thread = None
        self.packet_queue = packet_queue

    @staticmethod
    def _kill_stale_listener(host: str, port: int):
        """Check if something is already listening on port and warn."""
        try:
            sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
            sock.settimeout(1.0)
            result = sock.connect_ex((host if host != "0.0.0.0" else "127.0.0.1", port))
            sock.close()
            if result == 0:
                log.warning("=" * 60)
                log.warning("  PORT %d IS ALREADY IN USE!", port)
                log.warning("  A stale gateway process may be running.")
                log.warning("  Kill it first:  netstat -ano | findstr :%d", port)
                log.warning("  Then:           taskkill /PID <pid> /F")
                log.warning("=" * 60)
                return True
        except Exception:
            pass
        return False

    def setup(self) -> bool:
        try:
            # Check for stale listeners first
            if self._kill_stale_listener(self._host, self._port):
                log.error("Cannot start: port %d occupied by another process. "
                          "Kill the stale process and restart.", self._port)
                return False

            # Wire the handler to our queue
            _NodeHTTPHandler.packet_queue = self.packet_queue
            _NodeHTTPHandler.receiver_ref = self

            self._server = _ExclusiveHTTPServer(
                (self._host, self._port), _NodeHTTPHandler
            )
            self._server.timeout = 1.0
            log.info("HTTP receiver ready on %s:%d", self._host, self._port)
            return True
        except OSError as e:
            log.error("Cannot bind HTTP receiver on port %d: %s", self._port, e)
            log.error("  A stale gateway may be running. Kill it:")
            log.error("    netstat -ano | findstr :%d", self._port)
            log.error("    taskkill /PID <pid> /F")
            return False

    def _serve_loop(self):
        log.info("HTTP receiver listening on http://%s:%d", self._host, self._port)
        log.info("  Nodes POST to: http://%s:%d/api/v1/node/<node_id>/data",
                 self._host, self._port)
        while self._running:
            self._server.handle_request()

    def start(self):
        self._running = True
        self._thread = threading.Thread(target=self._serve_loop, daemon=True,
                                        name="http-rx")
        self._thread.start()

    def stop(self):
        self._running = False
        if self._server:
            self._server.server_close()
        if self._thread:
            self._thread.join(timeout=3)
        log.info("HTTP receiver stopped")
