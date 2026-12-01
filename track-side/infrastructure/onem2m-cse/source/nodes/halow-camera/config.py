"""Wi-Fi HaLow Camera Node — Configuration.

Long-range Wi-Fi (802.11ah) camera node for agricultural surveillance.
Captures images and reports: camera status, image metadata,
environment conditions (integrated temp/humidity), motion detection.

All settings can be overridden via environment variables.
"""

import os

# ---------------------------------------------------------------------------
# Node identity
# ---------------------------------------------------------------------------
NODE_ID = os.getenv("NODE_ID", "camera-01")
NODE_TYPE = "halow-camera"

# ---------------------------------------------------------------------------
# CSE connection (REST over HTTP for testing; replaced by HaLow RF later)
# ---------------------------------------------------------------------------
CSE_BASE_URL = os.getenv("CSE_BASE_URL", "http://localhost:8000")
CSE_ID = os.getenv("CSE_ID", "id-in")
API_KEY = os.getenv("API_KEY", "")

# ---------------------------------------------------------------------------
# Telemetry interval
# ---------------------------------------------------------------------------
INTERVAL = float(os.getenv("INTERVAL", "15.0"))

# ---------------------------------------------------------------------------
# Camera configuration
# ---------------------------------------------------------------------------
# Resolution
CAMERA_WIDTH = int(os.getenv("CAMERA_WIDTH", "1920"))
CAMERA_HEIGHT = int(os.getenv("CAMERA_HEIGHT", "1080"))
CAMERA_FPS = int(os.getenv("CAMERA_FPS", "15"))

# Image capture interval (separate from telemetry)
CAPTURE_INTERVAL = float(os.getenv("CAPTURE_INTERVAL", "60.0"))  # seconds

# Night vision IR mode
IR_ENABLED = os.getenv("IR_ENABLED", "true").lower() == "true"

# Motion detection sensitivity (0-100)
MOTION_SENSITIVITY = int(os.getenv("MOTION_SENSITIVITY", "60"))

# Image quality (JPEG compression 1-100)
JPEG_QUALITY = int(os.getenv("JPEG_QUALITY", "85"))

# ---------------------------------------------------------------------------
# Camera position (fixed mount)
# ---------------------------------------------------------------------------
CAMERA_LAT = float(os.getenv("CAMERA_LAT", "12.9718"))
CAMERA_LNG = float(os.getenv("CAMERA_LNG", "77.5946"))
CAMERA_HEADING = float(os.getenv("CAMERA_HEADING", "180.0"))  # facing south
CAMERA_TILT = float(os.getenv("CAMERA_TILT", "-15.0"))  # slight downward

# ---------------------------------------------------------------------------
# Wi-Fi HaLow radio (IEEE 802.11ah)
# ---------------------------------------------------------------------------
HALOW_CHANNEL = int(os.getenv("HALOW_CHANNEL", "1"))
HALOW_BANDWIDTH = os.getenv("HALOW_BANDWIDTH", "4MHz")  # 1/2/4/8/16 MHz
HALOW_TX_POWER = int(os.getenv("HALOW_TX_POWER", "10"))  # dBm

# ---------------------------------------------------------------------------
# Power management
# ---------------------------------------------------------------------------
# Solar panel + battery for remote deployment
SOLAR_PANEL_W = float(os.getenv("SOLAR_PANEL_W", "20.0"))
BATTERY_CAPACITY_WH = float(os.getenv("BATTERY_CAPACITY_WH", "100.0"))

# ---------------------------------------------------------------------------
# Logging
# ---------------------------------------------------------------------------
LOG_LEVEL = os.getenv("LOG_LEVEL", "INFO")
