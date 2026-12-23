# Windows complements the Codex desktop heartbeat. No AI CLI or repository writes.
[CmdletBinding()]
param(
    [ValidateSet('Pulse','Check','Watch','Plan','Install','Stop')][string]$Mode = 'Check',
    [Parameter(Mandatory)][string]$Data,
    [Parameter(Mandatory)][ValidatePattern('^case-[a-f0-9]{32}$')][string]$CaseId,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9-]{36}$')][string]$AutomationId,
    [string]$AutomationHome = "$HOME\.codex\automations",
    [string]$State = "$env:LOCALAPPDATA\ai-org\codex-watch"
)
$ErrorActionPreference = 'Stop'
$name = "ai-org Codex watch $CaseId"
$signal = Join-Path $State "$AutomationId.pulse"
$alarm = Join-Path $State "$AutomationId.alarm"
$config = Join-Path $AutomationHome "$AutomationId\automation.toml"
$root = Join-Path $Data 'autopilot'
function Get-CodexWatchStatus {
    if (!(Test-Path -LiteralPath "$Data\cases\$CaseId\TASK.json") -or !(Test-Path -LiteralPath $root)) {return 'missing_data'}
    if ((Test-Path -LiteralPath "$root\STOP") -or (Test-Path -LiteralPath "$Data\cases\$CaseId\relay\STOP")) {return 'stopped'}
    if (Test-Path -LiteralPath "$root\holds\$CaseId.json") {return 'held'}
    if (!(Test-Path -LiteralPath $config)) {return 'missing_automation'}
    if (![regex]::IsMatch([IO.File]::ReadAllText($config),'(?m)^status\s*=\s*"ACTIVE"\s*$')) {return 'paused'}
    if (!(Test-Path -LiteralPath $signal)) {return 'no_heartbeat'}
    $age = ([datetime]::UtcNow - (Get-Item -LiteralPath $signal).LastWriteTimeUtc).TotalMinutes
    if ($age -lt -2) {return 'clock_error'}
    if ($age -ge 40) {return 'missed_heartbeat'}
    return 'ready'
}
function New-CodexWatchTrigger {
    $now = Get-Date
    $first = $now.Date.AddHours($now.Hour).AddMinutes(2)
    while ($first -le $now) {$first=$first.AddMinutes(5)}
    New-ScheduledTaskTrigger -Once -At $first -RepetitionInterval (New-TimeSpan -Minutes 5)
}
if ($Mode -eq 'Plan') {New-CodexWatchTrigger; return}
if ($Mode -eq 'Check') {Get-CodexWatchStatus; return}
if ($Mode -eq 'Stop') {
    Disable-ScheduledTask -TaskName $name | Out-Null
    return
}
New-Item -ItemType Directory -Force -Path $State | Out-Null
if ($Mode -eq 'Pulse') {
    $status = Get-CodexWatchStatus
    if ($status -notin 'no_heartbeat','missed_heartbeat','ready') {throw $status}
    if ($status -eq 'missed_heartbeat') {
        [IO.File]::AppendAllText("$State\$AutomationId.events",([datetime]::UtcNow.ToString('o')+" recovered_after_gap"+[Environment]::NewLine))
    }
    [IO.File]::WriteAllText($alarm,'')
    [IO.File]::WriteAllText($signal,[datetime]::UtcNow.ToString('o'))
    return
}
if ($Mode -eq 'Install') {
    if ((Get-CodexWatchStatus) -ne 'ready') {throw 'Check heartbeat before installation'}
    if ($env:AI_ORG_AUTOPILOT_RUN) {throw 'Cannot install from relay'}
    if ($PSCommandPath -ne "$env:LOCALAPPDATA\ai-org\codex-watch\codex-watch.ps1") {throw 'Install only from local app folder'}
    $exe = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
    $arguments = '-NoProfile -NonInteractive -WindowStyle Hidden -File "{0}" -Mode Watch -Data "{1}" -CaseId {2} -AutomationId {3} -AutomationHome "{4}" -State "{5}"' -f $PSCommandPath,$Data,$CaseId,$AutomationId,$AutomationHome,$State
    $action = New-ScheduledTaskAction -Execute $exe -Argument $arguments
    $trigger = New-CodexWatchTrigger
    $settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -WakeToRun -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes 8)
    $principal = New-ScheduledTaskPrincipal -UserId ([Security.Principal.WindowsIdentity]::GetCurrent().Name) -LogonType Interactive -RunLevel Limited
    Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Settings $settings -Principal $principal
    return
}
function Write-CodexWatchEvent([string]$Reason) {
    [IO.File]::AppendAllText("$State\$AutomationId.events", ([datetime]::UtcNow.ToString('o')+" "+$Reason+[Environment]::NewLine))
}
$elapsed=[Diagnostics.Stopwatch]::StartNew()
$status=Get-CodexWatchStatus
Write-CodexWatchEvent $status
if ($status -in 'paused','stopped') {
    Disable-ScheduledTask -TaskName $name | Out-Null
    return
}
if ($status -ne 'ready') {
    if (!(Test-Path -LiteralPath $alarm) -or [IO.File]::ReadAllText($alarm) -ne $status) {
        $answer=(New-Object -ComObject WScript.Shell).Popup(("ai-org Codex: "+$status),60,'ai-org',48)
        if ($answer -eq 1) {[IO.File]::WriteAllText($alarm,$status)}
    }
    if ($status -ne 'missed_heartbeat') {return}
} else {
    [IO.File]::WriteAllText($alarm,'')
}
# Bridge the three-minute interval before the desktop heartbeat, without changing the power plan.
Add-Type -TypeDefinition @'
using System.Runtime.InteropServices;
public static class CodexWake {
 [DllImport("kernel32.dll")] public static extern uint SetThreadExecutionState(uint flags);
}
'@
try {
    if (![CodexWake]::SetThreadExecutionState([uint32]2147483649)) {throw 'Sleep prevention failed'}
    while ($elapsed.Elapsed.TotalSeconds -lt 240) {
        Start-Sleep -Seconds 10
        if ((Get-CodexWatchStatus) -notin 'ready','missed_heartbeat') {break}
    }
} finally {
    [void][CodexWake]::SetThreadExecutionState([uint32]2147483648)
}
