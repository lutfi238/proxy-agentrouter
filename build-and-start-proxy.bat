@echo off
setlocal
cd /d "%~dp0"
echo Building agentrouter-openai-proxy.exe...
go build -trimpath -ldflags="-s -w" -o agentrouter-openai-proxy.exe .
if errorlevel 1 (
  echo Build failed.
  pause
  exit /b 1
)
call "%~dp0start-proxy.bat"