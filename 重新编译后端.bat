@echo off
chcp 65001 >nul
cd /d "%~dp0"
echo 正在使用 CGO 重新编译影策后端...
set CGO_ENABLED=1
set CC=D:\tools\w64devkit\w64devkit\bin\gcc.exe
set PATH=D:\tools\w64devkit\w64devkit\bin;%PATH%
set GOCACHE=%~dp0.local\cache\go-build
set GOMODCACHE=%~dp0.local\cache\go-mod
set GOPROXY=https://goproxy.cn,direct
cd /d "%~dp0backend"
"C:\Program Files\Go\bin\go.exe" build -trimpath -o "%~dp0.local\bin\yingce-server.exe" ./cmd/server
if errorlevel 1 (
  echo 编译失败，请查看上面的错误信息。
  pause
) else (
  echo 编译完成：.local\bin\yingce-server.exe
  timeout /t 3 >nul
)
