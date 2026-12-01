#!/usr/bin/env bash
# MMT IoT Gateway — Raspberry Pi one-time setup
# Run this once after cloning the repository.
#
# Usage:
#   chmod +x setup.sh
#   ./setup.sh

set -e

echo "=============================================="
echo " MMT IoT Gateway — Raspberry Pi Setup"
echo "=============================================="

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

# 1. Enable SPI (required for LoRa module)
echo "[1/5] Checking SPI interface..."
if ! lsmod | grep -q spi_bcm2835; then
    echo "  Enabling SPI..."
    sudo raspi-config nonint do_spi 0
    echo "  SPI enabled (reboot may be required)"
else
    echo "  SPI already enabled"
fi

# 2. System dependencies
echo "[2/5] Installing system packages..."
sudo apt-get update -qq
sudo apt-get install -y -qq python3-venv python3-pip python3-dev

# 3. Python virtual environment
echo "[3/5] Creating virtual environment..."
if [ ! -d ".venv" ]; then
    python3 -m venv .venv
    echo "  Created .venv"
else
    echo "  .venv already exists"
fi

source .venv/bin/activate

# 4. Python dependencies
echo "[4/5] Installing Python packages..."
pip install --upgrade pip -q
pip install -r requirements.txt -q

# 5. Systemd service (optional)
echo "[5/5] Installing systemd service..."
SERVICE_FILE="/etc/systemd/system/mmt-gateway.service"
if [ ! -f "$SERVICE_FILE" ]; then
    sudo cp mmt-gateway.service "$SERVICE_FILE"
    sudo systemctl daemon-reload
    echo "  Service installed. Enable with:"
    echo "    sudo systemctl enable mmt-gateway"
    echo "    sudo systemctl start mmt-gateway"
else
    echo "  Service file already exists"
fi

echo ""
echo "=============================================="
echo " Setup complete!"
echo "=============================================="
echo ""
echo " Quick start:"
echo "   source .venv/bin/activate"
echo "   python run_gateway.py --simulate          # Test mode (no hardware)"
echo "   python run_gateway.py                     # Production (with LoRa hat)"
echo ""
echo " Configuration:"
echo "   Edit config.py or set environment variables:"
echo "   CSE_BASE_URL=https://m2m.makemytechnology.com python run_gateway.py"
echo ""
