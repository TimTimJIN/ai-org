# Synthetic control files only. No scheduled tasks, UI or power changes.
$ErrorActionPreference='Stop'
$dir=Join-Path $env:TEMP ('codex-watch-'+[guid]::NewGuid())
$id=[guid]::NewGuid().ToString()
$c='case-'+('a'*32)
$script=Join-Path $PSScriptRoot 'codex-watch.ps1'
$opt=@{Data=$dir;AutomationId=$id;CaseId=$c;AutomationHome=$dir;State=$dir}
function Assert-Watch([string]$Reason) {
    $actual=& $script @opt -Mode Check
    if ($actual -ne $Reason){throw "expected $Reason, got $actual"}
    Write-Output $actual
}
$before=Get-Date
$plan=& $script @opt -Mode Plan
$at=[datetime]$plan.StartBoundary
if ($plan.Repetition.Interval -ne 'PT5M' -or $at.Minute % 5 -ne 2 -or
    $at -le $before -or $at -gt (Get-Date).AddMinutes(5)) {throw 'unexpected wake schedule'}
Write-Output 'schedule: PT5M'
Assert-Watch missing_data
New-Item -ItemType Directory -Force "$dir\autopilot\holds","$dir\cases\$c\relay","$dir\$id"|Out-Null
[IO.File]::WriteAllText("$dir\cases\$c\TASK.json",'{}')
Assert-Watch missing_automation
[IO.File]::WriteAllText("$dir\$id\automation.toml",'status = "ACTIVE"')
Assert-Watch no_heartbeat
& $script @opt -Mode Pulse
Assert-Watch ready
[IO.File]::SetLastWriteTimeUtc("$dir\$id.pulse",[datetime]::UtcNow.AddMinutes(-39))
Assert-Watch ready
[IO.File]::SetLastWriteTimeUtc("$dir\$id.pulse",[datetime]::UtcNow.AddMinutes(-40))
Assert-Watch missed_heartbeat
[IO.File]::SetLastWriteTimeUtc("$dir\$id.pulse",[datetime]::UtcNow.AddMinutes(3))
Assert-Watch clock_error
[IO.File]::WriteAllText("$dir\$id\automation.toml",'status = "PAUSED"')
Assert-Watch paused
[IO.File]::WriteAllText("$dir\autopilot\holds\$c.json",'{}')
Assert-Watch held
[IO.File]::WriteAllText("$dir\cases\$c\relay\STOP",'')
Assert-Watch stopped
[IO.File]::WriteAllText("$dir\autopilot\STOP",'')
Assert-Watch stopped
try { & $script @opt -Mode Pulse; throw 'overwrote stop' } catch { if ($_.Exception.Message -ne 'stopped'){throw} }
