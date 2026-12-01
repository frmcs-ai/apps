@echo off
REM ── MMT Smart Agriculture — All Nodes Launcher (Windows) ──
REM
REM Starts all 4 sensor nodes, sending to gateway on port 5680.
REM
REM Usage:
REM   start-all-nodes.bat
REM   start-all-nodes.bat http://192.168.1.100:5680
REM

set GATEWAY_URL=%1
if "%GATEWAY_URL%" == "" set GATEWAY_URL=http://localhost:5680

echo ============================================================
echo   MMT Smart Agriculture — Starting All Nodes
echo   Gateway: %GATEWAY_URL%
echo   Flow: Nodes -> HTTP -> Gateway:5680 -> CSE:8000
echo ============================================================

cd /d "%~dp0"
python run_all_nodes.py --gateway-url %GATEWAY_URL%
