@echo off
chcp 65001 >nul
echo Stopping Yingce (ports 3000 / 8080)...
for %%P in (3000 8080) do (
  for /f "tokens=5" %%i in ('netstat -ano ^| findstr /r /c:":%%P .*LISTENING"') do (
    echo Killing PID %%i on port %%P
    taskkill /f /pid %%i >nul 2>&1
  )
)
echo Done.
ping -n 3 127.0.0.1 >nul
