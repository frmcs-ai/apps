"""Reusable simulation primitives for MMT IoT vertical nodes.

All vertical sensor modules build on these so they produce realistic,
correlated data without re-inventing the wheel:

    Diurnal      — sun-cycle bell-curve (temperature, light, traffic)
    RandomWalk   — slow drift with bounds (NPK, vibration baseline)
    StateMachine — discrete states with weighted transitions (motor, signal)
    EventSeries  — sparse Poisson events (intrusion, motion, fault)
    GeoPath      — smoothed GPS trajectory with optional waypoints
    Noise        — gaussian / uniform noise helpers
    Clamp        — clamp helpers shared across modules

These are deterministic where it helps (seedable) and tolerant of being
called from many threads (no global state writes after init).

In production, sensor modules read real I2C/SPI/RS485 hardware; the
public API of each simulator class mirrors what the eventual real driver
would return, so swapping is mechanical.
"""

from __future__ import annotations

import math
import random
import time
from datetime import datetime
from typing import Sequence


# ---------------------------------------------------------------------------
# Clamp / Noise helpers
# ---------------------------------------------------------------------------

def clamp(v: float, lo: float, hi: float) -> float:
    return max(lo, min(hi, v))


def gauss(mu: float = 0.0, sigma: float = 1.0) -> float:
    return random.gauss(mu, sigma)


def coin(p: float) -> bool:
    """True with probability p."""
    return random.random() < p


# ---------------------------------------------------------------------------
# Diurnal — bell curve following the sun (or any time-of-day signal)
# ---------------------------------------------------------------------------

class Diurnal:
    """Time-of-day bell curve.

    factor() returns 0.0 at night, 1.0 at peak (default noon, width 3.5h).

    Args:
        peak_hour: hour of day where curve peaks (24h, can be fractional)
        width_hours: standard-deviation of the bell (smaller = sharper peak)
    """

    def __init__(self, peak_hour: float = 12.0, width_hours: float = 3.5):
        self.peak = peak_hour
        self.width = width_hours

    def factor(self, now: datetime | None = None) -> float:
        if now is None:
            now = datetime.now()
        h = now.hour + now.minute / 60.0 + now.second / 3600.0
        # Allow wrap-around: take min distance on a 24h circle
        d = min(abs(h - self.peak), 24 - abs(h - self.peak))
        return math.exp(-0.5 * (d / self.width) ** 2)


# ---------------------------------------------------------------------------
# RandomWalk — bounded drift
# ---------------------------------------------------------------------------

class RandomWalk:
    """Bounded random walk.

    Each call to step() adjusts the value by gauss(0, sigma) and clamps
    to [lo, hi]. Useful for slowly-changing baselines (NPK, bearing
    temperature, ground moisture).
    """

    def __init__(self, start: float, lo: float, hi: float, sigma: float = 0.5):
        self.value = clamp(start, lo, hi)
        self.lo = lo
        self.hi = hi
        self.sigma = sigma

    def step(self, sigma: float | None = None) -> float:
        s = self.sigma if sigma is None else sigma
        self.value += gauss(0.0, s)
        self.value = clamp(self.value, self.lo, self.hi)
        return self.value


# ---------------------------------------------------------------------------
# StateMachine — discrete states with weighted transitions
# ---------------------------------------------------------------------------

class StateMachine:
    """Discrete state machine driven by per-state transition probabilities.

    transitions = {
        "IDLE":    {"RUNNING": 0.10, "FAULT": 0.001},
        "RUNNING": {"IDLE": 0.05, "FAULT": 0.002},
        "FAULT":   {"IDLE": 0.20},
    }

    On each step(), we pick the next state from current transitions with
    the listed probabilities; if none fire, we stay. Probabilities are
    per-step, NOT per-second — caller picks the call cadence.
    """

    def __init__(self, initial: str, transitions: dict[str, dict[str, float]]):
        self.state = initial
        self.transitions = transitions
        self.dwell_steps = 0       # how long in current state
        self.transitions_count = 0

    def step(self) -> str:
        choices = self.transitions.get(self.state, {})
        r = random.random()
        cum = 0.0
        for nxt, p in choices.items():
            cum += p
            if r < cum:
                self.state = nxt
                self.dwell_steps = 0
                self.transitions_count += 1
                return self.state
        self.dwell_steps += 1
        return self.state

    def force(self, state: str):
        if state != self.state:
            self.state = state
            self.dwell_steps = 0
            self.transitions_count += 1


# ---------------------------------------------------------------------------
# EventSeries — sparse Poisson-like events
# ---------------------------------------------------------------------------

class EventSeries:
    """Sparse events that fire with probability `rate_per_step`.

    Each step() returns True if an event fires this tick. Optional
    `min_gap_steps` enforces a refractory window (e.g. don't fire an
    intrusion alarm twice within 30s).
    """

    def __init__(self, rate_per_step: float, min_gap_steps: int = 0):
        self.rate = rate_per_step
        self.min_gap = min_gap_steps
        self._cooldown = 0
        self.last_fired_at: float | None = None
        self.count = 0

    def step(self) -> bool:
        if self._cooldown > 0:
            self._cooldown -= 1
            return False
        if coin(self.rate):
            self._cooldown = self.min_gap
            self.last_fired_at = time.time()
            self.count += 1
            return True
        return False


# ---------------------------------------------------------------------------
# GeoPath — smoothed GPS trajectory along (optional) waypoints
# ---------------------------------------------------------------------------

