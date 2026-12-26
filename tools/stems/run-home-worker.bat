@echo off
rem A double click starts the Stems helper: it asks what it shall do, and the window stays open until a key is pressed.
rem With words behind it, it does that: run-home-worker.bat -Drive E:\
setlocal
cd /d "%~dp0" || exit /b 1
if "%~1"=="" (
  powershell -NoProfile -ExecutionPolicy Bypass -File run-home-worker.ps1 -Switch
) else (
  powershell -NoProfile -ExecutionPolicy Bypass -File run-home-worker.ps1 %*
)
set "rc=%errorlevel%"
pause
exit /b %rc%
