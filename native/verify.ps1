# The one entry of the full verification, for dev finish and promote.
# It reads where the tools are from a local file and stops if one is missing.
param([string]$Tools = (Join-Path $env:USERPROFILE '.ai-org\verify.json'))
$ErrorActionPreference = 'Stop'
try {
    $at = [IO.File]::ReadAllText($Tools) | ConvertFrom-Json
    foreach ($name in 'go', 'java', 'z3', 'tla') {
        $path = [string]$at.$name
        if ($path -notmatch '^[A-Za-z]:[\\/]' -or -not (Test-Path -LiteralPath $path -PathType Leaf)) { throw "missing tool: $name" }
    }
    if ([string]$at.corpus -notmatch '^[A-Za-z]:[\\/]' -or -not (Test-Path -LiteralPath $at.corpus -PathType Container)) { throw 'missing tool: corpus' }
} catch {
    [Console]::Error.WriteLine("verify: $($_.Exception.Message)")
    exit 1
}
# The tests must not see the session, its token or a redirected Git.
foreach ($name in @([Environment]::GetEnvironmentVariables().Keys)) {
    if ($name -match '^(AI_ORG_|GIT_|CLAUDE_|ANTHROPIC_|OPENAI_|GEMINI_|PHASE_TEST_)' -or
        $name -in 'GH_TOKEN', 'GITHUB_TOKEN', 'SSH_AUTH_SOCK', 'GOFLAGS', 'GOROOT', 'GOWORK', 'MUT_RUN') {
        [Environment]::SetEnvironmentVariable($name, $null)
    }
}
$folders = foreach ($name in 'go', 'java', 'z3') { Split-Path -Parent $at.$name }
$env:PATH = ($folders -join ';') + ';' + $env:PATH
$env:GOTOOLCHAIN = 'local'
$env:GOPROXY = 'off'
$env:TLA_JAR = $at.tla
$env:CORPUS = $at.corpus
Set-Location -LiteralPath $PSScriptRoot
& $at.go run ./cmd/check -standalone
exit $LASTEXITCODE
