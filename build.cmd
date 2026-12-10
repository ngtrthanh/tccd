@echo off
rem Developer helper: build both executables (GUI + console) into .\dist
setlocal
cd /d "%~dp0"
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build.ps1" %*
if errorlevel 1 pause
