# Run with PowerShell 7 in the repository being accepted. Read committed policies only.
[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Test-ExceptionTimeline {
    param([Parameter(Mandatory)][object[]]$Policies)
    $first = [Collections.Generic.Dictionary[string,string]]::new([StringComparer]::Ordinal)
    $previous = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    foreach ($policy in $Policies) {
        $current = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
        if ($policy.Exceptions -isnot [array]) { throw 'Exceptions must be an array' }
        foreach ($entry in $policy.Exceptions) {
            $receiver = if ($entry.Key.PSObject.Properties['Receiver']) { [string]$entry.Key.Receiver } else { '' }
            $key = ConvertTo-Json -Compress -InputObject @($entry.Key.Package, $receiver, $entry.Key.Name)
            $terms = ConvertTo-Json -Compress -InputObject @($entry.Approved, $entry.Expires, $entry.Value, $entry.Reason)
            if (-not $current.Add($key)) { throw "Duplicate exception $key" }
            if ($first.ContainsKey($key)) {
                if (-not $previous.Contains($key) -or $first[$key] -cne $terms) {
                    throw "Renewed exception $key"
                }
            } else {
                $first.Add($key, $terms)
            }
        }
        $previous = $current
    }
}

if ($MyInvocation.InvocationName -eq '.') { return }
$base = '83ca7056e47d946015e11caed0ed4ab8731d691d'
$path = 'native/cmd/complexity/functions.json'
$root = git rev-parse --show-toplevel
if ($LASTEXITCODE -ne 0) { throw 'Repository unavailable' }
$head = git rev-parse --verify HEAD
if ($LASTEXITCODE -ne 0) { throw 'Cannot resolve HEAD' }
$line = @(git -C $root rev-list --first-parent $head)
if ($LASTEXITCODE -ne 0 -or $base -notin $line) { throw 'Incomplete first-parent history' }
$changes = @(git -C $root rev-list --reverse --first-parent "$base..$head" -- $path)
if ($LASTEXITCODE -ne 0) { throw 'Cannot enumerate policies' }
$policies = foreach ($revision in (@($base) + $changes)) {
    $data = git -C $root show "${revision}:$path"
    if ($LASTEXITCODE -ne 0) { throw "Missing policy at $revision" }
    ($data -join "`n") | ConvertFrom-Json
}
Test-ExceptionTimeline -Policies @($policies)
"Exception history verified: $base..$head ($($changes.Count) changes)"
