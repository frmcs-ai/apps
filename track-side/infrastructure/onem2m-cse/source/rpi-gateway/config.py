"""Raspberry Pi IoT Gateway — Configuration.

All settings can be overridden via environment variables.

Architecture:
  - AE_NAME is the APPLICATION (e.g. CSmartAgri) — created by admin on CSE
  - GATEWAY_ID is this physical device — just a relay, NOT an AE
  - Multiple gateways can serve the same application
  - Node data lands at: /{CSE_ID}/{AE_NAME}/{node_id}/data

Auto-detects platform:
  - On Raspberry Pi (Linux + GPIO): LoRa enabled, HTTP receiver disabled
  - On Windows/Mac/other (dev):      LoRa disabled, HTTP receiver enabled
"""

import os
import platform

# Auto-detect: are we running on a Raspberry Pi?
_ON_RPI = False
if platform.system() == "Linux":
    try:
        with open("/proc/device-tree/model", "r") as f:
            _ON_RPI = "raspberry pi" in f.read().lower()
    except FileNotFoundError:
        pass

# ---------------------------------------------------------------------------
# Gateway identity (this physical device — NOT the AE)
# ---------------------------------------------------------------------------
GATEWAY_ID = os.getenv("GATEWAY_ID", "rpi-gw01")

# ---------------------------------------------------------------------------
# CSE connection (where sensor data is forwarded)
# ---------------------------------------------------------------------------
CSE_BASE_URL = os.getenv("CSE_BASE_URL", "http://localhost:8000")
# Production: https://m2m.makemytechnology.com
CSE_ID = os.getenv("CSE_ID", "id-in")

# ---------------------------------------------------------------------------
# Application Entity — the APPLICATION this gateway serves
# Admin creates the AE on the CSE first, then gateways point to it.
# Multiple gateways can serve the same AE.
# ---------------------------------------------------------------------------
AE_NAME = os.getenv("AE_NAME", "CSmartAgri")
AE_API = os.getenv("AE_API", "N.com.makemytechnology.smart-agriculture")
AE_LABELS = ["agriculture", "iot", "smart-farm"]

# oneM2M originator header (use AE name, not gateway ID)
ORIGINATOR = os.getenv("ORIGINATOR", AE_NAME)

# API key for CSE authentication (multi-tenancy)
# Obtain from admin: POST /admin/api-keys
API_KEY = os.getenv("API_KEY", "")

# ---------------------------------------------------------------------------
# Radio interfaces — enable/disable per deployment
# Auto: LoRa ON on RPi, OFF on Windows/Mac (no SPI/GPIO hardware)
# ---------------------------------------------------------------------------
LORA_ENABLED = os.getenv("LORA_ENABLED", "true" if _ON_RPI else "false").lower() == "true"
HALOW_ENABLED = os.getenv("HALOW_ENABLED", "false").lower() == "true"

# LoRa SPI settings (Raspberry Pi SPI bus)
LORA_SPI_BUS = int(os.getenv("LORA_SPI_BUS", "0"))
LORA_SPI_CS = int(os.getenv("LORA_SPI_CS", "0"))         # CE0 = GPIO8
LORA_RESET_PIN = int(os.getenv("LORA_RESET_PIN", "25"))   # BCM 25
LORA_DIO0_PIN = int(os.getenv("LORA_DIO0_PIN", "24"))     # BCM 24 (RX done IRQ)
LORA_FREQUENCY = float(os.getenv("LORA_FREQUENCY", "868.0"))  # MHz (868 EU, 915 US/IN)
LORA_SF = int(os.getenv("LORA_SF", "7"))                  # Spreading Factor 7-12
LORA_BW = int(os.getenv("LORA_BW", "125000"))             # Bandwidth Hz
LORA_CR = int(os.getenv("LORA_CR", "5"))                  # Coding Rate 4/5
LORA_SYNC_WORD = int(os.getenv("LORA_SYNC_WORD", "0x12"), 0)

# Wi-Fi HaLow (IEEE 802.11ah) — listens for UDP datagrams from HaLow nodes
HALOW_LISTEN_HOST = os.getenv("HALOW_LISTEN_HOST", "0.0.0.0")
HALOW_LISTEN_PORT = int(os.getenv("HALOW_LISTEN_PORT", "5683"))  # CoAP default

# HTTP test receiver — nodes POST sensor data over REST instead of RF
# Auto: ON on Windows/Mac (dev mode), OFF on RPi (use real radios)
# Nodes send: POST http://gateway:5680/api/v1/node/{node_id}/data
HTTP_RECEIVER_ENABLED = os.getenv("HTTP_RECEIVER_ENABLED", "false" if _ON_RPI else "true").lower() == "true"
HTTP_RECEIVER_HOST = os.getenv("HTTP_RECEIVER_HOST", "0.0.0.0")
HTTP_RECEIVER_PORT = int(os.getenv("HTTP_RECEIVER_PORT", "5680"))

# ---------------------------------------------------------------------------
# Forwarder settings
# ---------------------------------------------------------------------------
FORWARD_QUEUE_SIZE = int(os.getenv("FORWARD_QUEUE_SIZE", "500"))
FORWARD_RETRY_INTERVAL = float(os.getenv("FORWARD_RETRY_INTERVAL", "5.0"))
FORWARD_BATCH_SIZE = int(os.getenv("FORWARD_BATCH_SIZE", "10"))
HTTP_TIMEOUT = float(os.getenv("HTTP_TIMEOUT", "10.0"))

# ---------------------------------------------------------------------------
# Logging
# ---------------------------------------------------------------------------
LOG_LEVEL = os.getenv("LOG_LEVEL", "INFO")
