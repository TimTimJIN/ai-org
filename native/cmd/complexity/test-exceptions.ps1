. "$PSScriptRoot/verify-exceptions.ps1"
function New-TestPolicy([string]$expiry) {
    $entries = @()
    if ($expiry) {
        $entries += @{ Key = @{ Package='p'; Receiver=''; Name='F' };
            Approved='2026-01-01'; Expires=$expiry; Value=31; Reason='temporary' }
    }
    @{ Exceptions=$entries }
}
$empty = New-TestPolicy ''
$a = New-TestPolicy '2026-02-01'
$b = New-TestPolicy '2026-03-01'
Test-ExceptionTimeline @($empty, $a, $a, $empty)
foreach ($sequence in (@($a,$b), @($a,$empty,$a))) {
    try {
        Test-ExceptionTimeline $sequence
        throw 'Renewal went undetected'
    } catch {
        if ($_.Exception.Message -notlike 'Renewed exception *') { throw }
    }
}
'PASS exception history'
