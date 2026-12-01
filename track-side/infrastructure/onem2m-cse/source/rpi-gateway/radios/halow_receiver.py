"""Wi-Fi HaLow (802.11ah) receiver.

HaLow IoT nodes send JSON-encoded UDP datagrams to the gateway.
This receiver binds a UDP socket and decodes incoming frames.

Expected UDP payload format (JSON):
{
    "node_id": "halow-0012",
    "sensors": {
        "temperature": 25.3,
        "humidity": 65.0
    }
}

Or raw binary with a 4-byte node ID prefix (same as LoRa format).
"""

import json
import logging
import socket
import struct
import threading
from queue import Queue

from .base import RadioPacket, RadioReceiver

log = logging.getLogger("radio.halow")


class HaLowReceiver(RadioReceiver):
    """UDP-based Wi-Fi HaLow receiver."""

    def __init__(self, packet_queue: Queue,
                 host: str = "0.0.0.0", port: int = 5683):
        super().__init__("halow", packet_queue)
        self._host = host
        self._port = port
        self._sock: socket.socket = None
        self._thread: threading.Thread = None

    def setup(self) -> bool:
        try:
            self._sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            self._sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            self._sock.bind((self._host, self._port))
            self._sock.settimeout(1.0)  # 1s timeout for clean shutdown
            log.info("HaLow UDP socket bound to %s:%d", self._host, self._port)
            return True
        except OSError as e:
            log.error("Cannot bind HaLow UDP socket: %s", e)
            return False

    def _parse_datagram(self, data: bytes, addr: tuple) -> RadioPacket | None:
        """Parse a UDP datagram into a RadioPacket.

        Supports two formats:
        1. JSON: {"node_id": "...", "sensors": {...}}
        2. Binary: 4-byte node ID (uint32 BE) + raw sensor bytes
        """
        # Try JSON first
        try:
            obj = json.loads(data)
            node_id = obj.get("node_id", f"halow-{addr[0]}")
            # Re-encode the sensors dict (or whole object) as payload bytes
            sensors = obj.get("sensors", obj)
            payload = json.dumps(sensors).encode()
            return RadioPacket(
                node_id=str(node_id),
                payload=payload,
                radio="halow",
                rssi=obj.get("rssi"),
            )
        except (json.JSONDecodeError, UnicodeDecodeError):
            pass

        # Binary format: [4-byte node_id][payload]
        if len(data) >= 5:
            node_id_num = struct.unpack(">I", data[:4])[0]
            return RadioPacket(
                node_id=f"halow-{node_id_num:04X}",
                payload=data[4:],
                radio="halow",
            )

        log.debug("HaLow datagram too short (%d bytes) from %s", len(data), addr)
        return None

    def _rx_loop(self):
        log.info("HaLow RX loop started, listening on UDP %s:%d",
                 self._host, self._port)
        while self._running:
            try:
                data, addr = self._sock.recvfrom(4096)
                pkt = self._parse_datagram(data, addr)
                if pkt:
                    log.info("HaLow RX: node=%s, %d bytes from %s",
                             pkt.node_id, len(pkt.payload), addr[0])
                    self._enqueue(pkt)
            except socket.timeout:
                continue
            except OSError:
                if self._running:
                    log.exception("HaLow socket error")
                break

    def start(self):
        self._running = True
        self._thread = threading.Thread(target=self._rx_loop, daemon=True,
                                        name="halow-rx")
        self._thread.start()

    def stop(self):
        self._running = False
        if self._sock:
            self._sock.close()
        if self._thread:
            self._thread.join(timeout=3)
        log.info("HaLow receiver stopped")
