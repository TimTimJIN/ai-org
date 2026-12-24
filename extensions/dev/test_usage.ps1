. "$PSScriptRoot\usage.ps1" -Library
function Assert-Usage($Condition,$Name) {if (!$Condition) {throw $Name}}
$cases = @{0='normal';69='normal';70='conserve';90='essential';100='limited'}
foreach ($u in $cases.Keys) {
    $a = ConvertFrom-UsagePanel Claude @('22:30にリセットされます','private') @(
        @{Name='現在のセッション';Min=0;Max=100;Value=0},
        @{Name='すべてのモデル';Min=0;Max=100;Value=$u},
        @{Name='Claude Duet クレジット';Min=0;Max=100;Value=100})
    Assert-Usage ($a.Mode -eq $cases[$u] -and $a.Windows.Count -eq 2 -and $a.ResetLabels.Count -eq 1 -and $null -eq $a.CreditBalance) "window $u"
}
$b = ConvertFrom-UsagePanel Gemini @('AI クレジット残高: 1,200','残り 12％','private') @()
Assert-Usage ($b.CreditBalance -eq 1200 -and $b.Mode -eq 'conserve' -and ($b|ConvertTo-Json) -notmatch 'private') 'balance'
$c = ConvertFrom-UsagePanel Gemini @('AI credit balance: 0') @()
Assert-Usage ($c.Mode -eq 'unknown' -and $null -ne $c.CreditBalance -and $c.CreditBalance -eq 0) 'zero balance'
$d = ConvertFrom-UsagePanel Gemini @('AI credit balance: 10','AI credit balance: 40','残り100%','残り0%') @()
Assert-Usage ($null -eq $d.CreditBalance -and $d.Mode -eq 'unknown') 'duplicate'
$e = ConvertFrom-UsagePanel Gemini @('残り0回') @()
Assert-Usage ($e.Mode -eq 'limited') 'zero calls'
$f = ConvertFrom-UsagePanel Gemini @('101% remaining','AI credit balance: 1,2','1200 AI credits remaining') @()
Assert-Usage ($f.Mode -eq 'unknown' -and $f.CreditBalance -eq 1200) 'range'
$g = ConvertFrom-UsagePanel Claude @() @(@{Name='All models';Value=-1;Min=0;Max=100})
Assert-Usage ($g.Mode -eq 'unknown' -and $g.Windows.Count -eq 0) 'invalid'
$half = ConvertFrom-UsagePanel Claude @() @(@{Name='Current session';Min=0;Max=100;Value=2})
Assert-Usage ($half.Mode -eq 'unknown' -and $half.Windows.Count -eq 1) 'missing week'
$low = ConvertFrom-UsagePanel Claude @() @(@{Name='All models';Min=0;Max=100;Value=100})
Assert-Usage ($low.Mode -eq 'limited') 'single exhausted'
'13 checks passed'
