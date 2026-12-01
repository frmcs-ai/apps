"""Simulated borewell sensors and motor controller.

Models a realistic borewell system:
  - Ultrasonic water level sensor (distance from top → water depth)
  - Pump motor ON/OFF relay control
  - Flow meter (liters per minute)
  - Overhead tank level
  - Auto-pump logic: pump ON when water level > threshold, OFF when low

In production, these will interface with:
  - HC-SR04 / JSN-SR04T ultrasonic sensor
  - Relay module (GPIO) for 3-phase motor contactor
  - YF-S201 flow sensor (pulse counter)
"""

import math
import random
import time

import config


class BorewellSystem:
    """Simulated borewell with water level, pump, and tank."""

    def __init__(self):
        self._start_time = time.time()

        # State
        self.water_level = 12.0  # meters from surface (higher = more water)
        self.pump_on = False
        self.tank_level = 50.0   # percentage of tank capacity
        self.total_pumped = 0.0  # total liters pumped

        # Groundwater recharge rate (meters/hour) — slow natural recharge
        self._recharge_rate = 0.3
        # Pump extraction rate (meters/hour) when pump is running
        self._extraction_rate = 1.5

    def _simulate_water_level(self, dt_seconds: float):
        """Simulate water level changes based on pump state and recharge."""
        dt_hours = dt_seconds / 3600.0

        # Natural recharge (aquifer refilling)
        self.water_level += self._recharge_rate * dt_hours

        # Pump extraction (reduces water level)
        if self.pump_on:
            self.water_level -= self._extraction_rate * dt_hours

        # Add noise (natural fluctuation)
        self.water_level += random.gauss(0, 0.05)

        # Clamp to physical limits
        self.water_level = max(1.0, min(config.BOREWELL_DEPTH - 2.0, self.water_level))

    def _simulate_tank(self, dt_seconds: float):
        """Simulate overhead tank filling/draining."""
        dt_hours = dt_seconds / 3600.0

        # Household/farm consumption: steady drain
        usage_rate = 200.0  # liters/hour
        self.tank_level -= (usage_rate / config.TANK_CAPACITY) * 100.0 * dt_hours

        # Pump filling the tank
        if self.pump_on:
            fill_rate = config.PUMP_FLOW_RATE * 60.0  # liters/hour
            self.tank_level += (fill_rate / config.TANK_CAPACITY) * 100.0 * dt_hours
            self.total_pumped += config.PUMP_FLOW_RATE * (dt_seconds / 60.0)

        self.tank_level = max(0.0, min(100.0, self.tank_level))

    def _auto_pump_control(self):
        """Auto pump logic: ON when water is available, OFF when low."""
        if not self.pump_on:
            # Turn ON if water level is sufficient and tank needs filling
            if (self.water_level > config.WATER_LOW_THRESHOLD and
                    self.tank_level < 80.0):
                self.pump_on = True
        else:
            # Turn OFF if water level drops too low or tank is full
            if (self.water_level < config.WATER_LOW_THRESHOLD or
                    self.tank_level >= 95.0):
                self.pump_on = False

    def read_all(self, dt_seconds: float = 10.0) -> dict:
        """Run simulation step and return all sensor readings."""
        # Simulate physics
        self._simulate_water_level(dt_seconds)
        self._simulate_tank(dt_seconds)
        self._auto_pump_control()

        # Flow meter (only reads when pump is running)
        flow = 0.0
        if self.pump_on:
            flow = config.PUMP_FLOW_RATE + random.gauss(0, 0.5)
            flow = max(0.0, flow)

        return {
            "water-level": {
                "depth_m": round(self.water_level, 2),
                "borewell_depth_m": config.BOREWELL_DEPTH,
                "percent": round((self.water_level / config.BOREWELL_DEPTH) * 100, 1),
                "sensor": "JSN-SR04T",
            },
            "motor": {
                "state": "ON" if self.pump_on else "OFF",
                "pump_hp": config.PUMP_HP,
                "runtime_hours": round(self.total_pumped / (config.PUMP_FLOW_RATE * 60), 1)
                    if config.PUMP_FLOW_RATE > 0 else 0.0,
            },
            "flow": {
                "rate_lpm": round(flow, 1),
                "total_liters": round(self.total_pumped, 0),
                "sensor": "YF-S201",
            },
            "tank": {
                "level_pct": round(self.tank_level, 1),
                "capacity_liters": config.TANK_CAPACITY,
                "estimated_liters": round(self.tank_level / 100.0 * config.TANK_CAPACITY, 0),
            },
        }
