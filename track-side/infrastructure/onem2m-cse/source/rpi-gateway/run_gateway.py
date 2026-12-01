#!/usr/bin/env python3
"""MMT IoT Gateway — Raspberry Pi entry point.

Receives sensor data from IoT nodes over LoRa / Wi-Fi HaLow radio
and forwards it to the MMT oneM2M CSE via HTTP.

Architecture:
  ┌─────────────┐     ┌──────────────┐     ┌──────────────┐
  │ LoRa Radio  │────▶│              │     │              │
  │ (SX1276)    │     │  Packet      │     │  Data        │     ┌──────────┐
  └─────────────┘     │  Queue       │────▶│  Forwarder   │────▶│ CSE      │
  ┌─────────────┐     │              │     │  (HTTP)      │     │ (cloud)  │
  │ HaLow Radio │────▶│  parse →     │     │              │     └──────────┘
  │ (UDP)       │     │  enqueue     │     │              │
  └─────────────┘     └──────────────┘     └──────────────┘

Usage:
    python run_gateway.py
    python run_gateway.py --simulate          # Simulate radio packets (no hardware)
    LORA_ENABLED=false python run_gateway.py  # HaLow only
"""

import argparse
import json
import logging
import os
import random
import signal
import struct
import sys
import threading
import time
from datetime import datetime, timezone
from queue import Queue

import config
from forwarder import DataForwarder
from onem2m_client import OneM2MClient
from packet_parser import parse_packet
from radios.base import RadioPacket

log = logging.getLogger("gateway")


def _win_terminate_batch():
    """Exit on Windows without the 'Terminate batch job (Y/N)?' prompt.

    Sends CTRL_BREAK_EVENT to the process group.  CMD terminates a batch
    immediately on CTRL_BREAK (unlike CTRL_C which always prompts).
    """
    if sys.platform != "win32":
        return
    import ctypes
    kernel32 = ctypes.windll.kernel32
    kernel32.SetConsoleCtrlHandler(None, 1)   # ignore events for this process
    kernel32.GenerateConsoleCtrlEvent(1, 0)   # 1 = CTRL_BREAK_EVENT
    os._exit(0)


def setup_logging():
    level = getattr(logging, config.LOG_LEVEL.upper(), logging.INFO)
    fmt = "%(asctime)s [%(name)-14s] %(levelname)-5s %(message)s"
    logging.basicConfig(level=level, format=fmt, datefmt="%H:%M:%S")


# ----------------------------------------------------------------------
# Packet processing thread (between radio queue and data queue)
# ----------------------------------------------------------------------

class PacketProcessor:
    """Reads raw RadioPackets, parses them, and puts sensor dicts
    onto the data queue for the forwarder."""

    def __init__(self, radio_queue: Queue, data_queue: Queue):
        self._radio_q = radio_queue
        self._data_q = data_queue
        self._running = False
        self._thread: threading.Thread = None
        self._stats = {"received": 0, "parsed": 0, "dropped": 0}

    def start(self):
        self._running = True
        self._thread = threading.Thread(target=self._run, daemon=True,
                                        name="parser")
        self._thread.start()

    def stop(self):
        self._running = False
        if self._thread:
            self._thread.join(timeout=3)

    @property
    def stats(self):
        return dict(self._stats)

    def _run(self):
        log.info("Packet processor started")
        while self._running:
            try:
                pkt: RadioPacket = self._radio_q.get(timeout=1.0)
            except Exception:
                continue

            self._stats["received"] += 1
            reading = parse_packet(pkt)
            if reading:
                self._data_q.put(reading)
                self._stats["parsed"] += 1
            else:
                self._stats["dropped"] += 1
                log.debug("Unparseable packet from %s (%s), dropped",
                          pkt.node_id, pkt.radio)


# ----------------------------------------------------------------------
# Simulator (for development / testing without hardware)
# ----------------------------------------------------------------------

