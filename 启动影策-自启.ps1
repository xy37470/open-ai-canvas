# 影策登录自启包装：服务已健康则不动；端口空闲才启动，避免重复开进程。
$ErrorActionPreference = 'Stop'
$repoRoot = 'D:\open-ai-canvas'
$logDir = Join-Path $repoRoot '.local\logs'
New-Item -ItemType Directory -Force -Path $logDir | Out-Null
$logFile = Join-Path $logDir 'autostart.log'

function Write-AutostartLog([string]$message) {
    $line = '{0} {1}' -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $message
    Add-Content -LiteralPath $logFile -Value $line -Encoding UTF8
}

function Test-Healthy([string]$url) {
    try {
        $response = Invoke-WebRequest -UseBasicParsing -Uri $url -TimeoutSec 4
        return $response.StatusCode -eq 200
    } catch {
        return $false
    }
}

# 等登录后的网络、磁盘和用户会话稳定下来。
Start-Sleep -Seconds 15

$backendHealthy = Test-Healthy 'http://127.0.0.1:8080/api/health'
$frontendHealthy = Test-Healthy 'http://localhost:3000/'
if ($backendHealthy -and $frontendHealthy) {
    Write-AutostartLog 'already healthy; skip'
    exit 0
}

$busyPorts = @()
foreach ($port in @(3000, 8080)) {
    $connection = Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($connection) { $busyPorts += "$port(pid=$($connection.OwningProcess))" }
}
if ($busyPorts.Count -gt 0) {
    Write-AutostartLog ('port busy but service unhealthy: ' + ($busyPorts -join ', ') + '; skip to avoid killing user process')
    exit 1
}

Write-AutostartLog 'starting Yingce'
try {
    & (Join-Path $repoRoot '启动影策.ps1') -NoBrowser -Hidden *>> $logFile
    Write-AutostartLog "launcher exit=$LASTEXITCODE"
} catch {
    Write-AutostartLog ('launcher failed: ' + $_.Exception.Message)
    exit 1
}
