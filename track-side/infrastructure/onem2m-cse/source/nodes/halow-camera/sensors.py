"""Simulated Wi-Fi HaLow camera and environmental sensors.

Models a realistic agricultural surveillance camera:
  - Camera status: recording, IR mode, resolution
  - Image metadata: simulated capture events with file sizes
  - Environment: integrated temp/humidity (camera housing)
  - Motion detection: random events (animals, people, vehicles)
  - Power: solar panel generation + battery level
  - Network: Wi-Fi HaLow signal strength, bandwidth

In production, this will interface with:
  - Raspberry Pi Camera / USB camera (OpenCV)
  - DHT22 for housing temperature
  - PIR sensor or software motion detection
  - INA219 for solar/battery monitoring
  - HaLow WiFi module (Morse Micro / Newracom)
"""

import math
import random
import time
from datetime import datetime

import config


class CameraSystem:
    """Simulated HaLow camera with environmental sensors."""

    MOTION_TYPES = [
        "none", "none", "none", "none", "none",  # mostly quiet
        "bird", "bird",
        "animal_small",  # rabbit, squirrel
        "animal_large",  # deer, boar
        "person",
        "vehicle",
    ]

    def __init__(self):
        self._start_time = time.time()
        self._last_capture_time = 0.0
        self._capture_count = 0

        # Battery starts at 80%
        self.battery_pct = 80.0
        self.battery_wh = config.BATTERY_CAPACITY_WH * 0.8

        # Motion state
        self._motion_cooldown = 0.0

    def _hour_of_day(self) -> float:
        now = datetime.now()
        return now.hour + now.minute / 60.0

    def _solar_factor(self) -> float:
        """Solar irradiance factor: 0 at night, peaks at noon."""
        hour = self._hour_of_day()
        return max(0.0, math.exp(-0.5 * ((hour - 12.0) / 3.5) ** 2))

    def _is_night(self) -> bool:
        hour = self._hour_of_day()
        return hour < 6.0 or hour > 19.0

    def _update_power(self, dt: float):
        """Simulate solar charging and camera power consumption."""
        dt_hours = dt / 3600.0

        # Solar panel generation
        solar = self._solar_factor()
        gen_w = config.SOLAR_PANEL_W * solar * random.uniform(0.7, 1.0)  # cloud variation

        # Camera power consumption
        base_consumption = 3.0  # watts (always-on camera)
        ir_consumption = 1.5 if self._is_night() and config.IR_ENABLED else 0.0
        total_consumption = base_consumption + ir_consumption

        # Net power
        net_w = gen_w - total_consumption
        self.battery_wh += net_w * dt_hours
        self.battery_wh = max(0.0, min(config.BATTERY_CAPACITY_WH, self.battery_wh))
        self.battery_pct = (self.battery_wh / config.BATTERY_CAPACITY_WH) * 100.0

    def _detect_motion(self, dt: float) -> dict | None:
        """Simulate random motion detection events."""
        self._motion_cooldown -= dt
        if self._motion_cooldown > 0:
            return None

        # Random chance of motion event (higher during dawn/dusk)
        hour = self._hour_of_day()
        base_chance = 0.05  # per reading
        if 5.0 < hour < 7.0 or 17.0 < hour < 19.0:
            base_chance = 0.15  # animals active at dawn/dusk

        if random.random() < base_chance:
            motion_type = random.choice(self.MOTION_TYPES)
            if motion_type != "none":
                self._motion_cooldown = random.uniform(30, 120)
                return {
                    "detected": True,
                    "type": motion_type,
                    "confidence": round(random.uniform(0.6, 0.98), 2),
                    "zone": random.choice(["center", "left", "right", "top", "bottom"]),
                }

        return None

    def _simulate_capture(self, now: float) -> dict | None:
        """Simulate periodic image capture."""
        if (now - self._last_capture_time) >= config.CAPTURE_INTERVAL:
            self._last_capture_time = now
            self._capture_count += 1

            # Simulate JPEG file size based on content complexity
            base_size_kb = (config.CAMERA_WIDTH * config.CAMERA_HEIGHT * 3) / 1024 / 8
            complexity = random.uniform(0.4, 1.2)
            quality_factor = config.JPEG_QUALITY / 100.0
            file_size_kb = base_size_kb * complexity * quality_factor

            return {
                "capture_id": self._capture_count,
                "filename": f"img_{self._capture_count:06d}.jpg",
                "resolution": f"{config.CAMERA_WIDTH}x{config.CAMERA_HEIGHT}",
                "file_size_kb": round(file_size_kb, 1),
                "ir_mode": self._is_night() and config.IR_ENABLED,
                "jpeg_quality": config.JPEG_QUALITY,
            }
        return None

    def read_all(self, dt: float = 15.0) -> dict:
        """Run simulation step and return all sensor readings."""
        now = time.time()
        self._update_power(dt)

        # Camera status
        camera = {
            "recording": True,
            "resolution": f"{config.CAMERA_WIDTH}x{config.CAMERA_HEIGHT}",
            "fps": config.CAMERA_FPS,
            "ir_active": self._is_night() and config.IR_ENABLED,
            "uptime_hours": round((now - self._start_time) / 3600, 2),
        }

        # Environment (camera housing sensors)
        hour = self._hour_of_day()
        solar = self._solar_factor()
        env = {
            "temperature_c": round(25 + 12 * solar + random.gauss(0, 0.5), 1),
            "humidity_pct": round(65 - 20 * solar + random.gauss(0, 2), 1),
            "sensor": "DHT22",
        }

        # Image capture (periodic)
        capture = self._simulate_capture(now)
        if capture is None:
            capture = {
                "capture_id": self._capture_count,
                "last_capture_ago_s": round(now - self._last_capture_time, 0),
                "total_captures": self._capture_count,
            }

        # Motion detection
        motion = self._detect_motion(dt)
        if motion is None:
            motion = {"detected": False, "type": "none"}

        # Power status
        power = {
            "battery_pct": round(self.battery_pct, 1),
            "battery_wh": round(self.battery_wh, 1),
            "solar_generating": self._solar_factor() > 0.05,
            "solar_factor": round(self._solar_factor(), 2),
            "estimated_runtime_h": round(self.battery_wh / 3.0, 1) if self.battery_wh > 0 else 0,
        }

        # Network (Wi-Fi HaLow simulated signal)
        network = {
            "protocol": "802.11ah",
            "bandwidth": config.HALOW_BANDWIDTH,
            "rssi_dbm": round(-55 + random.gauss(0, 5), 0),
            "snr_db": round(25 + random.gauss(0, 3), 1),
            "tx_power_dbm": config.HALOW_TX_POWER,
            "link_rate_kbps": random.choice([300, 600, 1200, 2400, 4800]),
        }

        return {
            "camera": camera,
            "environment": env,
            "capture": capture,
            "motion": motion,
            "power": power,
            "network": network,
        }