class RadioSimulator:
    """Generates fake RadioPackets for testing without LoRa/HaLow hardware."""

    NODES = [
        ("node-0001", "lora",  ["temperature_c", "humidity_pct", "soil_moisture_pct"]),
        ("node-0002", "lora",  ["temperature_c", "humidity_pct", "battery_v"]),
        ("node-0003", "lora",  ["water_level_m", "pump_on", "flow_lpm"]),
        ("halow-0010", "halow", ["temperature_c", "pressure_hpa", "light_lux"]),
        ("halow-0011", "halow", ["co2_ppm", "humidity_pct", "battery_v"]),
    ]

    def __init__(self, packet_queue: Queue, interval: float = 5.0):
        self._queue = packet_queue
        self._interval = interval
        self._running = False
        self._thread: threading.Thread = None

    def _generate(self):
        """Generate one round of simulated packets."""
        sensor_ranges = {
            "temperature_c": (15.0, 45.0),
            "humidity_pct": (20.0, 95.0),
            "soil_moisture_pct": (10.0, 80.0),
            "water_level_m": (0.5, 8.0),
            "battery_v": (2.8, 4.2),
            "pressure_hpa": (990, 1025),
            "light_lux": (100, 80000),
            "co2_ppm": (400, 2000),
            "pump_on": (0, 1),
            "flow_lpm": (0, 25.0),
        }

        for node_id, radio, sensors in self.NODES:
            data = {}
            for s in sensors:
                lo, hi = sensor_ranges[s]
                if s == "pump_on":
                    data[s] = random.choice([True, False])
                else:
                    data[s] = round(random.uniform(lo, hi), 1)

            payload = json.dumps(data).encode()
            pkt = RadioPacket(
                node_id=node_id,
                payload=payload,
                radio=radio,
                rssi=round(random.uniform(-120, -40), 1),
                snr=round(random.uniform(-5, 15), 1) if radio == "lora" else None,
            )
            self._queue.put(pkt)

    def _run(self):
        log.info("Radio simulator started (%d nodes, %.1fs interval)",
                 len(self.NODES), self._interval)
        while self._running:
            self._generate()
            time.sleep(self._interval)

    def start(self):
        self._running = True
        self._thread = threading.Thread(target=self._run, daemon=True,
                                        name="simulator")
        self._thread.start()

    def stop(self):
        self._running = False
        if self._thread:
            self._thread.join(timeout=3)


# ----------------------------------------------------------------------
# Status reporter
# ----------------------------------------------------------------------

class StatusReporter:
    """Periodically logs gateway stats."""

    def __init__(self, processor: PacketProcessor, interval: float = 30.0):
        self._processor = processor
        self._interval = interval
        self._running = False
        self._thread: threading.Thread = None

    def _run(self):
        while self._running:
            time.sleep(self._interval)
            if self._running:
                s = self._processor.stats
                log.info("Stats: received=%d, parsed=%d, dropped=%d",
                         s["received"], s["parsed"], s["dropped"])

    def start(self):
        self._running = True
        self._thread = threading.Thread(target=self._run, daemon=True,
                                        name="status")
        self._thread.start()

    def stop(self):
        self._running = False
        if self._thread:
            self._thread.join(timeout=3)


# ----------------------------------------------------------------------
# Main
# ----------------------------------------------------------------------

