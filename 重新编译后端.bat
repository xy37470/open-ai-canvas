@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo Rebuilding backend with CGO...
set CGO_ENABLED=1
set CC=D:\tools\w64devkit\w64devkit\bin\gcc.exe
set PATH=D:\tools\w64devkit\w64devkit\bin;%PATH%
set GOCACHE=%~dp0.local\cache\go-build
set GOMODCACHE=%~dp0.local\cache\go-mod
set GOPROXY=https://goproxy.cn,direct
cd /d "%~dp0backend"
"C:\Program Files\Go\bin\go.exe" build -trimpath -o "%~dp0.local\bin\yingce-server.exe" ./cmd/server
if errorlevel 1 (
  echo Build failed. See messages above.
  pause
) else (
  echo Build OK: .local\bin\yingce-server.exe
  ping -n 4 127.0.0.1 >nul
)
