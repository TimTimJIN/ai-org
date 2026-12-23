# Installed Windows task adapter. Registering tasks never clears STOP or starts a relay.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^case-[a-f0-9]{32}$')][string]$CaseId,
    [Parameter(Mandatory)][ValidateSet('Check','Monitor','Run','Install')][string]$Mode,
    [Parameter(Mandatory)][string]$Data,
    [string]$Python
)
$ErrorActionPreference = 'Stop'
$homeDir = (Resolve-Path -LiteralPath "$PSScriptRoot\..\..").Path
$native = Join-Path $homeDir 'native\ai-org.exe'
$env:AI_ORG_DATA = (Resolve-Path -LiteralPath $Data).Path
$root = Join-Path $env:AI_ORG_DATA 'autopilot'
if ($Mode -eq 'Run' -and (Test-Path -LiteralPath "$root\STOP")) { return }
if ($Mode -in 'Run','Install' -and ([string]::IsNullOrWhiteSpace($Python) -or -not (Test-Path -LiteralPath $Python -PathType Leaf))) {
    throw 'Python executable required for relay'
}
if ($Mode -eq 'Install') {
    if (-not $homeDir.StartsWith("$env:LOCALAPPDATA\ai-org\",[StringComparison]::OrdinalIgnoreCase) -or
        (Get-Content -LiteralPath "$Data\ai-org-home.txt" -Raw).Trim() -ne $homeDir) { throw 'Install from the active version only' }
    if (-not (Test-Path -LiteralPath $native -PathType Leaf)) { throw 'Missing executable' }
    if ($env:AI_ORG_AUTOPILOT_RUN) { throw 'Cannot install during a run' }
    $principal = New-ScheduledTaskPrincipal -UserId ([Security.Principal.WindowsIdentity]::GetCurrent().Name) -LogonType Interactive -RunLevel Limited
    foreach ($action in 'Monitor','Run') {
        $period = if ($action -eq 'Run') {15} else {5}
        $trigger = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1) -RepetitionInterval (New-TimeSpan -Minutes $period)
        $options = New-ScheduledTaskSettingsSet -StartWhenAvailable -WakeToRun:($action -eq 'Run') -MultipleInstances IgnoreNew -AllowStartIfOnBatteries:($action -eq 'Monitor') -DontStopIfGoingOnBatteries
        $arguments = '-NoProfile -NonInteractive -WindowStyle Hidden -File "{0}" -Mode {1} -CaseId {2} -Data "{3}"' -f $PSCommandPath,$action,$CaseId,$Data
        if ($action -eq 'Run') { $arguments += ' -Python "{0}"' -f $Python }
        $task = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -Argument $arguments
        Register-ScheduledTask -TaskName "ai-org queue $CaseId $action" -Action $task -Trigger $trigger -Settings $options -Principal $principal
    }
    return
}
if ($Mode -eq 'Run') {
    if (Test-Path -LiteralPath "$root\STOP") { return }
    if ((Get-Content -LiteralPath "$Data\ai-org-home.txt" -Raw).Trim() -ne $homeDir) { throw 'Inactive version' }
    & $Python "$PSScriptRoot\autopilot.py" tick --queue $CaseId --log
    exit $LASTEXITCODE
}
try {
    $health = & $native autopilot queue-health $CaseId | ConvertFrom-Json
    if ($LASTEXITCODE -or $null -eq $health.alert) { throw 'Diagnostic failed' }
} catch {
    $health = [pscustomobject]@{status='diagnostic_failed';alert=$true}
}
if ($Mode -eq 'Check') { $health | ConvertTo-Json -Compress; return }
$last = Join-Path $root "queue-$CaseId.notice"
$watch = Join-Path $root "queue-$CaseId.watch"
if (Test-Path -LiteralPath "$root\STOP") {
    if (-not (Test-Path -LiteralPath $watch) -or [IO.File]::ReadAllText($watch) -ne 'gap') {
        [IO.File]::WriteAllText($watch,'stopped')
    }
    [IO.File]::WriteAllText($last,'')
    return
}
# Keep the monitor's own clock. A worker that starts first after resume cannot erase the gap.
$previous = if (Test-Path -LiteralPath $watch) { [IO.File]::ReadAllText($watch) }
if ($previous -eq 'gap' -or ($previous -eq 'active' -and (Get-Item -LiteralPath $watch).LastWriteTimeUtc -lt [datetime]::UtcNow.AddMinutes(-35))) {
    [IO.File]::WriteAllText($watch,'gap')
    if (-not $health.alert) { $health = [pscustomobject]@{alert=$true;status='monitor_gap'} }
} else {
    $state = if ($health.status -in 'outside','limit','complete','stopped') {'inactive'} else {'active'}
    [IO.File]::WriteAllText($watch,$state)
}
if (-not $health.alert) {
    if (Test-Path -LiteralPath $last) { [IO.File]::WriteAllText($last,'') }
    return
}
if ((Test-Path -LiteralPath $last) -and [IO.File]::ReadAllText($last) -eq $health.status) { return }
$message = "ai-org queue requires attention ($CaseId): " + $health.status
[IO.File]::AppendAllText("$root\queue-alerts.log", (Get-Date -Format o) + " " + $message + [Environment]::NewLine)
$answer = (New-Object -ComObject WScript.Shell).Popup($message,60,'ai-org',48)
if ($answer -eq 1) {
    if ($health.status -eq 'monitor_gap') {
        [IO.File]::WriteAllText($last,'')
        [IO.File]::WriteAllText($watch,'active')
    } else {
        [IO.File]::WriteAllText($last,$health.status)
    }
}
