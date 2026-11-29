@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo 正在启动影策（Open AI Canvas）...
powershell -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%~dp0启动影策.ps1"
if errorlevel 1 pause
