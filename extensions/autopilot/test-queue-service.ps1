# Run in a separate PowerShell process with a test build. No real tasks or desktop popups.
param([Parameter(Mandatory)][string]$Executable)
$ErrorActionPreference = 'Stop'
$tmp = Join-Path $env:TEMP ("ai-org-monitor-" + [guid]::NewGuid())
$c = 'case-' + ('a' * 32)
$env:LOCALAPPDATA=$tmp
$tmp="$tmp\ai-org\version test"
New-Item -ItemType Directory "$tmp\native" -Force | Out-Null
Copy-Item -LiteralPath $Executable -Destination "$tmp\native\ai-org.exe"
$q="$tmp\extensions\autopilot"
$data="$tmp\test-$([guid]::NewGuid())"
$root="$data\autopilot"
New-Item -ItemType Directory -Force $q,$root,"$data\cases"|Out-Null
Copy-Item "$PSScriptRoot\queue-service.ps1" $q -Force
$service="$q\queue-service.ps1"
$env:Path="$tmp\native"
if (Get-Command python.exe -ErrorAction SilentlyContinue) {throw "unexpected Python"}
$params=@{Data=$data;CaseId=$c}
foreach ($mode in 'Run','Install') {
 try { & $service @params -Mode $mode; throw "missing relay requirement" }
 catch { if ($_.Exception.Message -ne 'Python executable required for relay') {throw} }
}
$h=& $service @params -Mode Check|ConvertFrom-Json
if($h.status -ne 'no_queue'){throw $h.status}
if ((& $service @params -Mode Check -Python "$tmp\missing.exe"|ConvertFrom-Json).status -ne 'no_queue'){throw "legacy parameters"}
# Verify generated task arguments without registering or launching a task.
function New-ScheduledTaskPrincipal { 'principal' }
function New-ScheduledTaskTrigger { 'trigger' }
function New-ScheduledTaskSettingsSet { 'settings' }
function New-ScheduledTaskAction([string]$Execute,[string]$Argument) { $Argument }
function Register-ScheduledTask([string]$TaskName,[string]$Action) { $Action }
[IO.File]::WriteAllText("$data\ai-org-home.txt",$tmp,[Text.Encoding]::UTF8)
$tasks=@(& $service @params -Mode Install -Python "$tmp\native\ai-org.exe")
if ($tasks.Count -ne 2 -or $tasks[0] -notmatch '-Mode Monitor ' -or $tasks[0] -match '-Python' -or
    $tasks[1] -notmatch '-Mode Run ' -or -not $tasks[1].EndsWith(' -Python "'+$tmp+'\native\ai-org.exe"')) {throw "task arguments"}
$mockAnswer=-1
function New-Object([string]$ComObject){
 if ($ComObject -ne 'WScript.Shell'){throw "unexpected object"}
 $mock=[pscustomobject]@{Answer=$mockAnswer};Add-Member -InputObject $mock -MemberType ScriptMethod -Name Popup -Value {return $this.Answer};return $mock
}
function Test-NotificationCount([int]$n){ & $service @params -Mode Monitor
if([IO.File]::ReadAllLines("$root\queue-alerts.log").Count -ne $n){throw "expected $n"} }
Test-NotificationCount 1
Test-NotificationCount 2
$mockAnswer=1
Test-NotificationCount 3
Test-NotificationCount 3

$base="$root\queue-$c"
[IO.File]::WriteAllText("$base.json",(@{case=$c;project='test';steps=@(@{id='one';task='sample'})}|ConvertTo-Json -Depth 4))
[IO.File]::WriteAllText("$base.state.json",(@{next=1;pending='';digest=(Get-FileHash "$base.json").Hash.ToLower()}|ConvertTo-Json))
[IO.File]::WriteAllText("$base.watch",'active')
[IO.File]::SetLastWriteTimeUtc("$base.watch",[datetime]::UtcNow.AddMinutes(-507))
Test-NotificationCount 4
[IO.File]::SetLastWriteTimeUtc("$base.watch",[datetime]::UtcNow.AddMinutes(-507))
Test-NotificationCount 5
if ((Get-Content "$root\queue-alerts.log" -Tail 1) -notmatch "monitor_gap"){throw "gap"}
Test-NotificationCount 5
[IO.File]::WriteAllText("$root\STOP","")
Test-NotificationCount 5
if ((& $service @params -Mode Check|ConvertFrom-Json).status -ne 'stopped'){throw "STOP"}
& $service @params -Mode Run
"PASS check / timeout / acknowledge / consecutive gaps / STOP"
