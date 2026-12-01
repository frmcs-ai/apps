"""Simulated agricultural spray drone telemetry.

Models a realistic drone mission lifecycle:
  1. PRE-FLIGHT: On ground, systems check
  2. TAKEOFF: Ascending to spray altitude
  3. SPRAYING: Flying lawn-mower pattern over field, spraying pesticide
  4. RTL (Return to Launch): Tank empty or battery low → heading home
  5. LANDING: Descending
  6. IDLE: On ground, waiting for next mission

Reports:
  - GPS: latitude, longitude, altitude, speed, heading
  - Battery: voltage, percentage, current draw
  - Spray: tank level, spray rate, nozzle status
  - Mission: state, progress percentage, area covered

In production, this reads from:
  - GPS module (NMEA via UART)
  - Battery monitor (ADC / SMBUS)
  - Flow sensor + relay for spray nozzles
  - Flight controller MAVLink telemetry
"""

import math
import random
import time

import config


class DroneTelemetry:
    """Simulated spray drone with full mission lifecycle."""

    STATES = ["IDLE", "PRE_FLIGHT", "TAKEOFF", "SPRAYING", "RTL", "LANDING"]

    def __init__(self):
        self._start_time = time.time()
        self._mission_start = None

        # Position (starts at field center, on ground)
        self.lat = config.FIELD_CENTER_LAT
        self.lng = config.FIELD_CENTER_LNG
        self.altitude = 0.0
        self.speed = 0.0
        self.heading = 0.0

        # Battery (starts full)
        self.battery_pct = 100.0
        self.battery_voltage = config.BATTERY_VOLTAGE

        # Spray tank (starts full)
        self.tank_level = config.TANK_CAPACITY_LITERS
        self.spraying = False
        self.area_covered = 0.0

        # Mission state
        self.state = "IDLE"
        self.mission_progress = 0.0

        # Lawn-mower pattern state
        self._pattern_row = 0
        self._pattern_direction = 1  # +1 or -1 for alternating rows
        self._row_progress = 0.0  # 0.0 → 1.0 within current row
        self._total_rows = int(config.FIELD_SIZE_M / config.SWATH_WIDTH_M)

        # Auto-start mission after a few seconds
        self._idle_until = time.time() + 5.0

    def _meters_to_deg_lat(self, meters: float) -> float:
        return meters / 111320.0

    def _meters_to_deg_lng(self, meters: float) -> float:
        return meters / (111320.0 * math.cos(math.radians(self.lat)))

    def _update_battery(self, dt: float):
        """Drain battery based on state."""
        if self.state in ("IDLE",):
            drain = 0.01  # minimal standby drain
        elif self.state in ("PRE_FLIGHT",):
            drain = 0.05
        elif self.state in ("TAKEOFF", "LANDING"):
            drain = 0.8   # high power for vertical flight
        elif self.state == "SPRAYING":
            drain = 0.5 + (0.2 if self.spraying else 0.0)  # flight + spray pump
        elif self.state == "RTL":
            drain = 0.4
        else:
            drain = 0.1

        self.battery_pct -= drain * dt
        self.battery_pct = max(0.0, self.battery_pct)
        # Voltage drops with charge
        self.battery_voltage = config.BATTERY_VOLTAGE * (0.82 + 0.18 * (self.battery_pct / 100.0))

    def _update_spray(self, dt: float):
        """Drain pesticide tank while spraying."""
        if self.spraying and self.tank_level > 0:
            consumed = (config.SPRAY_RATE_LPM / 60.0) * dt
            self.tank_level = max(0.0, self.tank_level - consumed)
            # Area covered: speed * swath_width * dt
            self.area_covered += self.speed * config.SWATH_WIDTH_M * dt

    def _run_state_machine(self, dt: float):
        """Advance drone through mission states."""
        now = time.time()

        if self.state == "IDLE":
            if now > self._idle_until:
                self.state = "PRE_FLIGHT"
                self._mission_start = now

        elif self.state == "PRE_FLIGHT":
            # 3 second systems check
            if self._mission_start and (now - self._mission_start) > 3.0:
                self.state = "TAKEOFF"

        elif self.state == "TAKEOFF":
            # Ascend to spray altitude
            self.altitude += 2.0 * dt  # 2 m/s ascent
            if self.altitude >= config.SPRAY_ALTITUDE_M:
                self.altitude = config.SPRAY_ALTITUDE_M
                self.state = "SPRAYING"
                self.spraying = True
                self._pattern_row = 0
                self._row_progress = 0.0

        elif self.state == "SPRAYING":
            self.speed = config.MAX_SPEED_MS * 0.6  # 60% cruise for spray

            # Lawn-mower pattern
            self._row_progress += (self.speed * dt) / config.FIELD_SIZE_M
            if self._row_progress >= 1.0:
                self._row_progress = 0.0
                self._pattern_row += 1
                self._pattern_direction *= -1

            # Update GPS position along pattern
            row_offset_m = (self._pattern_row * config.SWATH_WIDTH_M) - (config.FIELD_SIZE_M / 2)
            col_offset_m = (self._row_progress * config.FIELD_SIZE_M - config.FIELD_SIZE_M / 2) * self._pattern_direction

            self.lat = config.FIELD_CENTER_LAT + self._meters_to_deg_lat(row_offset_m)
            self.lng = config.FIELD_CENTER_LNG + self._meters_to_deg_lng(col_offset_m)

            # Heading: east or west depending on direction
            self.heading = 90.0 if self._pattern_direction > 0 else 270.0

            # Progress
            if self._total_rows > 0:
                self.mission_progress = min(100.0,
                    (self._pattern_row / self._total_rows) * 100.0)

            # Check end conditions
            if (self.tank_level <= 0.5 or
                    self.battery_pct < 20.0 or
                    self._pattern_row >= self._total_rows):
                self.spraying = False
                self.state = "RTL"

        elif self.state == "RTL":
            # Fly back to launch point
            dlat = config.FIELD_CENTER_LAT - self.lat
            dlng = config.FIELD_CENTER_LNG - self.lng
            dist = math.sqrt(dlat**2 + dlng**2) * 111320.0

            if dist > 2.0:  # more than 2m away
                self.speed = config.MAX_SPEED_MS
                self.heading = math.degrees(math.atan2(dlng, dlat)) % 360
                move = (self.speed * dt) / 111320.0
                ratio = move / max(math.sqrt(dlat**2 + dlng**2), 0.0001)
                ratio = min(ratio, 1.0)
                self.lat += dlat * ratio
                self.lng += dlng * ratio
            else:
                self.speed = 0.0
                self.state = "LANDING"

        elif self.state == "LANDING":
            self.speed = 0.0
            self.altitude -= 1.5 * dt  # 1.5 m/s descent
            if self.altitude <= 0.0:
                self.altitude = 0.0
                self.state = "IDLE"
                self.mission_progress = 100.0
                # Reset for next mission after 30 seconds
                self._idle_until = now + 30.0
                self.tank_level = config.TANK_CAPACITY_LITERS  # "refilled"
                self.battery_pct = 100.0  # "swapped"
                self.area_covered = 0.0
                self._mission_start = None

        # Add GPS noise
        if self.state not in ("IDLE", "PRE_FLIGHT"):
            self.lat += random.gauss(0, 0.000001)
            self.lng += random.gauss(0, 0.000001)
            self.altitude += random.gauss(0, 0.1)
            self.altitude = max(0.0, self.altitude)

    def read_all(self, dt: float = 5.0) -> dict:
        """Run simulation step and return all telemetry."""
        self._run_state_machine(dt)
        self._update_battery(dt)
        self._update_spray(dt)

        return {
            "gps": {
                "latitude": round(self.lat, 7),
                "longitude": round(self.lng, 7),
                "altitude_m": round(self.altitude, 1),
                "speed_ms": round(self.speed, 1),
                "heading_deg": round(self.heading, 0),
                "fix": "3D",
                "satellites": random.randint(8, 14),
            },
            "battery": {
                "voltage": round(self.battery_voltage, 2),
                "percent": round(self.battery_pct, 1),
                "current_a": round(random.uniform(8, 25) if self.state in ("TAKEOFF", "SPRAYING", "RTL") else 0.5, 1),
            },
            "spray": {
                "tank_level_liters": round(self.tank_level, 2),
                "tank_percent": round((self.tank_level / config.TANK_CAPACITY_LITERS) * 100, 1),
                "spray_rate_lpm": round(config.SPRAY_RATE_LPM if self.spraying else 0.0, 1),
                "nozzle_active": self.spraying,
            },
            "mission": {
                "state": self.state,
                "progress_pct": round(self.mission_progress, 1),
                "area_covered_sqm": round(self.area_covered, 0),
                "flight_time_s": round(time.time() - self._mission_start, 0) if self._mission_start else 0,
            },
        }
