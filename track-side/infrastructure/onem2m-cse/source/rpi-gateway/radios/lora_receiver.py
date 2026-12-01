"""LoRa radio receiver for Raspberry Pi.

Drives an SX1276/SX1278 (or SX1262) module connected via SPI + GPIO.
Uses the pySX127x-compatible register-level interface.

Wiring (default, configurable in config.py):
  SX127x     RPi (BCM)
  ------     ---------
  MOSI   →   GPIO 10  (SPI0 MOSI)
  MISO   →   GPIO 9   (SPI0 MISO)
  SCK    →   GPIO 11  (SPI0 SCLK)
  NSS    →   GPIO 8   (SPI0 CE0)
  RESET  →   GPIO 25
  DIO0   →   GPIO 24  (RxDone interrupt)
  VCC    →   3.3 V
  GND    →   GND
"""

import logging
import struct
import threading
import time
from queue import Queue

from .base import RadioPacket, RadioReceiver

log = logging.getLogger("radio.lora")

# SX1276 register addresses
REG_FIFO = 0x00
REG_OP_MODE = 0x01
REG_FRF_MSB = 0x06
REG_FRF_MID = 0x07
REG_FRF_LSB = 0x08
REG_PA_CONFIG = 0x09
REG_FIFO_ADDR_PTR = 0x0D
REG_FIFO_RX_BASE = 0x0F
REG_FIFO_RX_CURRENT = 0x10
REG_IRQ_FLAGS = 0x12
REG_RX_NB_BYTES = 0x13
REG_PKT_SNR = 0x19
REG_PKT_RSSI = 0x1A
REG_MODEM_CONFIG_1 = 0x1D
REG_MODEM_CONFIG_2 = 0x1E
REG_PREAMBLE_MSB = 0x20
REG_PREAMBLE_LSB = 0x21
REG_PAYLOAD_LENGTH = 0x22
REG_MODEM_CONFIG_3 = 0x26
REG_DIO_MAPPING_1 = 0x40
REG_SYNC_WORD = 0x39
REG_VERSION = 0x42

# Modes
MODE_LONG_RANGE = 0x80
MODE_SLEEP = 0x00
MODE_STDBY = 0x01
MODE_RX_CONTINUOUS = 0x05

# IRQ flags
IRQ_RX_DONE = 0x40
IRQ_PAYLOAD_CRC_ERROR = 0x20

# Bandwidth lookup
BW_MAP = {
    7800: 0, 10400: 1, 15600: 2, 20800: 3,
    31250: 4, 41700: 5, 62500: 6, 125000: 7,
    250000: 8, 500000: 9,
}


