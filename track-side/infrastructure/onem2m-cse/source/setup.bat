@echo off
REM ============================================================
REM  MMT IoT - One-time setup (Windows, Docker only)
REM
REM  Builds the image, starts the database + CSE, creates the
REM  admin user + API key, writes .env, registers the five
REM  vertical AEs, then brings up gateways and simulator nodes.
REM
REM  Safe to re-run: existing tenant/user/AEs are kept; a fresh
REM  API key is generated and written to .env each time.
REM ============================================================
setlocal
cd /d "%~dp0"

echo.
echo ===  MMT IoT  -  Docker Setup  ===
echo.

REM --- Check Docker is installed and the daemon is running ---
docker --version >nul 2>&1
if errorlevel 1 (
    echo ERROR: Docker not found. Install Docker Desktop and try again.
    pause & exit /b 1
)
docker info >nul 2>&1
if errorlevel 1 (
    echo ERROR: Docker daemon is not running. Start Docker Desktop first.
    pause & exit /b 1
)

REM --- Optional clean reset of an existing database ---
docker volume inspect mmt-iot_pgdata >nul 2>&1
if not errorlevel 1 (
    echo An existing MMT IoT database was found.
    choice /c KR /m "Keep existing data [K] or Reset to a clean database [R]"
    REM Only wipe on an explicit "R" (errorlevel exactly 2) - a failed or
    REM aborted prompt must never destroy data.
    if errorlevel 2 if not errorlevel 3 (
        echo Removing old containers and database volume...
        docker compose down -v
    )
)

REM --- Build the shared image (CSE + gateway + nodes all use it) ---
echo.
echo [1/6] Building the mmt-iot-cse image...
docker compose build cse
if errorlevel 1 (
    echo ERROR: Image build failed. Check the output above.
    pause & exit /b 1
)

REM --- Start database + CSE first ---
echo.
echo [2/6] Starting PostgreSQL + oneM2M CSE...
docker compose up -d db cse
if errorlevel 1 (
    echo ERROR: Could not start db/cse containers.
    pause & exit /b 1
)

REM --- Wait until the CSE answers on port 8000 (max ~2 min) ---
echo.
echo [3/6] Waiting for the CSE to come up on http://localhost:8001 ...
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
echo        CSE is up.

REM --- Create admin tenant/user and capture the API key ---
echo.
echo [4/6] Creating admin user and API key...
set "API_KEY="
for /f "tokens=5" %%k in ('docker exec mmt-iot-cse python scripts/create_admin.py ^| findstr /C:"API key created:"') do set "API_KEY=%%k"
if not defined API_KEY (
    echo ERROR: Could not create/parse the API key.
    echo Run manually:  docker exec mmt-iot-cse python scripts/create_admin.py
    pause & exit /b 1
)
echo        API key: %API_KEY%
> .env echo API_KEY=%API_KEY%
echo        Saved to .env (gitignored - gateways read it from here).

REM --- Register the vertical AEs on the CSE ---
echo.
echo [5/6] Registering vertical applications (AEs) on the CSE...
docker exec mmt-iot-cse python scripts/create_vertical_aes.py --api-key %API_KEY%
if errorlevel 1 (
    echo ERROR: AE creation failed. See the output above.
    pause & exit /b 1
)

REM --- Bring up gateways (with the new key), then the node fleets ---
echo.
echo [6/6] Starting gateways and simulator nodes...
docker compose up -d --force-recreate gateway gw-agri gw-health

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
docker compose up -d --force-recreate nodes nodes-agri nodes-agri-core nodes-health

echo.
echo ============================================================
echo   Setup complete!
echo ============================================================
echo.
echo   Login:      http://localhost:8001/ui/login.html
echo   Username:   admin
echo   Password:   admin123
echo.
echo   Next time just run:  start.bat
echo   To stop everything:  stop.bat
echo.
pause
endlocal
