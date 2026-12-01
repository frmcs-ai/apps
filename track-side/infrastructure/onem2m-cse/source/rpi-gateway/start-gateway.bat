@echo off
REM ── MMT IoT Gateway — Windows Launcher ──
REM
REM Auto-detects: LoRa OFF, HTTP receiver ON (no RPi hardware)
REM
REM Gateway is a forwarder — it pushes node data to the application AE.
REM The AE (CSmartAgri) must be created on the CSE first:
REM   python scripts/create_app.py --name CSmartAgri --tenant FarmCo
REM
REM Usage:
REM   start-gateway.bat
REM   start-gateway.bat --gateway-id rpi-gw02
REM   start-gateway.bat --ae-name CTransport --api-key mmt_other_key
REM
REM Default: uses FarmCo dev tenant API key, serves CSmartAgri application

echo ============================================================
echo   MMT IoT Gateway — Starting on Windows (dev mode)
echo   Application:    CSmartAgri
echo   HTTP Receiver:  ON (port 5680)
echo   LoRa/HaLow:    OFF (no RPi hardware)
echo   CSE:            http://localhost:8000
echo ============================================================

cd /d "%~dp0"
python run_gateway.py --api-key mmt_e58fjjYsvvLq_yUlpqadeStfk_EhpGSo %*
