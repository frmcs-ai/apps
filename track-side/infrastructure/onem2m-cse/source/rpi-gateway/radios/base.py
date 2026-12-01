"""Abstract base class for radio receivers.

Every radio technology (LoRa, Wi-Fi HaLow, Zigbee, ...) implements this
interface so the gateway orchestrator can treat them uniformly.
"""

from abc import ABC, abstractmethod
from dataclasses import dataclass, field
from datetime import datetime, timezone
from queue import Queue
from typing import Optional


@dataclass
class RadioPacket:
    """A raw packet received from an IoT node over a radio interface."""
    node_id: str                        # Unique identifier of the sending node
    payload: bytes                      # Raw payload bytes
    radio: str                          # Radio type: "lora", "halow", etc.
    rssi: Optional[float] = None        # Signal strength (dBm)
    snr: Optional[float] = None         # Signal-to-noise ratio (dB, LoRa only)
    frequency: Optional[float] = None   # MHz
    timestamp: datetime = field(default_factory=lambda: datetime.now(timezone.utc))


class RadioReceiver(ABC):
    """Base class for all radio receivers."""

    def __init__(self, name: str, packet_queue: Queue):
        self.name = name
        self._queue = packet_queue
        self._running = False

    @abstractmethod
    def setup(self) -> bool:
        """Initialise hardware. Return True on success."""

    @abstractmethod
    def start(self):
        """Start receiving packets (runs in its own thread)."""

    @abstractmethod
    def stop(self):
        """Stop receiving and release hardware resources."""

    def _enqueue(self, packet: RadioPacket):
        """Put a received packet onto the shared queue for forwarding."""
        try:
            self._queue.put_nowait(packet)
        except Exception:
            pass  # Queue full — drop oldest-style handled by caller if needed
