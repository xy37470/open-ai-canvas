@echo off
chcp 65001 >nul
echo 正在停止影策的前端(3000)和后端(8080)...
for %%P in (3000 8080) do (
  for /f "tokens=5" %%i in ('netstat -ano ^| findstr /r /c:":%%P .*LISTENING"') do (
    echo 结束进程 PID %%i ^(端口 %%P^)
    taskkill /f /pid %%i >nul 2>&1
  )
)
echo 已停止。
timeout /t 2 >nul
