@echo off
rem Import/refresh the monthly ledgers from the console build, then print a DB check.
setlocal
cd /d "%~dp0"

if not exist "dist\congdoan-cli.exe" (
    echo Chua co ban build - dang build...
    powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build.ps1"
    if errorlevel 1 goto :failed
)

"dist\congdoan-cli.exe" import %*
echo.
echo --- Kiem tra CSDL ---
"dist\congdoan-cli.exe" doctor
pause
goto :eof

:failed
echo Build failed.
pause
exit /b 1
