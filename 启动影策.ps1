# 影策（Open AI Canvas）本地一键启动
# 项目目录：D:\open-ai-canvas，全部数据/缓存都在 D 盘
[CmdletBinding()]
param(
    [switch]$NoBrowser,
    [switch]$Hidden
)

$ErrorActionPreference = 'Stop'
$repoRoot = $PSScriptRoot
$webDir = Join-Path $repoRoot 'web'
$dataDir = Join-Path $repoRoot '.local\project-workbench-debug'
$serverExe = Join-Path $repoRoot '.local\bin\yingce-server.exe'
$bunCache = Join-Path $repoRoot '.local\bun-cache'

# Go 编译链接和 SQLite 运行期临时文件统一放仓库缓存目录；
# 系统盘空间不足时 SQLite 会报 "unable to open database file"。
$tmpDir = Join-Path $repoRoot '.local\cache\tmp'
New-Item -ItemType Directory -Force -Path $tmpDir | Out-Null
$env:GOTMPDIR = $tmpDir
$env:TMP = $tmpDir
$env:TEMP = $tmpDir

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

# 2.1 后端程序缺失时自动编译（SQLite 需要 CGO 与 gcc）
if (-not (Test-Path -LiteralPath $serverExe)) {
    Write-Host '未找到后端程序，正在编译（首次约 2 分钟）...' -ForegroundColor Yellow
    $env:CGO_ENABLED = '1'
    # GOROOT 必须与所用的 go 二进制一致，否则会报 compile version does not match go tool version。
    $goExe = 'C:\Program Files\Go\bin\go.exe'
    if (-not (Test-Path -LiteralPath $goExe)) {
        $goCmd = Get-Command go -ErrorAction SilentlyContinue
        if (-not $goCmd) { throw '未找到 Go，请先安装 Go 1.25+ 并加入 PATH。' }
        $goExe = $goCmd.Source
    }
    $goRoot = Split-Path (Split-Path $goExe -Parent) -Parent
    if (Test-Path -LiteralPath (Join-Path $goRoot 'bin\go.exe')) { $env:GOROOT = $goRoot }
    $gccExe = @(
        $env:CC,
        'D:\dev-tools\w64devkit\w64devkit\bin\gcc.exe',
        'D:\tools\w64devkit\w64devkit\bin\gcc.exe',
        'C:\msys64\mingw64\bin\gcc.exe',
        'D:\msys64\mingw64\bin\gcc.exe'
    ) | Where-Object { $_ -and (Test-Path -LiteralPath $_) } | Select-Object -First 1
    if (-not $gccExe) {
        $gccCmd = Get-Command gcc -ErrorAction SilentlyContinue
        if ($gccCmd) { $gccExe = $gccCmd.Source }
    }
    if (-not $gccExe) { throw '未找到 gcc：SQLite 后端需要 CGO 编译，请安装 w64devkit 或把 CC 指向 gcc.exe。' }
    $env:CC = $gccExe
    $env:PATH = "$(Split-Path -Parent $gccExe);$env:PATH"
    $env:GOCACHE = Join-Path $repoRoot '.local\cache\go-build'
    $env:GOMODCACHE = Join-Path $repoRoot '.local\cache\go-mod'
    $env:GOPROXY = 'https://goproxy.cn,direct'
    Push-Location (Join-Path $repoRoot 'backend')
    try {
        & $goExe build -trimpath -o $serverExe ./cmd/server
        if ($LASTEXITCODE -ne 0) { throw '后端编译失败，请检查 gcc 与 Go 是否可用。' }
    } finally {
        Pop-Location
    }
}

# 3. 端口检查：若两个端口都已由影策正常提供服务，则直接打开页面，避免重复启动时误报。
$busyPorts = @()
foreach ($port in @(3000, 8080)) {
    $busy = Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($busy) { $busyPorts += "端口 $port 已被占用（PID $($busy.OwningProcess)）" }
}
if ($busyPorts.Count -gt 0) {
    $healthy = $false
    try {
        $backendOk = (Invoke-WebRequest -Uri 'http://127.0.0.1:8080/api/health' -UseBasicParsing -TimeoutSec 4).StatusCode -eq 200
        $frontendOk = (Invoke-WebRequest -Uri 'http://localhost:3000/' -UseBasicParsing -TimeoutSec 4).StatusCode -eq 200
        $healthy = $backendOk -and $frontendOk
    } catch { $healthy = $false }
    if ($healthy) {
        Write-Host '影策已经在运行，直接打开页面。' -ForegroundColor Green
        if (-not $NoBrowser -and -not $Hidden) { Start-Process 'http://localhost:3000' }
        exit 0
    }
    Write-Host ($busyPorts -join '；') + '。请先运行「停止影策.bat」或关闭占用程序。' -ForegroundColor Red
    exit 1
}

# 4. 准备数据目录
foreach ($dir in @($dataDir, (Join-Path $repoRoot '.local\cache\go-build'), (Join-Path $repoRoot '.local\cache\go-mod'))) {
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
}

