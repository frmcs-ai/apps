"""MMT IoT vertical applications.

Each vertical is a self-contained directory with:
  - manifest.json       declarative dashboard config
  - nodes/              simulated sensor modules
  - run_all.py          multi-threaded node launcher
  - README.md           overview

Currently shipped verticals:
  - agriculture     smart farm: field sensors, borewell, drone, camera, weather, greenhouse
  - railways        track monitoring, signals, level crossings, catenary
  - defense         perimeter, thermal, seismic, RF, UAV, depot
  - smartcity       air quality, traffic, lighting, parking, waste, flood
  - industrial      machine health, motors, energy, production, utilities
"""
