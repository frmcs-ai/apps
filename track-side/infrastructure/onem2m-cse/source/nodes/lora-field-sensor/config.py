"""LoRa Field Sensor Node — Configuration.

Multi-sensor agriculture field node connected via LoRa.
Monitors: temperature, soil moisture, ambient light, NPK nutrients.

All settings can be overridden via environment variables.
"""

import os

# ---------------------------------------------------------------------------
# Node identity
# ---------------------------------------------------------------------------
NODE_ID = os.getenv("NODE_ID", "field-sensor-01")
NODE_TYPE = "lora-field-sensor"

# ---------------------------------------------------------------------------
# CSE connection (REST over HTTP for testing; replaced by LoRa RF later)
# ---------------------------------------------------------------------------
CSE_BASE_URL = os.getenv("CSE_BASE_URL", "http://localhost:8000")
CSE_ID = os.getenv("CSE_ID", "id-in")

# API key for tenant-scoped access
# Obtain from admin: POST /admin/api-keys
API_KEY = os.getenv("API_KEY", "")

# ---------------------------------------------------------------------------
# Sensor reading interval
# ---------------------------------------------------------------------------
INTERVAL = float(os.getenv("INTERVAL", "10.0"))  # seconds

# ---------------------------------------------------------------------------
# Sensor configuration
# ---------------------------------------------------------------------------
# Temperature (DHT22 or DS18B20)
TEMP_ENABLED = os.getenv("TEMP_ENABLED", "true").lower() == "true"
TEMP_MIN = float(os.getenv("TEMP_MIN", "18.0"))   # realistic range for simulation
TEMP_MAX = float(os.getenv("TEMP_MAX", "42.0"))

# Soil moisture (capacitive sensor)
MOISTURE_ENABLED = os.getenv("MOISTURE_ENABLED", "true").lower() == "true"
MOISTURE_MIN = float(os.getenv("MOISTURE_MIN", "10.0"))
MOISTURE_MAX = float(os.getenv("MOISTURE_MAX", "90.0"))

# Ambient light (BH1750 lux sensor)
LIGHT_ENABLED = os.getenv("LIGHT_ENABLED", "true").lower() == "true"
LIGHT_MIN = float(os.getenv("LIGHT_MIN", "0.0"))
LIGHT_MAX = float(os.getenv("LIGHT_MAX", "120000.0"))  # full sunlight ~ 100k lux

# NPK nutrient sensor (RS485 soil NPK)
NPK_ENABLED = os.getenv("NPK_ENABLED", "true").lower() == "true"
NPK_N_RANGE = (30, 200)   # mg/kg
NPK_P_RANGE = (10, 100)
NPK_K_RANGE = (50, 300)

# ---------------------------------------------------------------------------
# LoRa radio settings (for future RF transport)
# ---------------------------------------------------------------------------
LORA_FREQUENCY = float(os.getenv("LORA_FREQUENCY", "868.0"))
LORA_SF = int(os.getenv("LORA_SF", "10"))        # Higher SF for longer range
LORA_TX_POWER = int(os.getenv("LORA_TX_POWER", "14"))  # dBm

# ---------------------------------------------------------------------------
# Logging
# ---------------------------------------------------------------------------
LOG_LEVEL = os.getenv("LOG_LEVEL", "INFO")
