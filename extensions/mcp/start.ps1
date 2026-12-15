param(
    [string]$Config = "$env:LOCALAPPDATA\ai-org\mcp\config.json",
    [string]$Python = "$env:LOCALAPPDATA\ai-org\mcp-venv\Scripts\python.exe"
)
$ErrorActionPreference = 'Stop'
& $Python (Join-Path $PSScriptRoot 'server.py') --config $Config
exit $LASTEXITCODE
