param(
    [switch]$Build
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location -LiteralPath $Root

Write-Host "Stopping old agentrouter-openai-proxy.exe instances..."
Get-Process -Name agentrouter-openai-proxy -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Milliseconds 500

if ($Build) {
    Write-Host "Building agentrouter-openai-proxy.exe..."
    go build -trimpath -ldflags="-s -w" -o agentrouter-openai-proxy.exe .
}

if (-not (Test-Path -LiteralPath ".\agentrouter-openai-proxy.exe")) {
    throw "agentrouter-openai-proxy.exe not found. Run: .\restart-proxy.ps1 -Build"
}

Write-Host "Starting proxy on configured LISTEN_ADDR..."
$env:LISTEN_ADDR = if ($env:LISTEN_ADDR) { $env:LISTEN_ADDR } else { ":7676" }
$process = Start-Process -FilePath ".\agentrouter-openai-proxy.exe" -PassThru -WorkingDirectory $Root

$ready = $false
foreach ($i in 1..40) {
    try {
        $health = Invoke-RestMethod -Uri "http://127.0.0.1:7676/healthz" -TimeoutSec 1
        if ($health.ok -eq $true) {
            $ready = $true
            break
        }
    } catch {
        Start-Sleep -Milliseconds 250
    }
}

if (-not $ready) {
    throw "Proxy started as PID $($process.Id), but /healthz did not become ready."
}

Write-Host "Proxy running."
Write-Host "PID: $($process.Id)"
Write-Host "Health: http://127.0.0.1:7676/healthz"
Write-Host "Hermes base_url: http://172.29.48.1:7676"
Write-Host "Press Enter to close this window. The proxy process will keep running."
Read-Host | Out-Null