param(
    [Parameter(Mandatory=$true)][string]$Data,
    [string]$Config = "$env:LOCALAPPDATA\ai-org\mcp\config.json",
    [string]$Environment = "$env:LOCALAPPDATA\ai-org\mcp-venv",
    [string]$PublicUrl = 'http://127.0.0.1:8766',
    [string]$Project = 'default'
)
$ErrorActionPreference = 'Stop'
if (-not (Test-Path -LiteralPath (Join-Path $Data 'cases') -PathType Container)) {
    throw 'Data must be an existing ai-org data folder with cases.'
}
if (-not (Test-Path -LiteralPath $Environment)) {
    & python -m venv $Environment
    if ($LASTEXITCODE -ne 0) { throw 'venv failed' }
}
$mcpPython = Join-Path $Environment 'Scripts\python.exe'
& $mcpPython -m pip install -r (Join-Path $PSScriptRoot 'requirements-lock.txt')
if ($LASTEXITCODE -ne 0) { throw 'Dependency installation failed' }
& $mcpPython -m pip check
if ($LASTEXITCODE -ne 0) { throw 'Dependency verification failed' }
if (-not (Test-Path -LiteralPath $Config)) {
    & $mcpPython (Join-Path $PSScriptRoot 'manage.py') --config $Config init --data $Data --public-url $PublicUrl --project $Project
    if ($LASTEXITCODE -ne 0) { throw 'MCP initialization failed' }
}
Write-Output "Installed MCP environment. Start with: powershell -File `"$PSScriptRoot\start.ps1`" -Config `"$Config`""