def main():
    parser = argparse.ArgumentParser(
        description="MMT IoT Gateway — Raspberry Pi data forwarder",
    )
    parser.add_argument("--simulate", action="store_true",
                        help="Simulate radio packets (no hardware needed)")
    parser.add_argument("--sim-interval", type=float, default=5.0,
                        help="Simulated packet interval in seconds (default: 5)")
    parser.add_argument("--cse-url", default=None,
                        help=f"CSE base URL (default: {config.CSE_BASE_URL})")
    parser.add_argument("--gateway-id", default=None,
                        help=f"Gateway ID (default: {config.GATEWAY_ID})")
    parser.add_argument("--ae-name", default=None,
                        help=f"Application AE name (default: {config.AE_NAME})")
    parser.add_argument("--api-key", default=None,
                        help="API key for CSE tenant auth (or set API_KEY env var)")
    args = parser.parse_args()

    setup_logging()

    # Override config from CLI args
    if args.cse_url:
        config.CSE_BASE_URL = args.cse_url
    if args.gateway_id:
        config.GATEWAY_ID = args.gateway_id
    if args.ae_name:
        config.AE_NAME = args.ae_name
        config.ORIGINATOR = args.ae_name
    if args.api_key:
        config.API_KEY = args.api_key

    log.info("=" * 60)
    log.info("MMT IoT Gateway — MakeMyTechnology")
    log.info("=" * 60)
    log.info("Gateway ID  : %s", config.GATEWAY_ID)
    log.info("Application : %s", config.AE_NAME)
    log.info("CSE URL     : %s", config.CSE_BASE_URL)
    log.info("CSE ID      : %s", config.CSE_ID)
    log.info("LoRa        : %s", "enabled" if config.LORA_ENABLED else "disabled")
    log.info("HaLow       : %s", "enabled" if config.HALOW_ENABLED else "disabled")
    log.info("HTTP Rx     : %s", "enabled" if config.HTTP_RECEIVER_ENABLED else "disabled")
    log.info("Simulate    : %s", "yes" if args.simulate else "no")
    log.info("=" * 60)

    # Queues
    radio_queue = Queue(maxsize=config.FORWARD_QUEUE_SIZE)
    data_queue = Queue(maxsize=config.FORWARD_QUEUE_SIZE)

    # oneM2M client
    client = OneM2MClient()

    # Wait for CSE to be reachable
    log.info("Connecting to CSE at %s ...", config.CSE_BASE_URL)
    for attempt in range(1, 31):
        if client.check_cse():
            break
        log.warning("CSE not reachable (attempt %d/30), retrying in 5s...", attempt)
        time.sleep(5)
    else:
        log.error("Cannot reach CSE after 30 attempts, exiting")
        sys.exit(1)

    # Verify the application AE exists (admin must create it first)
    if not client.verify_ae():
        log.error("Application AE '%s' not found on CSE.", config.AE_NAME)
        log.error("Admin must create it first:")
        log.error("  python scripts/create_app.py --name %s --tenant FarmCo", config.AE_NAME)
        sys.exit(1)
    log.info("Gateway '%s' serving application '%s'", config.GATEWAY_ID, config.AE_NAME)

    # Packet processor
    processor = PacketProcessor(radio_queue, data_queue)
    processor.start()

    # Data forwarder
    forwarder = DataForwarder(data_queue, client)
    forwarder.start()

    # Status reporter
    reporter = StatusReporter(processor)
    reporter.start()

    # Radio receivers (or simulator)
    receivers = []
    simulator = None

    if args.simulate:
        simulator = RadioSimulator(radio_queue, interval=args.sim_interval)
        simulator.start()
    else:
        if config.LORA_ENABLED:
            from radios.lora_receiver import LoRaReceiver
            lora = LoRaReceiver(
                radio_queue,
                spi_bus=config.LORA_SPI_BUS,
                spi_cs=config.LORA_SPI_CS,
                reset_pin=config.LORA_RESET_PIN,
                dio0_pin=config.LORA_DIO0_PIN,
                frequency=config.LORA_FREQUENCY,
                sf=config.LORA_SF,
                bw=config.LORA_BW,
                cr=config.LORA_CR,
                sync_word=config.LORA_SYNC_WORD,
            )
            if lora.setup():
                lora.start()
                receivers.append(lora)
            else:
                log.error("LoRa setup failed")

        if config.HALOW_ENABLED:
            from radios.halow_receiver import HaLowReceiver
            halow = HaLowReceiver(
                radio_queue,
                host=config.HALOW_LISTEN_HOST,
                port=config.HALOW_LISTEN_PORT,
            )
            if halow.setup():
                halow.start()
                receivers.append(halow)
            else:
                log.error("HaLow setup failed")

        if config.HTTP_RECEIVER_ENABLED:
            from radios.http_receiver import HTTPReceiver
            http_rx = HTTPReceiver(
                radio_queue,
                host=config.HTTP_RECEIVER_HOST,
                port=config.HTTP_RECEIVER_PORT,
            )
            if http_rx.setup():
                http_rx.start()
                receivers.append(http_rx)
            else:
                log.error("HTTP receiver setup failed")

    if not receivers and not simulator:
        log.error("No radio receivers active and not in simulate mode, exiting")
        sys.exit(1)

    # Graceful shutdown
    shutdown_event = threading.Event()

    def _shutdown(signum, frame):
        log.info("Shutdown signal received (%s)", signal.Signals(signum).name)
        shutdown_event.set()

    signal.signal(signal.SIGINT, _shutdown)
    signal.signal(signal.SIGTERM, _shutdown)

    log.info("Gateway running. Press Ctrl+C to stop.")
    # Use timeout loop so signal handlers fire on Windows
    while not shutdown_event.is_set():
        shutdown_event.wait(timeout=0.5)

    # Cleanup
    log.info("Shutting down...")
    if simulator:
        simulator.stop()
    for r in receivers:
        r.stop()
    reporter.stop()
    processor.stop()
    forwarder.stop()
    client.close()
    log.info("Gateway stopped. Goodbye.")
    _win_terminate_batch()


if __name__ == "__main__":
    main()
