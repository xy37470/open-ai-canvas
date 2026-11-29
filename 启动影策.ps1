# 影策（Open AI Canvas）本地一键启动
# 项目目录：D:\open-ai-canvas，全部数据/缓存都在 D 盘
[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$repoRoot = $PSScriptRoot
$webDir = Join-Path $repoRoot 'web'
$dataDir = Join-Path $repoRoot '.local\project-workbench-debug'
$serverExe = Join-Path $repoRoot '.local\bin\yingce-server.exe'
$bunCache = Join-Path $repoRoot '.local\bun-cache'

# 1. 定位 Bun
$bunExe = 'D:\tools\bun\bun-windows-x64\bun.exe'
if (-not (Test-Path -LiteralPath $bunExe)) {
    $cmd = Get-Command bun -ErrorAction SilentlyContinue
    if (-not $cmd) { throw '未找到 bun，请确认 D:\tools\bun 是否完整。' }
    $bunExe = $cmd.Source
}

# 2. 首次运行或缺依赖时自动安装
if (-not (Test-Path -LiteralPath (Join-Path $webDir 'node_modules\vite'))) {
    Write-Host '首次启动，正在安装前端依赖（约 1-2 分钟）...' -ForegroundColor Yellow
    Push-Location $webDir
    try {
        $env:BUN_INSTALL_CACHE_DIR = $bunCache
        & $bunExe install --frozen-lockfile --registry https://registry.npmmirror.com
        if ($LASTEXITCODE -ne 0) { throw '前端依赖安装失败。' }
    } finally {
        Pop-Location
    }
}

# 2.1 后端程序缺失时自动编译（需要 CGO 与 D 盘的 gcc）
if (-not (Test-Path -LiteralPath $serverExe)) {
    Write-Host '未找到后端程序，正在编译（首次约 2 分钟）...' -ForegroundColor Yellow
    $env:CGO_ENABLED = '1'
    $env:CC = 'D:\tools\w64devkit\w64devkit\bin\gcc.exe'
    $env:PATH = "D:\tools\w64devkit\w64devkit\bin;$env:PATH"
    $env:GOCACHE = Join-Path $repoRoot '.local\cache\go-build'
    $env:GOMODCACHE = Join-Path $repoRoot '.local\cache\go-mod'
    $env:GOPROXY = 'https://goproxy.cn,direct'
    $goExe = 'C:\Program Files\Go\bin\go.exe'
    if (-not (Test-Path -LiteralPath $goExe)) { $goExe = (Get-Command go -ErrorAction SilentlyContinue).Source }
    Push-Location (Join-Path $repoRoot 'backend')
    try {
        & $goExe build -trimpath -o $serverExe ./cmd/server
        if ($LASTEXITCODE -ne 0) { throw '后端编译失败，请检查 gcc 与 Go 是否可用。' }
    } finally {
        Pop-Location
    }
}

# 3. 端口检查
foreach ($port in @(3000, 8080)) {
    $busy = Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($busy) {
        Write-Host "端口 $port 已被占用（PID $($busy.OwningProcess)）。请先运行「停止影策.bat」或关闭占用程序。" -ForegroundColor Red
        exit 1
    }
}

# 4. 准备数据目录
foreach ($dir in @($dataDir, (Join-Path $repoRoot '.local\cache\go-build'), (Join-Path $repoRoot '.local\cache\go-mod'))) {
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
}

# 5. 定位 PowerShell
$shell = (Get-Command pwsh -ErrorAction SilentlyContinue).Source
if (-not $shell) { $shell = (Get-Command powershell.exe -ErrorAction SilentlyContinue).Source }
if (-not $shell) { throw '未找到 PowerShell。' }

function Quote([string]$v) { return "'" + $v.Replace("'", "''") + "'" }

$backendCmd = @"
`$Host.UI.RawUI.WindowTitle = '影策-后端 (8080)'
`$env:CANVAS_BACKEND_ADDR = '127.0.0.1:8080'
`$env:CANVAS_BACKEND_DATA_DIR = $(Quote $dataDir)
`$env:CANVAS_CORS_ORIGINS = 'http://localhost:3000,http://127.0.0.1:3000'
`$env:GOCACHE = $(Quote (Join-Path $repoRoot '.local\cache\go-build'))
`$env:GOMODCACHE = $(Quote (Join-Path $repoRoot '.local\cache\go-mod'))
`$env:GOPROXY = 'https://goproxy.cn,direct'
Write-Host '影策后端：http://127.0.0.1:8080' -ForegroundColor Cyan
& $(Quote $serverExe)
"@

$webCmd = @"
`$Host.UI.RawUI.WindowTitle = '影策-前端 (3000)'
`$env:BUN_INSTALL_CACHE_DIR = $(Quote $bunCache)
`$env:VITE_API_PROXY_TARGET = 'http://127.0.0.1:8080'
Write-Host '影策前端：http://localhost:3000' -ForegroundColor Cyan
& $(Quote $bunExe) run dev
"@

if (-not (Test-Path -LiteralPath $serverExe)) {
    throw '未找到后端程序 .local\bin\yingce-server.exe。'
}

$backend = Start-Process -FilePath $shell -WorkingDirectory (Join-Path $repoRoot 'backend') -PassThru -ArgumentList @('-NoLogo', '-NoExit', '-NoProfile', '-Command', $backendCmd)
$web = Start-Process -FilePath $shell -WorkingDirectory $webDir -PassThru -ArgumentList @('-NoLogo', '-NoExit', '-NoProfile', '-Command', $webCmd)

Write-Host "已启动后端窗口 PID $($backend.Id) 与前端窗口 PID $($web.Id)" -ForegroundColor Green

# 6. 等待后端就绪后再打开浏览器
$ready = $false
for ($i = 0; $i -lt 60; $i++) {
    Start-Sleep -Seconds 1
    if (Get-NetTCPConnection -LocalPort 8080 -State Listen -ErrorAction SilentlyContinue) { $ready = $true; break }
}
if ($ready) {
    Write-Host '后端已就绪，正在打开 http://localhost:3000 ...' -ForegroundColor Green
    Start-Sleep -Seconds 3
    Start-Process 'http://localhost:3000'
} else {
    Write-Host '后端启动较慢，请稍等片刻后手动打开 http://localhost:3000' -ForegroundColor Yellow
    Start-Process 'http://localhost:3000'
}

Write-Host '首次使用请先在页面注册账号（第一个注册的账号自动成为管理员），然后在「设置-模型渠道」里配置模型 API。' -ForegroundColor Cyan
Write-Host '关闭服务：运行同目录下的「停止影策.bat」。'