class GeoPath:
    """Smooth GPS trajectory.

    If waypoints are provided, we follow them in order, looping back to
    the first. Otherwise, we wander randomly around start within ~radius_km.

    Returns lat/lng/heading/speed each step().
    """

    def __init__(self, start: tuple[float, float],
                 waypoints: Sequence[tuple[float, float]] | None = None,
                 speed_kmh: float = 8.0,
                 radius_km: float = 0.2):
        self.lat, self.lng = start
        self.start = start
        self.waypoints = list(waypoints) if waypoints else []
        self.wp_idx = 0
        self.speed_kmh = speed_kmh
        self.radius_km = radius_km
        self.heading = 0.0

    def _toward(self, target: tuple[float, float], dt_seconds: float):
        """Move toward target by speed*dt."""
        # Each degree of latitude ~ 111 km; longitude varies by cos(lat)
        dlat_km_per_deg = 111.0
        dlng_km_per_deg = 111.0 * math.cos(math.radians(self.lat))
        dy = (target[0] - self.lat) * dlat_km_per_deg
        dx = (target[1] - self.lng) * dlng_km_per_deg
        dist = math.hypot(dx, dy)
        if dist < 0.005:  # 5 m → arrived
            return True
        step_km = self.speed_kmh * (dt_seconds / 3600.0)
        if step_km >= dist:
            self.lat, self.lng = target
            return True
        f = step_km / dist
        self.lat += (target[0] - self.lat) * f
        self.lng += (target[1] - self.lng) * f
        self.heading = (math.degrees(math.atan2(dx, dy)) + 360.0) % 360.0
        return False

    def step(self, dt_seconds: float = 1.0) -> dict:
        if self.waypoints:
            target = self.waypoints[self.wp_idx]
            arrived = self._toward(target, dt_seconds)
            if arrived:
                self.wp_idx = (self.wp_idx + 1) % len(self.waypoints)
        else:
            # Wander within radius around start
            dlat = gauss(0, 0.00003)
            dlng = gauss(0, 0.00003)
            self.lat += dlat
            self.lng += dlng
            # Pull gently back if we drift too far
            dlat_back = (self.start[0] - self.lat) * 0.02
            dlng_back = (self.start[1] - self.lng) * 0.02
            self.lat += dlat_back
            self.lng += dlng_back
            self.heading = (self.heading + gauss(0, 5)) % 360.0

        return {
            "lat": round(self.lat, 6),
            "lng": round(self.lng, 6),
            "heading_deg": round(self.heading, 1),
            "speed_kmh": round(self.speed_kmh + gauss(0, 0.5), 2),
        }


# ---------------------------------------------------------------------------
# Vibration / FFT-ish snapshot helpers (industrial / railways)
# ---------------------------------------------------------------------------

class Vibration:
    """Synthetic 3-axis vibration with rms, peak, dominant frequency.

    Stays around a baseline; occasional spikes (bearing fault, train pass).
    """

    def __init__(self, base_rms_g: float = 0.05, base_freq_hz: float = 25.0):
        self.base_rms = base_rms_g
        self.base_freq = base_freq_hz
        self.spike_cooldown = 0

    def step(self, spike_probability: float = 0.02) -> dict:
        rms = self.base_rms + abs(gauss(0, self.base_rms * 0.2))
        peak_factor = 3.2 + gauss(0, 0.3)
        dom_freq = self.base_freq + gauss(0, 2.0)

        spike = False
        if self.spike_cooldown == 0 and coin(spike_probability):
            spike = True
            rms *= random.uniform(3.5, 8.0)
            peak_factor *= 1.8
            self.spike_cooldown = 4
        elif self.spike_cooldown > 0:
            self.spike_cooldown -= 1
            rms *= 1.5  # decay tail

        return {
            "rms_g": round(rms, 4),
            "peak_g": round(rms * peak_factor, 4),
            "dom_freq_hz": round(dom_freq, 1),
            "axis_x_g": round(rms * (0.5 + random.random() * 0.5), 4),
            "axis_y_g": round(rms * (0.5 + random.random() * 0.5), 4),
            "axis_z_g": round(rms * (0.6 + random.random() * 0.5), 4),
            "spike": spike,
        }


# ---------------------------------------------------------------------------
# Battery — discharge / charge curve
# ---------------------------------------------------------------------------

class Battery:
    """Simple battery model with charge / discharge dynamics.

    State is `percent` (0..100). Each step you call discharge(dt, load_w)
    or charge(dt, in_w). Voltage tracks percent (3.0..4.2V per cell).
    """

    def __init__(self, capacity_wh: float = 30.0, percent: float = 95.0,
                 cell_count: int = 4):
        self.capacity_wh = capacity_wh
        self.percent = percent
        self.cells = cell_count
        self.temp_c = 25.0

    def discharge(self, dt_seconds: float, load_w: float):
        wh_used = load_w * (dt_seconds / 3600.0)
        self.percent -= (wh_used / self.capacity_wh) * 100.0
        self.percent = clamp(self.percent, 0.0, 100.0)
        # Mild self-heating
        self.temp_c += gauss(0.0, 0.1) + load_w * 0.001
        self.temp_c = clamp(self.temp_c, 15.0, 65.0)

    def charge(self, dt_seconds: float, in_w: float):
        wh_in = in_w * (dt_seconds / 3600.0)
        self.percent += (wh_in / self.capacity_wh) * 100.0
        self.percent = clamp(self.percent, 0.0, 100.0)
        self.temp_c += gauss(0.0, 0.05)
        self.temp_c = clamp(self.temp_c, 15.0, 50.0)

    def voltage(self) -> float:
        """Approximate pack voltage (per-cell 3.0..4.2)."""
        per_cell = 3.0 + (self.percent / 100.0) * 1.2
        return round(per_cell * self.cells, 2)

    def snapshot(self) -> dict:
        return {
            "percent": round(self.percent, 1),
            "voltage": self.voltage(),
            "temp_c": round(self.temp_c, 1),
        }
