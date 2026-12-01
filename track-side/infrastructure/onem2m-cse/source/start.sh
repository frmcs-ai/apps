#!/usr/bin/env bash
# ============================================================
#  MMT-oneM2M  —  Start the CSE (Linux / macOS)
#  Activates the virtual environment and runs the server.
# ============================================================

set -e

# --- Check venv exists ---
if [ ! -f ".venv/bin/activate" ]; then
    echo "Virtual environment not found. Run ./setup.sh first."
    exit 1
fi

# --- Activate and run ---
source .venv/bin/activate

PORT=${HTTP_PORT:-8000}

echo ""
echo "===  MMT-oneM2M CSE  ==="
echo ""
echo "  CSE URL:   http://localhost:${PORT}"
echo "  Dashboard: http://localhost:${PORT}/ui"
echo "  Press Ctrl+C to stop"
echo ""

python run.py
