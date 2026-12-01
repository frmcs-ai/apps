"""Simulated field sensors for the LoRa field sensor node.

Produces realistic agricultural data with diurnal patterns:
  - Temperature: follows sun cycle (cooler at night, hot midday)
  - Soil moisture: drops during day (evaporation), stable at night
  - Light: bell-curve peaking at noon, zero at night
  - NPK: slow drift with small noise (soil nutrients change slowly)

In production, these will read real GPIO/I2C/SPI/RS485 sensors.
"""

import math
import random
import time
from datetime import datetime

import config


class FieldSensors:
    """Simulated multi-sensor agriculture field device."""

    def __init__(self):
        self._start_time = time.time()
        # NPK baseline (drifts slowly)
        self._npk_n = random.uniform(*config.NPK_N_RANGE)
        self._npk_p = random.uniform(*config.NPK_P_RANGE)
        self._npk_k = random.uniform(*config.NPK_K_RANGE)

    def _hour_of_day(self) -> float:
        """Current hour as float (0.0 - 24.0) for diurnal simulation."""
        now = datetime.now()
        return now.hour + now.minute / 60.0

    def _solar_factor(self) -> float:
        """0.0 at night → 1.0 at solar noon (12:00)."""
        hour = self._hour_of_day()
        # Bell curve centered at 12:00, width ~6h
        return max(0.0, math.exp(-0.5 * ((hour - 12.0) / 3.5) ** 2))

    def read_temperature(self) -> dict | None:
        """Read temperature sensor (°C)."""
        if not config.TEMP_ENABLED:
            return None

        solar = self._solar_factor()
        base = config.TEMP_MIN + (config.TEMP_MAX - config.TEMP_MIN) * 0.3
        temp = base + (config.TEMP_MAX - base) * solar * 0.8
        temp += random.gauss(0, 0.5)  # sensor noise
        temp = max(config.TEMP_MIN, min(config.TEMP_MAX, temp))

        return {
            "value": round(temp, 1),
            "unit": "C",
            "sensor": "DHT22",
        }

    def read_moisture(self) -> dict | None:
        """Read soil moisture sensor (%)."""
        if not config.MOISTURE_ENABLED:
            return None

        solar = self._solar_factor()
        # Moisture drops with sun (evaporation), higher at night/dawn
        base_moisture = 65.0  # typical irrigated field
        evap_drop = solar * 25.0  # midday evaporation effect
        moisture = base_moisture - evap_drop + random.gauss(0, 2.0)
        moisture = max(config.MOISTURE_MIN, min(config.MOISTURE_MAX, moisture))

        return {
            "value": round(moisture, 1),
            "unit": "%",
            "sensor": "capacitive",
        }

    def read_light(self) -> dict | None:
        """Read ambient light sensor (lux)."""
        if not config.LIGHT_ENABLED:
            return None

        solar = self._solar_factor()
        # Light follows solar factor directly
        lux = config.LIGHT_MAX * solar
        # Add cloud cover variation (random dips)
        cloud_factor = 1.0 - random.uniform(0, 0.3) * random.choice([0, 0, 1])
        lux *= cloud_factor
        lux += random.gauss(0, 50)  # sensor noise
        lux = max(0.0, lux)

        return {
            "value": round(lux, 0),
            "unit": "lux",
            "sensor": "BH1750",
        }

    def read_npk(self) -> dict | None:
        """Read NPK soil nutrient sensor (mg/kg)."""
        if not config.NPK_ENABLED:
            return None

        # Slow random walk for NPK (soil changes over days)
        self._npk_n += random.gauss(0, 0.2)
        self._npk_p += random.gauss(0, 0.1)
        self._npk_k += random.gauss(0, 0.3)

        # Clamp to ranges
        self._npk_n = max(config.NPK_N_RANGE[0], min(config.NPK_N_RANGE[1], self._npk_n))
        self._npk_p = max(config.NPK_P_RANGE[0], min(config.NPK_P_RANGE[1], self._npk_p))
        self._npk_k = max(config.NPK_K_RANGE[0], min(config.NPK_K_RANGE[1], self._npk_k))

        return {
            "nitrogen": round(self._npk_n, 1),
            "phosphorus": round(self._npk_p, 1),
            "potassium": round(self._npk_k, 1),
            "unit": "mg/kg",
            "sensor": "RS485-NPK",
        }

    def read_all(self) -> dict:
        """Read all sensors, return {container_name: reading}."""
        return {
            "temperature": self.read_temperature(),
            "moisture": self.read_moisture(),
            "light": self.read_light(),
            "npk": self.read_npk(),
        }