class LoRaReceiver(RadioReceiver):
    """SX1276/SX1278 LoRa receiver over RPi SPI."""

    def __init__(self, packet_queue: Queue,
                 spi_bus: int = 0, spi_cs: int = 0,
                 reset_pin: int = 25, dio0_pin: int = 24,
                 frequency: float = 868.0, sf: int = 7,
                 bw: int = 125000, cr: int = 5,
                 sync_word: int = 0x12):
        super().__init__("lora", packet_queue)
        self._spi_bus = spi_bus
        self._spi_cs = spi_cs
        self._reset_pin = reset_pin
        self._dio0_pin = dio0_pin
        self._frequency = frequency
        self._sf = sf
        self._bw = bw
        self._cr = cr
        self._sync_word = sync_word
        self._spi = None
        self._gpio = None
        self._thread: threading.Thread = None

    # ------------------------------------------------------------------
    # SPI register access
    # ------------------------------------------------------------------

    def _write_reg(self, addr: int, value: int):
        self._spi.xfer2([addr | 0x80, value])

    def _read_reg(self, addr: int) -> int:
        resp = self._spi.xfer2([addr & 0x7F, 0x00])
        return resp[1]

    def _read_fifo(self, length: int) -> bytes:
        resp = self._spi.xfer2([REG_FIFO & 0x7F] + [0x00] * length)
        return bytes(resp[1:])

    def _set_mode(self, mode: int):
        self._write_reg(REG_OP_MODE, MODE_LONG_RANGE | mode)

    # ------------------------------------------------------------------
    # Setup
    # ------------------------------------------------------------------

    def setup(self) -> bool:
        try:
            import spidev
            import RPi.GPIO as GPIO
        except ImportError:
            log.error("spidev / RPi.GPIO not available — not on a Raspberry Pi?")
            return False

        self._gpio = GPIO
        GPIO.setwarnings(False)
        GPIO.setmode(GPIO.BCM)
        GPIO.setup(self._reset_pin, GPIO.OUT)
        GPIO.setup(self._dio0_pin, GPIO.IN)

        # Hardware reset
        GPIO.output(self._reset_pin, GPIO.LOW)
        time.sleep(0.01)
        GPIO.output(self._reset_pin, GPIO.HIGH)
        time.sleep(0.05)

        # Open SPI
        self._spi = spidev.SpiDev()
        self._spi.open(self._spi_bus, self._spi_cs)
        self._spi.max_speed_hz = 5_000_000

        # Verify chip version
        version = self._read_reg(REG_VERSION)
        if version not in (0x12, 0x22):
            log.error("Unexpected SX127x version: 0x%02X", version)
            return False
        log.info("SX127x detected, version 0x%02X", version)

        # Sleep mode for config
        self._set_mode(MODE_SLEEP)
        time.sleep(0.01)

        # Set frequency
        frf = int((self._frequency * 1_000_000) / 61.035)
        self._write_reg(REG_FRF_MSB, (frf >> 16) & 0xFF)
        self._write_reg(REG_FRF_MID, (frf >> 8) & 0xFF)
        self._write_reg(REG_FRF_LSB, frf & 0xFF)

        # Modem config 1: BW + CR + implicit header off
        bw_val = BW_MAP.get(self._bw, 7)
        mc1 = (bw_val << 4) | ((self._cr - 4) << 1) | 0x00
        self._write_reg(REG_MODEM_CONFIG_1, mc1)

        # Modem config 2: SF + CRC on
        mc2 = (self._sf << 4) | 0x04
        self._write_reg(REG_MODEM_CONFIG_2, mc2)

        # Modem config 3: LNA auto gain
        self._write_reg(REG_MODEM_CONFIG_3, 0x04)

        # Preamble length 8
        self._write_reg(REG_PREAMBLE_MSB, 0x00)
        self._write_reg(REG_PREAMBLE_LSB, 0x08)

        # Sync word
        self._write_reg(REG_SYNC_WORD, self._sync_word)

        # Max payload
        self._write_reg(REG_PAYLOAD_LENGTH, 0xFF)

        # DIO0 = RxDone
        self._write_reg(REG_DIO_MAPPING_1, 0x00)

        # PA config (low power for RX, doesn't matter much)
        self._write_reg(REG_PA_CONFIG, 0x70)

        log.info("LoRa configured: %.1f MHz, SF%d, BW %d Hz, CR 4/%d",
                 self._frequency, self._sf, self._bw, self._cr)
        return True

    # ------------------------------------------------------------------
    # Receive loop
    # ------------------------------------------------------------------

    def _read_packet(self) -> RadioPacket | None:
        """Read one packet from the FIFO after RxDone IRQ."""
        irq = self._read_reg(REG_IRQ_FLAGS)
        # Clear all IRQ flags
        self._write_reg(REG_IRQ_FLAGS, 0xFF)

        if not (irq & IRQ_RX_DONE):
            return None
        if irq & IRQ_PAYLOAD_CRC_ERROR:
            log.debug("CRC error, dropping packet")
            return None

        # Read payload
        current_addr = self._read_reg(REG_FIFO_RX_CURRENT)
        self._write_reg(REG_FIFO_ADDR_PTR, current_addr)
        nb = self._read_reg(REG_RX_NB_BYTES)
        payload = self._read_fifo(nb)

        # RSSI and SNR
        raw_rssi = self._read_reg(REG_PKT_RSSI)
        raw_snr = self._read_reg(REG_PKT_SNR)
        snr = (raw_snr if raw_snr < 128 else raw_snr - 256) / 4.0
        rssi = -157 + raw_rssi if snr >= 0 else -157 + raw_rssi + snr

        # Extract node_id from the first 4 bytes of payload (uint32 big-endian)
        # Remaining bytes are sensor data
        if len(payload) < 5:
            log.debug("Packet too short (%d bytes), skipping", len(payload))
            return None

        node_id_num = struct.unpack(">I", payload[:4])[0]
        node_id = f"node-{node_id_num:04X}"
        data_bytes = payload[4:]

        return RadioPacket(
            node_id=node_id,
            payload=data_bytes,
            radio="lora",
            rssi=round(rssi, 1),
            snr=round(snr, 1),
            frequency=self._frequency,
        )

    def _rx_loop(self):
        """Blocking receive loop — runs in a dedicated thread."""
        log.info("LoRa RX loop started, listening on %.1f MHz", self._frequency)

        # Enter continuous RX mode
        self._write_reg(REG_FIFO_RX_BASE, 0x00)
        self._write_reg(REG_FIFO_ADDR_PTR, 0x00)
        self._set_mode(MODE_RX_CONTINUOUS)

        while self._running:
            # Poll DIO0 (RxDone) — IRQ-driven would be better but polling
            # is simpler and reliable at typical LoRa data rates
            if self._gpio.input(self._dio0_pin):
                pkt = self._read_packet()
                if pkt:
                    log.info("LoRa RX: node=%s, %d bytes, RSSI=%.1f, SNR=%.1f",
                             pkt.node_id, len(pkt.payload), pkt.rssi, pkt.snr)
                    self._enqueue(pkt)
                # Re-enter RX
                self._set_mode(MODE_RX_CONTINUOUS)
            else:
                time.sleep(0.01)  # 10ms poll interval

    # ------------------------------------------------------------------
    # Lifecycle
    # ------------------------------------------------------------------

    def start(self):
        self._running = True
        self._thread = threading.Thread(target=self._rx_loop, daemon=True,
                                        name="lora-rx")
        self._thread.start()

    def stop(self):
        self._running = False
        if self._thread:
            self._thread.join(timeout=3)
        if self._spi:
            self._set_mode(MODE_SLEEP)
            self._spi.close()
        if self._gpio:
            self._gpio.cleanup(self._dio0_pin)
            self._gpio.cleanup(self._reset_pin)
        log.info("LoRa receiver stopped")
