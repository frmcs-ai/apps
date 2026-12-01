"""LoRa Borewell Node — Configuration.

Monitors borewell water level and controls the pump motor.
Sensors: ultrasonic water level, motor ON/OFF relay, flow meter.

All settings can be overridden via environment variables.
"""

import os

# ---------------------------------------------------------------------------
# Node identity
# ---------------------------------------------------------------------------
NODE_ID = os.getenv("NODE_ID", "borewell-01")
NODE_TYPE = "lora-borewell"

# ---------------------------------------------------------------------------
# CSE connection (REST over HTTP for testing; replaced by LoRa RF later)
# ---------------------------------------------------------------------------
CSE_BASE_URL = os.getenv("CSE_BASE_URL", "http://localhost:8000")
CSE_ID = os.getenv("CSE_ID", "id-in")
API_KEY = os.getenv("API_KEY", "")

# ---------------------------------------------------------------------------
# Sensor reading interval
# ---------------------------------------------------------------------------
INTERVAL = float(os.getenv("INTERVAL", "10.0"))

# ---------------------------------------------------------------------------
# Borewell configuration
# ---------------------------------------------------------------------------
# Borewell depth (meters from ground level)
BOREWELL_DEPTH = float(os.getenv("BOREWELL_DEPTH", "30.0"))

# Water level thresholds for auto-pump control
WATER_LOW_THRESHOLD = float(os.getenv("WATER_LOW_THRESHOLD", "5.0"))   # meters — pump ON
WATER_HIGH_THRESHOLD = float(os.getenv("WATER_HIGH_THRESHOLD", "20.0"))  # meters — pump OFF

# Pump motor rating
PUMP_HP = float(os.getenv("PUMP_HP", "5.0"))
PUMP_FLOW_RATE = float(os.getenv("PUMP_FLOW_RATE", "15.0"))  # liters/min at rated head

# Tank capacity (liters) — overhead storage
TANK_CAPACITY = float(os.getenv("TANK_CAPACITY", "5000.0"))

# ---------------------------------------------------------------------------
# LoRa radio (for future RF transport)
# ---------------------------------------------------------------------------
LORA_FREQUENCY = float(os.getenv("LORA_FREQUENCY", "868.0"))
LORA_SF = int(os.getenv("LORA_SF", "10"))
LORA_TX_POWER = int(os.getenv("LORA_TX_POWER", "14"))

# ---------------------------------------------------------------------------
# Logging
# ---------------------------------------------------------------------------
LOG_LEVEL = os.getenv("LOG_LEVEL", "INFO")