# 4.1 一人付密钥只从本机未入库的 .local\opcpay.env 注入服务端进程环境。
# 不打印值、不拼进命令行；子进程（后端）直接继承环境变量。
$opcpayEnvFile = Join-Path $repoRoot '.local\opcpay.env'
if (Test-Path -LiteralPath $opcpayEnvFile) {
    foreach ($line in Get-Content -LiteralPath $opcpayEnvFile -Encoding UTF8) {
        $trimmed = $line.Trim()
        if (-not $trimmed -or $trimmed.StartsWith('#')) { continue }
        $separator = $trimmed.IndexOf('=')
        if ($separator -lt 1) { continue }
        $name = $trimmed.Substring(0, $separator).Trim()
        $value = $trimmed.Substring($separator + 1).Trim()
        if ($value.Length -ge 2 -and (($value.StartsWith('"') -and $value.EndsWith('"')) -or ($value.StartsWith("'") -and $value.EndsWith("'")))) {
            $value = $value.Substring(1, $value.Length - 2)
        }
        if ($name -match '^[A-Za-z_][A-Za-z0-9_]*$') {
            Set-Item -Path ("Env:" + $name) -Value $value
        }
    }
}

# 5. 定位 PowerShell
$shell = (Get-Command pwsh -ErrorAction SilentlyContinue).Source
if (-not $shell) { $shell = (Get-Command powershell.exe -ErrorAction SilentlyContinue).Source }
if (-not $shell) { throw '未找到 PowerShell。' }

function Quote([string]$v) { return "'" + $v.Replace("'", "''") + "'" }

$logDir = Join-Path $repoRoot '.local\logs'
if ($Hidden) {
    New-Item -ItemType Directory -Force -Path $logDir | Out-Null
    $redirBackend = " *> $(Quote (Join-Path $logDir 'backend.log'))"
    $redirWeb = " *> $(Quote (Join-Path $logDir 'frontend.log'))"
} else {
    $redirBackend = ''
    $redirWeb = ''
}

$backendCmd = @"
`$Host.UI.RawUI.WindowTitle = '影策-后端 (8080)'
`$env:CANVAS_BACKEND_ADDR = '127.0.0.1:8080'
`$env:CANVAS_BACKEND_DATA_DIR = $(Quote $dataDir)
`$env:CANVAS_CORS_ORIGINS = 'http://localhost:3000,http://127.0.0.1:3000'
`$env:GOCACHE = $(Quote (Join-Path $repoRoot '.local\cache\go-build'))
`$env:GOMODCACHE = $(Quote (Join-Path $repoRoot '.local\cache\go-mod'))
`$env:GOPROXY = 'https://goproxy.cn,direct'
Write-Host '影策后端：http://127.0.0.1:8080' -ForegroundColor Cyan
& $(Quote $serverExe)$redirBackend
"@

$webCmd = @"
`$Host.UI.RawUI.WindowTitle = '影策-前端 (3000)'
`$env:BUN_INSTALL_CACHE_DIR = $(Quote $bunCache)
`$env:VITE_API_PROXY_TARGET = 'http://127.0.0.1:8080'
Write-Host '影策前端：http://localhost:3000' -ForegroundColor Cyan
& $(Quote $bunExe) run dev$redirWeb
"@

if (-not (Test-Path -LiteralPath $serverExe)) {
    throw '未找到后端程序 .local\bin\yingce-server.exe。'
}

$winArgs = @{}
$argTail = @('-NoLogo', '-NoProfile', '-Command')
if ($Hidden) {
    $winArgs['WindowStyle'] = 'Hidden'
} else {
    $argTail = @('-NoLogo', '-NoExit', '-NoProfile', '-Command')
}

$backend = Start-Process -FilePath $shell -WorkingDirectory (Join-Path $repoRoot 'backend') -PassThru @winArgs -ArgumentList ($argTail + $backendCmd)
$web = Start-Process -FilePath $shell -WorkingDirectory $webDir -PassThru @winArgs -ArgumentList ($argTail + $webCmd)

Write-Host "已启动后端窗口 PID $($backend.Id) 与前端窗口 PID $($web.Id)" -ForegroundColor Green

# 6. 等待后端就绪后再打开浏览器
$ready = $false
for ($i = 0; $i -lt 60; $i++) {
    Start-Sleep -Seconds 1
    if (Get-NetTCPConnection -LocalPort 8080 -State Listen -ErrorAction SilentlyContinue) { $ready = $true; break }
}
if ($ready) {
    Write-Host '后端已就绪。' -ForegroundColor Green
    if (-not $NoBrowser -and -not $Hidden) {
        Write-Host '正在打开 http://localhost:3000 ...' -ForegroundColor Green
        Start-Sleep -Seconds 3
        Start-Process 'http://localhost:3000'
    }
} else {
    Write-Host '后端启动较慢，请稍等片刻后手动打开 http://localhost:3000' -ForegroundColor Yellow
    if (-not $NoBrowser -and -not $Hidden) { Start-Process 'http://localhost:3000' }
}

Write-Host '首次使用请先在页面注册账号（第一个注册的账号自动成为管理员），然后在「设置-模型渠道」里配置模型 API。' -ForegroundColor Cyan
Write-Host '关闭服务：运行同目录下的「停止影策.bat」。'
