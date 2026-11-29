@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo Starting Yingce (Open AI Canvas)...
set "PS1="
for %%F in ("%~dp0*.ps1") do set "PS1=%%~fF"
if not defined PS1 (
  echo Launcher .ps1 not found in this folder.
  pause
  exit /b 1
)
set "SH=powershell"
where pwsh >nul 2>nul && set "SH=pwsh"
"%SH%" -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%PS1%"
if errorlevel 1 pause
