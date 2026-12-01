#!/usr/bin/env bash
# ============================================================
#  MMT-oneM2M  —  One-time setup (Linux / macOS)
#  Creates a virtual environment and installs all dependencies.
# ============================================================

set -e

echo ""
echo "===  MMT-oneM2M  Setup  ==="
echo ""

# --- Check Python ---
if ! command -v python3 &>/dev/null; then
    echo "ERROR: python3 not found. Install Python 3.10+ first."
    exit 1
fi

# --- Create venv if it doesn't exist ---
if [ ! -d ".venv" ]; then
    echo "Creating virtual environment..."
    python3 -m venv .venv
    echo "Virtual environment created at .venv/"
else
    echo "Virtual environment already exists at .venv/"
fi

# --- Activate and install ---
echo "Installing dependencies..."
source .venv/bin/activate
pip install --upgrade pip >/dev/null 2>&1
pip install -r requirements.txt

echo ""
echo "===  Setup complete!  ==="
echo ""
echo "To start the CSE:"
echo "  ./start.sh"
echo ""
echo "Or manually:"
echo "  source .venv/bin/activate"
echo "  python run.py"
echo ""
