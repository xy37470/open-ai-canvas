@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo Starting Yingce (Open AI Canvas)...
set "PS1=%~dp0启动影策.ps1"
if not exist "%PS1%" (
  echo Launcher 启动影策.ps1 not found in this folder.
  pause
  exit /b 1
)
set "SH=powershell"
where pwsh >nul 2>nul && set "SH=pwsh"
"%SH%" -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%PS1%"
if errorlevel 1 pause
