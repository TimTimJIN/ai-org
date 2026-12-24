# Read only the selected usage view. Never navigate, send prompts or change a plan.
[CmdletBinding()]
param([switch]$Library)
$ErrorActionPreference = 'Stop'

function ConvertFrom-UsagePanel {
    param([ValidateSet('Claude','Gemini')]$Provider, [string[]]$Labels, [array]$Bars)
    $windows = @()
    $balance = $null
    $resets = @()
    $limits = @()
    if ($Provider -eq 'Claude') {
        $names = @{'現在のセッション'='session';'Current session'='session';'すべてのモデル'='week';'All models'='week'}
        foreach ($bar in $Bars) {
            if (!$names.ContainsKey($bar.Name) -or $bar.Min -ne 0 -or $bar.Max -ne 100 -or $null -eq $bar.Value) {continue}
            $u = [double]$bar.Value
            if ($u -ge 0 -and $u -le 100) {
                $windows += [ordered]@{Window=$names[$bar.Name];RemainingPct=[math]::Round(100-$u,2)}
            }
        }
        $resets = @($Labels | Where-Object {$_ -match '^\d{1,2}:\d\d( \([月火水木金土日]\))?にリセット(されます)?$'} | Select-Object -Unique)
    } else {
        foreach ($s in $Labels) {
            if ($s -match '^(?:AI\s*クレジット残高|AI credits balance|AI credit balance)\s*[:：]?\s*(\d{1,3}(?:,\d{3})+|\d{1,9})(?:\s*AI\s*クレジット)?$' -or
                $s -match '^(\d{1,3}(?:,\d{3})+|\d{1,9})\s*(?:AI credits remaining|AI\s*クレジット残り)$') {
                $limits += [long]($Matches[1].Replace(',',''))
            }
            if ($s -match '^(?:残り\s*(\d{1,3})\s*[%％]|(\d{1,3})%\s+remaining)$') {
                $p = [int]$Matches[1]+[int]$Matches[2]
                if ($p -le 100) {$windows += [ordered]@{Window='displayed';RemainingPct=$p}}
            }
            if ($s -match '^残り\s*(\d{1,6})\s*回$') {$windows += [ordered]@{Window='displayed';RemainingCount=[int]$Matches[1]}}
        }
        if ($limits.Count -eq 1) {$balance=$limits[0]}
    }
    $windows = @($windows | Group-Object { $_.Window } | Where-Object Count -eq 1 | ForEach-Object {$_.Group[0]})
    $pct = @($windows | Where-Object {$null -ne $_.RemainingPct} | ForEach-Object {$_.RemainingPct})
    $min = ($pct | Measure-Object -Minimum).Minimum
    $mode = if ($windows.Where({$null -ne $_.RemainingCount -and $_.RemainingCount -eq 0}).Count) {'limited'}
        elseif (!$pct.Count) {'unknown'} elseif ($min -eq 0) {'limited'} elseif ($min -le 10) {'essential'}
        elseif ($min -le 30) {'conserve'} elseif ($Provider -eq 'Claude' -and $windows.Count -lt 2) {'unknown'} else {'normal'}
    [pscustomobject]@{Provider=$Provider;ReadAt=[DateTimeOffset]::Now.ToString('o');Windows=$windows;ResetLabels=$resets;CreditBalance=$balance;Mode=$mode}
}

function Read-UsagePanel {
    param($Provider)
    $tree = [Windows.Automation.TreeScope]::Descendants
    $all = [Windows.Automation.Condition]::TrueCondition
    $sources = if ($Provider -eq 'Claude') {@('Claude')} else {@('Gemini','msedge','chrome')}
    $views = @()
    foreach ($proc in Get-Process -Name $sources -ErrorAction SilentlyContinue) {
        if (!$proc.MainWindowHandle) {continue}
        try {
            $win = [Windows.Automation.AutomationElement]::FromHandle($proc.MainWindowHandle)
            if ($proc.Name -in 'msedge','chrome') {
                if ($proc.MainWindowTitle -notmatch 'Gemini|Google One') {continue}
                $address = @($win.FindAll($tree,$all) | Where-Object {$_.Current.ClassName -eq 'OmniboxViewViews'})
                if ($address.Count -ne 1) {continue}
                $url = $address[0].GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).Current.Value
                if ($url -notmatch '^(https://)?(gemini\.google\.com/|one\.google\.com/ai/credits(?:[/?#]|$))') {continue}
            }
            $nodes = $win.FindAll($tree,$all)
            $labels = @($nodes | Where-Object {$_.Current.ControlType -eq [Windows.Automation.ControlType]::Text -and !$_.Current.IsOffscreen} | ForEach-Object {$_.Current.Name.Trim()})
            $bars = @()
            if ($Provider -eq 'Claude') {
                if (!($labels -match '^(使用量|Usage)$') -or !($labels -match '^(週間制限|Weekly limits)$')) {continue}
                foreach ($node in $nodes) {
                    if ($node.Current.ControlType -ne [Windows.Automation.ControlType]::ProgressBar) {continue}
                    $range=$node.GetCurrentPattern([Windows.Automation.RangeValuePattern]::Pattern).Current
                    $bars += @{Name=$node.Current.Name;Value=$range.Value;Min=$range.Minimum;Max=$range.Maximum}
                }
            } else {
                if (!($labels -match '^(使用量上限|使用量の上限|Usage limits|AI クレジット|AI credits)$')) {continue}
                if ($nodes | Where-Object {$_.Current.ClassName -match 'ql-editor' -and !$_.Current.IsOffscreen}) {continue}
            }
            $views += ConvertFrom-UsagePanel $Provider $labels $bars
        } catch {continue}
    }
    if ($views.Count -eq 1) {return $views[0]}
    ConvertFrom-UsagePanel $Provider @() @()
}
if (!$Library) {
    Add-Type -AssemblyName UIAutomationClient
    Add-Type -AssemblyName UIAutomationTypes
    @(Read-UsagePanel Claude; Read-UsagePanel Gemini) | ConvertTo-Json -Depth 6 -Compress
}
