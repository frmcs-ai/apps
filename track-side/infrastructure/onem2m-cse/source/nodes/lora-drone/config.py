"""LoRa Drone Node — Configuration.

Agricultural spray drone connected via LoRa for telemetry.
Reports: GPS position, altitude, speed, battery, pesticide tank level,
         spray status, and mission progress.

All settings can be overridden via environment variables.
"""

import os

# ---------------------------------------------------------------------------
# Node identity
# ---------------------------------------------------------------------------
NODE_ID = os.getenv("NODE_ID", "drone-01")
NODE_TYPE = "lora-drone"

# ---------------------------------------------------------------------------
# CSE connection (REST over HTTP for testing; replaced by LoRa RF later)
# ---------------------------------------------------------------------------
CSE_BASE_URL = os.getenv("CSE_BASE_URL", "http://localhost:8000")
CSE_ID = os.getenv("CSE_ID", "id-in")
API_KEY = os.getenv("API_KEY", "")

# ---------------------------------------------------------------------------
# Telemetry interval (faster for drone — real-time tracking)
# ---------------------------------------------------------------------------
INTERVAL = float(os.getenv("INTERVAL", "5.0"))

# ---------------------------------------------------------------------------
# Drone specifications
# ---------------------------------------------------------------------------
# Battery
BATTERY_CAPACITY_MAH = int(os.getenv("BATTERY_CAPACITY_MAH", "22000"))
BATTERY_VOLTAGE = float(os.getenv("BATTERY_VOLTAGE", "22.2"))  # 6S LiPo

# Pesticide tank
TANK_CAPACITY_LITERS = float(os.getenv("TANK_CAPACITY_LITERS", "16.0"))
SPRAY_RATE_LPM = float(os.getenv("SPRAY_RATE_LPM", "2.5"))  # liters per minute

# Flight parameters
MAX_SPEED_MS = float(os.getenv("MAX_SPEED_MS", "10.0"))       # m/s cruise
MAX_ALTITUDE_M = float(os.getenv("MAX_ALTITUDE_M", "30.0"))
SPRAY_ALTITUDE_M = float(os.getenv("SPRAY_ALTITUDE_M", "3.0"))
SWATH_WIDTH_M = float(os.getenv("SWATH_WIDTH_M", "5.0"))      # spray width

# Mission field (rectangular area for simulation)
FIELD_CENTER_LAT = float(os.getenv("FIELD_CENTER_LAT", "12.9716"))   # Bangalore area
FIELD_CENTER_LNG = float(os.getenv("FIELD_CENTER_LNG", "77.5946"))
FIELD_SIZE_M = float(os.getenv("FIELD_SIZE_M", "200.0"))  # 200m x 200m

# ---------------------------------------------------------------------------
# LoRa radio (for future RF transport)
# ---------------------------------------------------------------------------
LORA_FREQUENCY = float(os.getenv("LORA_FREQUENCY", "868.0"))
LORA_SF = int(os.getenv("LORA_SF", "7"))       # Low SF for faster updates
LORA_TX_POWER = int(os.getenv("LORA_TX_POWER", "20"))  # Max power for range

# ---------------------------------------------------------------------------
# Logging
# ---------------------------------------------------------------------------
LOG_LEVEL = os.getenv("LOG_LEVEL", "INFO")
