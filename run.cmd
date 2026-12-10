@echo off
rem Build (if needed) and start the desktop app: no console window is left behind.
setlocal
cd /d "%~dp0"

if not exist "dist\CongDoan-CFC.exe" (
    echo Chua co ban build - dang build...
    powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build.ps1"
    if errorlevel 1 goto :failed
)

rem start detached, then the script window closes
start "" ".\dist\CongDoan-CFC.exe" %*
goto :eof

:failed
echo Build failed.
pause
exit /b 1
