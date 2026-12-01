@echo off
REM ============================================================
REM  MMT IoT - Stop everything (Windows, Docker only)
REM  Stops all containers. Data is kept (database volume stays).
REM  For a full wipe including the database: docker compose down -v
REM ============================================================
setlocal
cd /d "%~dp0"

echo Stopping MMT IoT...
docker compose down
echo Done. Run start.bat to bring it back up.
pause
endlocal
