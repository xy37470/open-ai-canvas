# Read-only opcpay query: capabilities and product.
# Fill .local\opcpay.env first (copy from .local\opcpay.env.example).
$ErrorActionPreference = 'Stop'
$repoRoot = $PSScriptRoot
$envFile = Join-Path $repoRoot '.local\opcpay.env'

if (Test-Path -LiteralPath $envFile) {
    foreach ($line in Get-Content -LiteralPath $envFile -Encoding UTF8) {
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

if (-not $env:opcpay_api_key) {
    Write-Host 'opcpay_api_key is empty. Copy .local\opcpay.env.example to .local\opcpay.env and fill the key.' -ForegroundColor Yellow
    exit 1
}

$probe = Join-Path $repoRoot '.local\opcpay-probe'
$entry = Join-Path $probe 'node_modules\opcpay\index.mjs'
if (-not (Test-Path -LiteralPath $entry)) {
    throw 'opcpay package not found. Run: cd .local\opcpay-probe; npm install opcpay'
}

Push-Location $probe
try {
    $node = (Get-Command node -ErrorAction SilentlyContinue).Source
    if (-not $node) { $node = 'D:\tools\bun\bun-windows-x64\bun.exe' }
    Write-Host '--- capabilities ---' -ForegroundColor Cyan
    & $node $entry capabilities
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    Write-Host '--- product ---' -ForegroundColor Cyan
    & $node $entry product
    exit $LASTEXITCODE
} finally {
    Pop-Location
}
