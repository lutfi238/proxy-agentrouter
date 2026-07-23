@echo off
setlocal
cd /d "%~dp0"
echo Stopping old agentrouter-openai-proxy.exe instances...
taskkill /IM agentrouter-openai-proxy.exe /F >nul 2>nul

echo Starting AgentRouter OpenAI Proxy on port 7676...
set LISTEN_ADDR=:7676
start "" /B "%~dp0agentrouter-openai-proxy.exe"

echo Waiting for health check...
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ok=$false; for($i=0;$i -lt 40;$i++){ try { $r=Invoke-RestMethod -Uri 'http://127.0.0.1:7676/healthz' -TimeoutSec 1; if($r.ok -eq $true){ $ok=$true; break } } catch { Start-Sleep -Milliseconds 250 } }; if(-not $ok){ exit 1 }"
if errorlevel 1 (
  echo Proxy did not become ready. Run agentrouter-openai-proxy.exe from PowerShell to see the error.
  pause
  exit /b 1
)

echo.
echo Proxy is running.
echo Health: http://127.0.0.1:7676/healthz
echo Models: http://127.0.0.1:7676/models
echo Hermes base_url: http://172.29.48.1:7676
echo.
echo You can close this window; the proxy keeps running in the background.
pause