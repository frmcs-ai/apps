@echo off
REM ============================================================
REM  MMT IoT - Start everything (Windows, Docker only)
REM
REM  Brings up the full stack (DB, CSE, gateways, simulator
REM  nodes), waits until it is healthy, and opens the dashboard.
REM
REM  Run setup.bat once before the first start.
REM ============================================================
setlocal
cd /d "%~dp0"

REM --- Preconditions ---
docker info >nul 2>&1
if errorlevel 1 (
    echo ERROR: Docker daemon is not running. Start Docker Desktop first.
    pause & exit /b 1
)
if not exist ".env" (
    echo ERROR: .env not found - run setup.bat first to initialise the system.
    pause & exit /b 1
)

echo.
echo ===  MMT IoT  -  Starting...  ===
echo.
docker compose up -d
if errorlevel 1 (
    echo ERROR: docker compose up failed. Check the output above.
    pause & exit /b 1
)

REM --- Wait for the CSE ---
echo Waiting for the CSE (http://localhost:8001) ...
set /a _TRIES=0
:wait_cse
curl -s -o nul http://localhost:8001/ && goto cse_up
set /a _TRIES+=1
if %_TRIES% GEQ 60 (
    echo ERROR: CSE did not come up. See: docker logs mmt-iot-cse
    pause & exit /b 1
)
ping -n 3 127.0.0.1 >nul
goto wait_cse
:cse_up

REM --- Wait for the gateways ---
echo Waiting for the gateways (5680 agriculture, 5681 railways, 5685 healthcare) ...
set /a _TRIES=0
:wait_gw
curl -s -o nul http://localhost:5680/health && curl -s -o nul http://localhost:5681/health && curl -s -o nul http://localhost:5685/health && goto gw_up
set /a _TRIES+=1
if %_TRIES% GEQ 30 (
    echo ERROR: Gateways did not come up. See: docker logs mmt-iot-gw-agri
    pause & exit /b 1
)
ping -n 3 127.0.0.1 >nul
goto wait_gw
:gw_up

REM --- Restart node fleets so they (re)connect cleanly.
REM     Node threads give up if a gateway was unreachable for ~1 min,
REM     so a fresh start here guarantees data starts flowing.
echo Starting sensor node fleets...
docker compose restart nodes nodes-agri nodes-agri-core nodes-health >nul

echo.
echo ============================================================
echo   MMT IoT is up and running!
echo ============================================================
echo.
echo   Dashboard:    http://localhost:8001/ui/login.html   (admin / admin123)
echo   Agriculture:  http://localhost:8001/ui/vertical.html?v=agriculture
echo   Railways:     http://localhost:8001/ui/vertical.html?v=railways
echo   Healthcare:   http://localhost:8001/ui/vertical.html?v=healthcare
echo.
echo   --- Connecting REAL sensors (e.g. your ESP32) ---
echo   Real hardware needs NO platform changes. Flash the firmware to
echo   POST its JSON readings (same shape as the simulator) to:
echo       http://^<this-PC-ip^>:5680/api/v1/node/esp32_field-01/data
echo       Header:  X-Radio-Type: halow
echo   (find this PC's IP with: ipconfig)
echo   Then stop the simulators it replaces:
echo       docker compose stop nodes-agri nodes-agri-core
echo   The dashboard keeps working unchanged with the real data.
echo.
start "" http://localhost:8001/ui/login.html
endlocal
