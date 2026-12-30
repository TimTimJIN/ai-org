# ai-org relay：Claude・Codex アプリの画面を UI Automation で読み書きする。
# 標準入力に JSON {"action": "probe|read|send", "app": "claude|codex", "title": "<会話名>", "text": "...", "nonce": "..."}
# 標準出力に JSON {"ok": true, ...} または {"ok": false, "error": "..."}
# 決めた会話が表示されていない・入力欄が1つに決まらない・書きかけの文がある・貼り付けを確かめられない、のどれでも送らずに止まる。
$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

function Out-Result($value) { [Console]::Out.Write(($value | ConvertTo-Json -Compress -Depth 4)) }

try {
    Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
    Add-Type -Namespace AiOrg -Name Win -MemberDefinition @'
[DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int cx, int cy, uint flags);
[DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr h, uint cmd);
[DllImport("user32.dll")] public static extern int GetWindowLong(IntPtr h, int index);
[DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int cmd);
[DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
[DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
[DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, IntPtr pid);
[DllImport("user32.dll", EntryPoint = "GetWindowThreadProcessId")] public static extern uint GetWindowThreadProcessId2(IntPtr h, out uint pid);
[DllImport("kernel32.dll")] public static extern uint GetCurrentThreadId();
[DllImport("user32.dll")] public static extern bool AttachThreadInput(uint a, uint b, bool attach);
[DllImport("user32.dll")] public static extern bool BringWindowToTop(IntPtr h);
[StructLayout(LayoutKind.Sequential)] public struct LASTINPUTINFO { public uint cbSize; public uint dwTime; }
[DllImport("user32.dll")] public static extern bool GetLastInputInfo(ref LASTINPUTINFO info);
public static uint IdleMilliseconds() {
    LASTINPUTINFO info = new LASTINPUTINFO(); info.cbSize = (uint)System.Runtime.InteropServices.Marshal.SizeOf(info);
    if (!GetLastInputInfo(ref info)) { return 0; }
    return (uint)Environment.TickCount - info.dwTime;
}
public static uint LastInputTick() {
    LASTINPUTINFO info = new LASTINPUTINFO(); info.cbSize = (uint)System.Runtime.InteropServices.Marshal.SizeOf(info);
    if (!GetLastInputInfo(ref info)) { throw new InvalidOperationException("利用者の入力時刻を確認できません。"); }
    return info.dwTime;
}
'@
    function Show-WithoutActivation([IntPtr]$h) {
        Write-Trace "Show-WithoutActivation $h before=$([AiOrg.Win]::GetForegroundWindow())"
        # SW_SHOWNOACTIVATE。入力フォーカス・キー・クリップボードは使わない。
        if ([AiOrg.Win]::IsIconic($h)) { [AiOrg.Win]::ShowWindow($h, 4) | Out-Null }
        $above = [AiOrg.Win]::GetWindow($h, 3) # GW_HWNDPREV
        $topmost = ([AiOrg.Win]::GetWindowLong($h, -20) -band 8) -ne 0
        $flags = 0x0010 -bor 0x0040 -bor 0x0001 -bor 0x0002 # NOACTIVATE|SHOWWINDOW|NOSIZE|NOMOVE
        try {
            if (-not [AiOrg.Win]::SetWindowPos($h, [IntPtr](-1), 0, 0, 0, 0, $flags)) {
                throw '窓を非アクティブ表示できません。手動で会話を表示して再開してください。'
            }
            Start-Sleep -Milliseconds 1000
        } finally {
            if ($topmost) {
                [AiOrg.Win]::SetWindowPos($h, [IntPtr](-1), 0, 0, 0, 0, $flags) | Out-Null
            } else {
                [AiOrg.Win]::SetWindowPos($h, [IntPtr](-2), 0, 0, 0, 0, $flags) | Out-Null
                if ($above -ne [IntPtr]::Zero) { [AiOrg.Win]::SetWindowPos($h, $above, 0, 0, 0, 0, $flags) | Out-Null }
            }
        }
    }
    # 前面にしないと動かない操作（ChatGPT アプリのモードのメニュー、隠れた窓のサイドバー）だけ、窓を借りる。
    # 利用者がキーボード・マウスを2秒以上触っていないときに限り、前面にして操作し、すぐ元の窓を前面に戻す。
    # 触っている間は「BUSY:」で返す（中継は少し待ってからやり直す。BUSY はいつも送信ボタンを押す前なので、再送にはならない）。
    function Wait-Idle {
        foreach ($i in 1..100) {
            if ([AiOrg.Win]::IdleMilliseconds() -ge 2000) { return }
            Start-Sleep -Milliseconds 300
        }
        throw 'BUSY: 利用者が PC を操作中なので、窓を前面にする操作を待っています。'
    }
    function Write-Trace([string]$message) {
        # 調べるとき用：環境変数 AI_ORG_RELAY_TRACE にファイルのパスがあれば、前面の切り替えなどを書き残す。
        if ($env:AI_ORG_RELAY_TRACE) {
            try { Add-Content -LiteralPath $env:AI_ORG_RELAY_TRACE -Value ("{0} [{1}] {2}" -f (Get-Date -Format 'HH:mm:ss.fff'), $req.action, $message) -Encoding UTF8 } catch { }
        }
    }
    function Set-Front([IntPtr]$h) {
        # キーは送らない（ALT キーの押し下げは、利用者のアプリやメニューバーを動かすため使わない）。
        # 前面の窓の入力に一時的に相乗りして前面を移す（Windows は裏のプログラムの前面化を止めるため）。
        if ([AiOrg.Win]::GetForegroundWindow() -eq $h) { return $true }
        foreach ($try in 1..3) {
            $fg = [AiOrg.Win]::GetForegroundWindow()
            $fgThread = if ($fg -ne [IntPtr]::Zero) { [AiOrg.Win]::GetWindowThreadProcessId($fg, [IntPtr]::Zero) } else { 0 }
            $me = [AiOrg.Win]::GetCurrentThreadId()
            $attached = $false
            if ($fgThread -and $fgThread -ne $me) { $attached = [AiOrg.Win]::AttachThreadInput($me, $fgThread, $true) }
            try { [AiOrg.Win]::BringWindowToTop($h) | Out-Null; [AiOrg.Win]::SetForegroundWindow($h) | Out-Null }
            finally { if ($attached) { [AiOrg.Win]::AttachThreadInput($me, $fgThread, $false) | Out-Null } }
            Start-Sleep -Milliseconds 200
            if ([AiOrg.Win]::GetForegroundWindow() -eq $h) { return $true }
        }
        return $false
    }
    $script:borrowed = [IntPtr]::Zero
    function Enter-Foreground([IntPtr]$h, [switch]$Immediate) {
        if ($Immediate) {
            if ([AiOrg.Win]::IdleMilliseconds() -lt 2000) { throw 'BUSY: 利用者が操作中のため画面の更新を見送ります。' }
        } else { Wait-Idle }
        $script:borrowed = [AiOrg.Win]::GetForegroundWindow()
        Write-Trace "Enter-Foreground target=$h previous=$($script:borrowed)"
        # 画面のロック中などは前面にできない。まだ送っていないので、待ってやり直してもらう。
        if (-not (Set-Front $h)) { $script:borrowed = [IntPtr]::Zero; throw 'BUSY: 窓を前面にできません（画面のロック中など）。待っています。' }
        Start-Sleep -Milliseconds 500
    }
    $script:restoreFailed = $false
    $script:launched = $false
    function Restore-Window([IntPtr]$h) {
        # 戻せたことを確かめる。拒まれたら少し待って3回まで。戻せなければ、結果に restore_failed を付けて知らせる（再送はしない）。
        foreach ($try in 1..3) {
            if (Set-Front $h) { return $true }
            Start-Sleep -Milliseconds 300
        }
        $script:restoreFailed = $true
        return $false
    }
    function Exit-Foreground {
        if ($script:borrowed -ne [IntPtr]::Zero) {
            $ok = Restore-Window $script:borrowed
            Write-Trace "Exit-Foreground restore=$($script:borrowed) ok=$ok now=$([AiOrg.Win]::GetForegroundWindow())"
            if ($ok) { $script:borrowed = [IntPtr]::Zero }
        }
    }
    function Test-Locked {
        # 画面のロック中は、アプリの画面が止まり、入力欄への書き込みが失敗・遅延する。送る操作はロックが解けるまで待つ。
        $fg = [AiOrg.Win]::GetForegroundWindow()
        if ($fg -eq [IntPtr]::Zero) { return $true }
        $fgPid = 0
        [void][AiOrg.Win]::GetWindowThreadProcessId2($fg, [ref]$fgPid)
        if ($fgPid -eq 0) { return $true }  # 前面の窓の持ち主がない（画面の消灯・ロックの切り替わり中など）
        try { return (@('LockApp', 'Idle') -contains (Get-Process -Id $fgPid -ErrorAction Stop).ProcessName) } catch { return $false }
    }
    $req = [Console]::In.ReadToEnd() | ConvertFrom-Json
    if (($req.action -eq 'send' -or $req.switch) -and (Test-Locked)) { throw 'BUSY: 画面がロックされています。ロックが解けるまで待っています。' }
    # 入力欄への書き込み（SetValue）や、ボタン・サイドバーの Invoke は、アプリが窓を前面にしてしまう（Chromium の作り）。
    # そこで、送る操作は利用者が2秒以上触っていないときに始め、終わったら（失敗でも）利用者の窓を前面に戻す。
    $script:userWindow = [IntPtr]::Zero
    if ($req.action -eq 'send') { Wait-Idle; $script:sendInputTick = [AiOrg.Win]::LastInputTick() }
    if ($req.action -eq 'send' -or $req.switch) { $script:userWindow = [AiOrg.Win]::GetForegroundWindow() }
    function Restore-UserWindow {
        $u = $script:userWindow
        if ($u -ne [IntPtr]::Zero -and [AiOrg.Win]::GetForegroundWindow() -ne $u) {
            $ok = Restore-Window $u
            Write-Trace "Restore-UserWindow $u ok=$ok"
            if (-not $ok) { return }
        }
        $script:userWindow = [IntPtr]::Zero
    }
    $AE = [System.Windows.Automation.AutomationElement]
    $CT = [System.Windows.Automation.ControlType]
    $desc = [System.Windows.Automation.TreeScope]::Descendants

    # アプリの窓（Claude：Claude デスクトップ、Codex：OpenAI.Codex パッケージの ChatGPT.exe）
    if ($req.app -eq 'claude') { $procName = 'claude'; $pathMark = '\Claude_' }
    elseif ($req.app -eq 'codex') { $procName = 'ChatGPT'; $pathMark = '\OpenAI.Codex_' }
    elseif ($req.app -eq 'gemini' -and $req.kind -eq 'chat' -and $req.completion_check) {
        $procName = 'Gemini'; $pathMark = "$env:LOCALAPPDATA\Google\Gemini\app-"
    }
    else { throw "未対応のアプリです：$($req.app)" }
    function Get-AppIds {
        return , @(Get-Process -Name $procName -ErrorAction SilentlyContinue | Where-Object {
            $_.Path -and $_.Path.Contains($pathMark) } | ForEach-Object { $_.Id })
    }
    function Get-AppWindows($appIds) {
        # 本体の窓と、別の窓に出した会話（ポップアウト）の両方を探す。トレイだけにあるときは窓がない。
        if ($appIds.Count -eq 0) { return , @() }
        return , @($AE::RootElement.FindAll([System.Windows.Automation.TreeScope]::Children,
            [System.Windows.Automation.Condition]::TrueCondition) | Where-Object { $appIds -contains $_.Current.ProcessId })
    }
    # 自動起動（launch）：調査の通常チャット（Claude・Gemini）へ送る前だけ。読む・確かめるとき、
    # 書き込み後の反映待ち（pending_only）では起動しない。起動するのは決まった場所のアプリだけ（依頼から場所や引数を受け取らない）。
    # 1回の送信で起動するのは最大1回：起動した回は launched を返し、中継は以後 launch_wait（起動せず待つだけ）で呼ぶ。
    function Test-LaunchTarget {
        return [bool]($req.action -eq 'send' -and -not $req.pending_only -and $req.kind -eq 'chat' -and
            @('claude', 'gemini') -ccontains [string]$req.app)
    }
    function Test-CanLaunch { return [bool]($req.launch -and (Test-LaunchTarget)) }
    function Test-LaunchWait { return [bool](($req.launch -or $req.launch_wait) -and (Test-LaunchTarget)) }
    function Get-LaunchCommand {
        # [起動ファイル, 引数（なければ $null）, 起動ファイルの署名者の組織名]
        if ($req.app -eq 'claude') {
            return , @("$env:WINDIR\explorer.exe", 'shell:AppsFolder\Claude_pzs8sxrjxfjjc!Claude', 'Microsoft Corporation')
        }
        if ($req.app -eq 'gemini') { return , @("$env:LOCALAPPDATA\Google\Gemini\Gemini.exe", $null, 'Google LLC') }
        throw "自動起動に対応していないアプリです：$($req.app)"
    }
    function Test-TrustedLauncher([string]$path, [string]$organization) {
        # 起動ファイルの Authenticode 署名を OS（WinVerifyTrust、失効確認のための通信はしない）で検証し、署名者の組織名も照合する。
        if (-not ('AiOrg.Trust' -as [type])) {
            Add-Type -Namespace AiOrg -Name Trust -MemberDefinition @'
[StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)] public struct FILE_INFO { public uint cbStruct; public string pcwszFilePath; public IntPtr hFile; public IntPtr pgKnownSubject; }
[StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)] public struct DATA { public uint cbStruct; public IntPtr pPolicyCallbackData; public IntPtr pSIPClientData; public uint dwUIChoice; public uint fdwRevocationChecks; public uint dwUnionChoice; public IntPtr pFile; public uint dwStateAction; public IntPtr hWVTStateData; public IntPtr pwszURLReference; public uint dwProvFlags; public uint dwUIContext; public IntPtr pSignatureSettings; }
[DllImport("wintrust.dll", CharSet = CharSet.Unicode)] static extern int WinVerifyTrust(IntPtr hwnd, [MarshalAs(UnmanagedType.LPStruct)] Guid action, ref DATA data);
public static int Verify(string path) {
    FILE_INFO file = new FILE_INFO(); file.cbStruct = (uint)Marshal.SizeOf(typeof(FILE_INFO)); file.pcwszFilePath = path;
    IntPtr pFile = Marshal.AllocHGlobal(Marshal.SizeOf(typeof(FILE_INFO)));
    try {
        Marshal.StructureToPtr(file, pFile, false);
        DATA data = new DATA(); data.cbStruct = (uint)Marshal.SizeOf(typeof(DATA));
        data.dwUIChoice = 2; data.dwUnionChoice = 1; data.pFile = pFile; data.dwProvFlags = 0x1000; // UI なし・ファイル・キャッシュのみ
        return WinVerifyTrust(new IntPtr(-1), new Guid("00AAC56B-CD44-11d0-8CC2-00C04FC295EE"), ref data);
    } finally { Marshal.FreeHGlobal(pFile); }
}
'@
        }
        if ([AiOrg.Trust]::Verify($path) -ne 0) { return $false }
        try { $subject = [System.Security.Cryptography.X509Certificates.X509Certificate]::CreateFromSignedFile($path).Subject }
        catch { return $false }
        return [bool]($subject -cmatch ('(^|, )O=' + [regex]::Escape($organization) + '(,|$)'))
    }
    function Start-StoppedApp {
        # 利用者の操作中・画面のロック中は起動しない（起動した窓が前面に出るため）。まだ何も送っていない。
        if ([AiOrg.Win]::IdleMilliseconds() -lt 2000) { throw 'BUSY: 利用者が PC を操作中なので、アプリの起動を待っています。' }
        if (Test-Locked) { throw 'BUSY: 画面がロックされています。ロックが解けてからアプリを起動します。' }
        $command = Get-LaunchCommand
        if (-not (Test-Path -LiteralPath $command[0] -PathType Leaf)) { throw 'アプリの起動ファイルが見つかりません。送っていません。' }
        if (-not (Test-TrustedLauncher $command[0] $command[2])) { throw 'アプリの起動ファイルの署名を確認できません。起動・送信していません。' }
        Write-Trace "Start-StoppedApp $($req.app)"
        $script:launched = $true  # 起動命令を出す前に印を付ける（失敗しても、この送信では再び起動しない）
        if ($command[1]) { Start-Process -FilePath $command[0] -ArgumentList $command[1] | Out-Null }
        else { Start-Process -FilePath $command[0] | Out-Null }
        # 窓が出るまで最長30秒待つ（送信の呼び出し全体の90秒の上限より短く）。出ても出なくても、この回は送らない。
        foreach ($i in 1..60) {
            Start-Sleep -Milliseconds 500
            # 窓が出た直後は画面の初期化が続き、書き込んだ文が消えることがある（実機の Gemini）。5秒置いてから返す。
            if ((Get-AppWindows (Get-AppIds)).Count -gt 0) { Start-Sleep -Seconds 5; break }
        }
        throw 'BUSY: アプリを起動しました。画面の準備を待っています（まだ送っていません）。'
    }
    $ids = Get-AppIds
    $windows = Get-AppWindows $ids
    if ($ids.Count -eq 0 -or $windows.Count -eq 0) {
        # 止まっている、またはトレイだけにある（窓を閉じた）アプリ。送る前で launch のときだけ起動・表示する。
        if (Test-CanLaunch) { Start-StoppedApp }
        # 起動済みの送信：窓がまだ出ていなくても起動し直さず待つ（待機の上限は中継側。超えたら送らずに止まる）。
        if (Test-LaunchWait) { throw 'BUSY: 起動したアプリの窓の表示を待っています（まだ送っていません）。' }
        if ($ids.Count -eq 0) { throw 'アプリが起動していません。' }
        throw 'アプリの窓が見つかりません。'
    }

    function Find-All($root, $type) {
        $cond = New-Object System.Windows.Automation.PropertyCondition($AE::ControlTypeProperty, $type)
        return @($root.FindAll($desc, $cond))
    }
    function Get-Pattern($element, $pattern) {
        $value = $null
        if ($element.TryGetCurrentPattern($pattern, [ref]$value)) { return $value }
        return $null
    }
    function Get-Docs($window) {
        return @(Find-All $window $CT::Document | Where-Object { $_.Current.AutomationId -eq 'RootWebArea' })
    }
    function Get-Inputs($root) {
        return @(Find-All $root $CT::Edit | Where-Object { $_.Current.IsKeyboardFocusable -and (Get-Pattern $_ ([System.Windows.Automation.ValuePattern]::Pattern)) })
    }
    # 会話（RootWebArea）ごとに、それを表示している窓を覚える。
    # 画面の読み上げ用の木が育っていないと要素が少ない。2回目の問い合わせで育つことが多い。
    # Recheck in the background before borrowing a window, including at 4s.
    $found = @()
    foreach ($delay in 0,250,750,1000,2000) {
        if ($delay) { Start-Sleep -Milliseconds $delay }
        foreach ($w in $windows) { foreach ($d in (Get-Docs $w)) { $found += , @($d, $w) } }
        if ($found.Count -gt 0) { break }
    }
    if ($found.Count -eq 0 -and ($req.action -eq 'send' -or $req.switch)) {
        # アプリを起動してから一度も前面にしていない窓は、読み上げ用の木が作られない（Electron の作り）。
        # 利用者が触っていないときだけ窓を借りて木を作らせ、すぐ戻す。
        Enter-Foreground ([IntPtr]$windows[0].Current.NativeWindowHandle)
        try {
            foreach ($delay in 0,250,750,1000,1000,1000,1000) {
                if ($delay) { Start-Sleep -Milliseconds $delay }
                foreach ($w in $windows) { foreach ($d in (Get-Docs $w)) { $found += , @($d, $w) } }
                if ($found.Count -gt 0) { break }
            }
        } finally { Exit-Foreground }
        # 起動した直後は、画面（会話）の読み込みが終わっていないことがある。送らずに待つ（待機の上限は中継側）。
        if ($found.Count -eq 0 -and (Test-LaunchWait)) { throw 'BUSY: アプリの画面の読み込みを待っています（まだ送っていません）。' }
    }
    $names = @($found | ForEach-Object { $_[0].Current.Name })
    if ($req.action -eq 'probe') {
        Out-Result @{ ok = $true; conversations = $names; inputs = @($found | ForEach-Object { @(Get-Inputs $_[0]).Count }) }
        exit 0
    }

    $title = [string]$req.title
    $locate = [string]$req.locate
    $wantMode = if ($req.app -eq 'claude') { if ($req.kind -eq 'chat') { 'Claude' } else { 'Code' } } else { if ($req.kind -eq 'chat') { 'ChatGPT' } else { 'Codex' } }
    function Test-Mode($w) {
        if ($req.app -eq 'gemini') {
            if ($req.action -eq 'read' -and $req.verify -and $req.locate -ceq $req.verify) { return 'ok' }
            $chats = @(Find-All $w $CT::Button | Where-Object { $_.Current.Name -ceq 'Chat' })
            if ($chats.Count -eq 1) {
                $toggle = Get-Pattern $chats[0] ([System.Windows.Automation.TogglePattern]::Pattern)
                if ($toggle -and $toggle.Current.ToggleState -eq 'On') { return 'ok' }
            }
            return 'wrong'
        }
        # 窓のモードが行き先の種類（chat / code）と合っているか。'ok' / 'wrong' / 'none'（切り替えのない窓：ポップアウトなど）。
        if ($req.app -eq 'claude') {
            $radios = @(Find-All $w $CT::RadioButton | Where-Object { @('Claude', 'Code') -ccontains $_.Current.Name })
            if ($radios.Count -eq 0) { return 'none' }
            foreach ($r in $radios) {
                $sel = Get-Pattern $r ([System.Windows.Automation.SelectionItemPattern]::Pattern)
                if ($sel -and $sel.Current.IsSelected) { if ($r.Current.Name -ceq $wantMode) { return 'ok' } else { return 'wrong' } }
            }
            return 'wrong'
        }
        $buttons = @(Find-All $w $CT::Button | Where-Object { $_.Current.Name -like 'モード切り替え、現在のモード: *' })
        if ($buttons.Count -eq 0) { return 'none' }
        if ($buttons[0].Current.Name -ceq "モード切り替え、現在のモード: $wantMode") { return 'ok' }
        return 'wrong'
    }
    function Test-Kind($pair) {
        # チャットの行き先は、モードが「チャット」の窓の会話だけ。コードの行き先は、モードが違う窓の会話を除く。
        $mode = Test-Mode $pair[1]
        if ($req.kind -eq 'chat') { return $mode -eq 'ok' }
        return $mode -ne 'wrong'
    }
    function Test-Locate($pair) {
        $tp = Get-Pattern $pair[0] ([System.Windows.Automation.TextPattern]::Pattern)
        return [bool]($tp -and $tp.DocumentRange.GetText(-1).Contains("relay-id: $locate"))
    }
    function Find-Located {
        # 中継が作った会話：前に送った文の relay-id が書かれている会話を探す（題名が付く前・付け直された後）。
        # 行き先の種類のモードの窓だけを見る（転送した文に relay-id が写っている、別の種類の会話を選ばない）。
        if (-not $locate) { return , @() }
        $m = @($found | Where-Object { (Test-Kind $_) -and (Test-Locate $_) })
        return , $m
    }
    function Find-Matched {
        if (-not $title) { return Find-Located }
        # 題名そのもの、または Claude アプリの付け方（チャットは「題名 - Claude」、Claude Code は「題名 - Claude Code」）。
        $suffix = if ($req.kind -eq 'chat') { ' - Claude' } else { ' - Claude Code' }
        $m = @($found | Where-Object { $n = $_[0].Current.Name; ($n -ceq $title -or $n -ceq "$title$suffix") -and (Test-Kind $_) })
        # 中継が作った会話は、題名が同じ別の会話（前の実行で作ったものなど）と取り違えないよう、relay-id も確かめる。
        if ($locate) { $m = @($m | Where-Object { Test-Locate $_ }) }
        if ($m.Count -eq 0) { $m = Find-Located }
        # 同じ会話を本体の窓と別の窓（ポップアウト）の両方に出しているときは、題名がそのままの別の窓を使う。
        if ($m.Count -gt 1) { $m = @($m | Where-Object { $_[0].Current.Name -ceq $title }) }
        return , $m
    }
    function Find-Found {
        $f = @()
        foreach ($w in $windows) { foreach ($d in (Get-Docs $w)) { $f += , @($d, $w) } }
        return , $f
    }
    function Invoke-Element($e) {
        $invoke = Get-Pattern $e ([System.Windows.Automation.InvokePattern]::Pattern)
        if ($invoke) { $invoke.Invoke(); return $true }
        $select = Get-Pattern $e ([System.Windows.Automation.SelectionItemPattern]::Pattern)
        if ($select) { $select.Select(); return $true }
        $expand = Get-Pattern $e ([System.Windows.Automation.ExpandCollapsePattern]::Pattern)
        if ($expand) { $expand.Expand(); return $true }
        return $false
    }
    function Set-Mode {
        if ($req.app -eq 'gemini') { return }
        # アプリのモードを、行き先の種類（chat / code）に合わせる。サイドバーの中身と「新しいチャット」の行き先が変わる。
        # Claude アプリ：「Claude」「Code」の切り替え。ChatGPT アプリ：「モード切り替え」メニューの「ChatGPT」「Codex」。
        foreach ($w in $windows) {
            if ($req.app -eq 'claude') {
                $want = if ($req.kind -eq 'chat') { 'Claude' } else { 'Code' }
                foreach ($r in @(Find-All $w $CT::RadioButton | Where-Object { $_.Current.Name -ceq $want })) {
                    $sel = Get-Pattern $r ([System.Windows.Automation.SelectionItemPattern]::Pattern)
                    if ($sel -and -not $sel.Current.IsSelected) { $sel.Select(); Start-Sleep -Seconds 2 }
                }
            } else {
                $want = if ($req.kind -eq 'chat') { 'ChatGPT' } else { 'Codex' }
                foreach ($b in @(Find-All $w $CT::Button | Where-Object { $_.Current.Name -like 'モード切り替え、現在のモード: *' })) {
                    if ($b.Current.Name -ceq "モード切り替え、現在のモード: $want") { continue }
                    $ec = Get-Pattern $b ([System.Windows.Automation.ExpandCollapsePattern]::Pattern)
                    if (-not $ec) { continue }
                    # 後ろにある窓では、このメニューが開かない。開かなければ、利用者が触っていないときだけ窓を借りる。
                    try { $ec.Expand() } catch { }
                    Start-Sleep -Milliseconds 800
                    $item = @(Find-All $w $CT::MenuItem | Where-Object { $_.Current.Name -ceq $want -or $_.Current.Name.StartsWith("$want ") })
                    if ($item.Count -eq 0) {
                        Enter-Foreground ([IntPtr]$w.Current.NativeWindowHandle)
                        try {
                            $ec.Expand(); Start-Sleep -Milliseconds 800
                            $item = @(Find-All $w $CT::MenuItem | Where-Object { $_.Current.Name -ceq $want -or $_.Current.Name.StartsWith("$want ") })
                            if ($item.Count -eq 1) { Invoke-Element $item[0] | Out-Null; Start-Sleep -Seconds 2 } else { try { $ec.Collapse() } catch { } }
                        } finally { Exit-Foreground }
                    } elseif ($item.Count -eq 1) { Invoke-Element $item[0] | Out-Null; Start-Sleep -Seconds 2 } else { try { $ec.Collapse() } catch { } }
                }
            }
        }
        # 切り替わったことを確かめる。切り替えのある窓が1つもない、または違うモードのままなら止まる。
        $modes = @($windows | ForEach-Object { Test-Mode $_ })
        # 自動起動の対象で、切り替えがまだ1つも見えない（起動直後の読み込み中）なら、送らずに待つ。
        if ((Test-LaunchWait) -and -not ($modes -contains 'ok') -and -not ($modes -contains 'wrong')) {
            throw 'BUSY: アプリのモード切り替えの表示を待っています（まだ送っていません）。'
        }
        if (-not ($modes -contains 'ok') -or ($modes -contains 'wrong')) { throw "アプリを「$wantMode」のモードに切り替えられません。送っていません。" }
    }
    function Find-Entries {
        # サイドバーで題名が同じ項目。項目名は「題名」か「題名 実行中」のように後ろに状態が付く。操作ボタンは除く。
        # 1つの項目が「行（ListItem）」と「その中のボタン」の両方で見えるアプリがあるので、押せる要素（ボタン・リンク）を優先する。
        # 窓の左右の外にある要素（隠れた別の一覧）は数えない。
        $list = @(); $rows = @()
        foreach ($w in $windows) {
            $wr = $w.Current.BoundingRectangle
            foreach ($e in @($w.FindAll($desc, [System.Windows.Automation.Condition]::TrueCondition))) {
                $t = $e.Current.ControlType
                if ($t -ne $CT::Hyperlink -and $t -ne $CT::ListItem -and $t -ne $CT::TreeItem -and $t -ne $CT::Button -and $t -ne $CT::TabItem) { continue }
                $n = [string]$e.Current.Name
                if (-not ($n -ceq $title -or $n.StartsWith("$title "))) { continue }
                if ($n -match 'その他のオプション|名前を変更|新しいセッション|ネストされた|フォーク|アクション|新しいチャット|新しいローカルチャット|ピン留め') { continue }
                $r = $e.Current.BoundingRectangle
                if (-not $r.IsEmpty -and ($r.Left -lt $wr.Left - 1 -or $r.Left -ge $wr.Right)) { continue }
                if ($t -eq $CT::ListItem -or $t -eq $CT::TreeItem) { $rows += , @($e, $w) } else { $list += , @($e, $w) }
            }
        }
        if ($list.Count -eq 0) { $list = $rows }
        # 題名がそのままの項目があれば、それだけを使う（「題名 実行中」のような状態つきは、そのままの項目がないとき）。
        $exact = @($list | Where-Object { [string]$_[0].Current.Name -ceq $title })
        if ($exact.Count -gt 0) { $list = $exact }
        # 同じ会話が、サイドバーの2か所（プロジェクトの一覧と最近の一覧など）に出ることがある。
        # 複数あるときは、画面に見えている項目だけに絞る（それでも1つに決まらなければ、呼び出し側で止まる）。
        # 画面に見えていることは、同じ会話の証明にならない（同じ題名の別の会話かもしれない）。
        # そこで、前にこの会話へ送った relay-id（verify）があるときだけ、見えている項目に絞り、開いた後にその relay-id が
        # 会話にあることを確かめる（なければ送らずに止まる）。verify がなければ、複数のままにして止まる。
        if ($list.Count -gt 1 -and $req.verify) {
            $visible = @($list | Where-Object { -not $_[0].Current.IsOffscreen })
            if ($visible.Count -eq 1) { $list = $visible; $script:mustVerify = $true }
        }
        return , $list
    }
    function Wait-Matched {
        foreach ($attempt in 1..10) {
            Start-Sleep -Seconds 1
            $script:found = Find-Found
            $script:names = @($script:found | ForEach-Object { $_[0].Current.Name })
            $script:matched = Find-Matched
            if ($script:matched.Count -eq 1) { return }
        }
    }
    $script:mustVerify = $false
    $matched = Find-Matched
    Write-Trace "matched=$($matched.Count) title=[$title] create=$($req.create) locate=[$locate]"
    if ($req.action -eq 'send' -and $req.create -and -not $title) {
        # 新しい会話を作って送る（計画・相談用のチャット）。題名はアプリが返答の後に付けるので、送った文の relay-id で見分ける。
        $main = $null
        Set-Mode
        # 新しいチャットのボタンの名前：ChatGPT アプリは「新しいチャット」、Claude アプリ（チャットのモード）は「新規作成」。
        # 名前の候補を順に探し、最初に見つかった名前のボタンを使う。
        $labels = if ($req.app -eq 'claude') { @('新規チャット', '新しいチャット', '新規作成', 'New chat') } else { @('新しいチャット', 'New chat') }
        if ($req.app -eq 'gemini') { $labels = @('チャットを新規作成') }
        function Find-NewChatButtons {
            $list = @()
            foreach ($label in $labels) {
                foreach ($w in $windows) {
                    foreach ($e in @($w.FindAll($desc, [System.Windows.Automation.Condition]::TrueCondition))) {
                        $t = $e.Current.ControlType
                        if (($t -eq $CT::Button -or $t -eq $CT::Hyperlink) -and [string]$e.Current.Name -ceq $label) { $list += , @($e, $w) }
                    }
                }
                if ($list.Count -gt 0) { break }
            }
            return , $list
        }
        $buttons = Find-NewChatButtons
        if ($buttons.Count -lt 1 -and $req.app -eq 'gemini') {
            # Gemini はサイドバーが閉じていると「チャットを新規作成」が見えない（起動直後は前の会話を表示していることもある）。
            # 新規チャットがまだ表示されておらず、サイドバーが閉じている（「サイドバーを閉じる」がない）ときだけ、
            # 入力欄のある画面の「メインメニュー」を1回押してサイドバーを開く（開いたものを閉じない）。送る操作ではない。
            $all = Find-Found
            $freshNow = @($all | Where-Object { $_[0].Current.Name -ceq 'Google Gemini' -and @(Get-Inputs $_[0]).Count -eq 1 })
            $closers = @($windows | ForEach-Object { Find-All $_ $CT::Button } | Where-Object { $_.Current.Name -ceq 'サイドバーを閉じる' })
            if ($freshNow.Count -eq 0 -and $closers.Count -eq 0) {
                $menus = @($all | Where-Object { @(Get-Inputs $_[0]).Count -eq 1 } | ForEach-Object { Find-All $_[0] $CT::Button } |
                    Where-Object { $_.Current.Name -ceq 'メインメニュー' })
                if ($menus.Count -eq 1 -and (Invoke-Element $menus[0])) {
                    foreach ($i in 1..10) {
                        Start-Sleep -Milliseconds 500
                        $buttons = Find-NewChatButtons
                        if ($buttons.Count -gt 0) { break }
                    }
                }
            }
        }
        # Gemini は起動直後などサイドバーが閉じているとボタンが見えない。すでに新規チャット（Google Gemini、入力欄1つ）が
        # 1つだけ表示されていれば、押さずにそれを使う（押す場合と同じく、送る前に URL が新規チャットであることを確かめる）。
        $freshGemini = @()
        if ($buttons.Count -lt 1 -and $req.app -eq 'gemini') {
            $all = Find-Found  # 配列を1つの値として返すので、変数に受けてから1件ずつ絞る
            $freshGemini = @($all | Where-Object { $_[0].Current.Name -ceq 'Google Gemini' -and @(Get-Inputs $_[0]).Count -eq 1 })
        }
        if ($buttons.Count -lt 1 -and $freshGemini.Count -ne 1) {
            # 自動起動の対象では、起動直後の読み込み中かもしれない。まだ何も押していないので待ってやり直す。
            if (Test-LaunchWait) { throw 'BUSY: 「新しいチャット」のボタンの表示を待っています（まだ送っていません）。' }
            throw '「新しいチャット」のボタンが見つかりません。会話名を指定して再開してください。'
        }
        if ($buttons.Count -lt 1) {
            $main = $freshGemini[0][1]
            $before = @('Google Gemini')
        } else {
            $main = $buttons[0][1]
            if ($req.app -eq 'gemini' -and $buttons.Count -ne 1) { throw 'Gemini の新規チャットを1つに絞れません。' }
            $all = Find-Found  # 配列を1つの値として返すので、変数に受けてから1件ずつ絞る
            $before = @($all | Where-Object { $_[1] -eq $main } | ForEach-Object { $_[0].Current.Name })
            if ($req.app -ne 'gemini' -or $before -cnotcontains 'Google Gemini') {
                if (-not (Invoke-Element $buttons[0][0])) { throw '「新しいチャット」を押せません。' }
            }
        }
        # 新しい会話は、題名がまだない（アプリの決まった名前）。題名の付いた会話（利用者の会話）には送らない。
        $generic = @('ChatGPT', 'Claude', '新しいチャット', '新規チャット', '新規セッション', 'New chat', '新しいチャット - Claude', '新規チャット - Claude', '新規セッション - Claude', 'New chat - Claude')
        if ($req.app -eq 'gemini') { $generic = @('Google Gemini') }
        foreach ($attempt in 1..10) {
            Start-Sleep -Seconds 1
            $found = Find-Found
            $names = @($found | ForEach-Object { $_[0].Current.Name })
            # 窓には入力欄のない別の画面（名前のない RootWebArea）が並ぶことがあるので、入力欄が1つある画面だけを数える。
            $matched = @($found | Where-Object { $_[1] -eq $main -and @(Get-Inputs $_[0]).Count -eq 1 -and ($generic -ccontains $_[0].Current.Name) })
            # 押す前から同じ名前の画面だけだったなら、まだ切り替わっていないかもしれない。もう少し待つ。
            if ($req.app -ne 'gemini' -and $matched.Count -eq 1 -and $attempt -lt 3 -and ($before -ccontains $matched[0][0].Current.Name)) { $matched = @(); continue }
            if ($matched.Count -eq 1 -and -not ([string]((Get-Pattern $matched[0][0] ([System.Windows.Automation.TextPattern]::Pattern)).DocumentRange.GetText(-1))).Contains('relay-id:')) { break }
            $matched = @()
        }
        if ($matched.Count -ne 1) { throw "新しいチャットを開けませんでした（表示中：$($names -join ' / ')）。" }
    } elseif ($matched.Count -eq 0 -and $req.switch -and $title) {
        # 決めた会話が表示されていない：サイドバーで同じ題名の項目を1つだけ見つけたときに限って切り替える。
        # 見つからなければ、アプリのモードを合わせ、折りたたまれた入れ子の会話（中継が作ったセッションなど）を開いて探し直す。
        # 先にモードを合わせる（チャットとコードで同じ題名があっても、行き先の種類の側だけを探す）。
        # 会話を開き直す操作（モードの切り替え・サイドバーの Invoke）は、アプリが窓を前面に出すことがあるので、
        # 読むとき（返答待ち）も、利用者が触っていないときに限って行う。
        Wait-Idle
        if ($script:userWindow -eq [IntPtr]::Zero) { $script:userWindow = [AiOrg.Win]::GetForegroundWindow() }
        Set-Mode
        $entries = Find-Entries
        if ($entries.Count -eq 0) {
            foreach ($w in $windows) {
                foreach ($b in @(Find-All $w $CT::Button | Where-Object { $_.Current.Name -match 'ネストされたセッションを表示' })) {
                    Invoke-Element $b | Out-Null; Start-Sleep -Milliseconds 500
                }
            }
            $entries = Find-Entries
        }
        $front = $false
        if ($entries.Count -eq 0) {
            # 後ろにある窓では、サイドバーの項目が読めないことがある。利用者が触っていないときだけ窓を借りて探し直す。
            Enter-Foreground ([IntPtr]$windows[0].Current.NativeWindowHandle); $front = $true
        }
        try {
            if ($front) { $entries = Find-Entries }
            if ($entries.Count -ne 1) {
                throw "決めた会話「$title」が表示されておらず、サイドバーでも1つに決まりません（$($entries.Count) 件。表示中：$($names -join ' / ')）。"
            }
            if (-not (Invoke-Element $entries[0][0])) { throw "サイドバーの「$title」を押せません。" }
            Wait-Matched
            if ($script:mustVerify -and $script:matched.Count -eq 1) {
                $tp = Get-Pattern $script:matched[0][0] ([System.Windows.Automation.TextPattern]::Pattern)
                if (-not ($tp -and $tp.DocumentRange.GetText(-1).Contains("relay-id: $($req.verify)"))) {
                    throw "サイドバーに「$title」が複数あり、開いた会話が前に送った会話だと確かめられません。送っていません。"
                }
            }
        } finally { if ($front) { Exit-Foreground } }
    }
    # すでに表示されている会話も、サイドバーで題名が1つに決まらないとき（複数、または読めない）は、
    # 前にこの会話へ送った relay-id（verify）があることを確かめる（同じ題名の別の会話に送らない）。
    if ($req.action -eq 'send' -and $title -and $req.verify -and -not $script:mustVerify -and $matched.Count -eq 1) {
        $sameTitle = Find-Entries
        if ($sameTitle.Count -ne 1) {
            $tp = Get-Pattern $matched[0][0] ([System.Windows.Automation.TextPattern]::Pattern)
            if (-not ($tp -and $tp.DocumentRange.GetText(-1).Contains("relay-id: $($req.verify)"))) {
                throw "「$title」という題名の会話が1つに決まらず、表示中の会話が前に送った会話だと確かめられません。送っていません。"
            }
        }
    }
    if ($matched.Count -ne 1) {
        throw "決めた会話「$title」が表示されていません（表示中：$($names -join ' / ')）。その会話を開いてから再開してください。"
    }
    $doc = $matched[0][0]
    function Confirm-Gemini {
        if ($req.app -ne 'gemini') { return }
        $location = (Get-Pattern $doc ([System.Windows.Automation.ValuePattern]::Pattern)).Current.Value
        if ($location -cnotmatch '^https://gemini\.google\.com/(u/\d+/)?app(/[a-zA-Z0-9_-]+)?(\?.*)?$' -or
            ($req.action -eq 'send' -and (!$req.create -or $location -cnotmatch '/app(\?.*)?$'))) { throw 'Gemini の送信先を確認できません。' }
    }
    Confirm-Gemini
    $docName = $doc.Current.Name
    $window = $matched[0][1]
    $hwnd = [IntPtr]$window.Current.NativeWindowHandle
    if ([AiOrg.Win]::IsIconic($hwnd)) { Show-WithoutActivation $hwnd }
    $textPattern = Get-Pattern $doc ([System.Windows.Automation.TextPattern]::Pattern)
    if ($null -eq $textPattern) { throw '会話の文字を読めません（TextPattern がありません）。' }
    function Find-Input {
        $list = @(Get-Inputs $doc)
        # 入力欄が会話の外にある作りでも、その窓に会話が1つだけなら、窓の入力欄を使う（分割表示では使わない）。
        $singleNow = @($found | Where-Object { $_[1] -eq $window }).Count -eq 1
        if ($list.Count -eq 0 -and $singleNow) { $list = @(Get-Inputs $window) }
        return , $list
    }
    function Wait-StableInput {
        # ページ再表示直後の入力欄・下書き復元を待つ。書き込み前だけ取り直す（再送はしない）。
        $previous = $null; $previousText = $null; $stable = 0
        for ($attempt = 0; $attempt -lt 120; $attempt++) {
            $candidates = Find-Input
            if ($candidates.Count -eq 1) {
                $candidate = $candidates[0]
                $value = Get-Pattern $candidate ([System.Windows.Automation.ValuePattern]::Pattern)
                if ($value) {
                    $text = ([string]$value.Current.Value).Trim()
                    if (Test-Draft $text $candidate) {
                        throw 'RETRY_INPUT: 入力欄に書きかけの文があります。上書きせず待っています。'
                    }
                    if ($null -ne $previous -and [System.Windows.Automation.Automation]::Compare($previous, $candidate) -and $text -ceq $previousText) {
                        $stable++
                    } else { $stable = 0 }
                    if ($stable -ge 1) { return , @($candidate, $value) }
                    $previous = $candidate; $previousText = $text
                } else { $previous = $null; $stable = 0 }
            } else { $previous = $null; $stable = 0 }
            Start-Sleep -Milliseconds 100
        }
        throw 'RETRY_INPUT: 入力欄がまだ安定しません。書き込まず待っています。'
    }
    function Move-ToLatestReply($document) {
        $buttons = @((Find-All $document $CT::Button) | Where-Object { $_.Current.Name -ceq '一番下までスクロール' })
        if ($buttons.Count -ne 1) { return }
        # 前面を借りた後も操作が続いていないことを確かめる。送信や入力は行わない。
        if ([AiOrg.Win]::IdleMilliseconds() -lt 2000) { return }
        $invoke = Get-Pattern $buttons[0] ([System.Windows.Automation.InvokePattern]::Pattern)
        if ($invoke) { $invoke.Invoke() }
    }
    function Read-ReplyText([bool]$foreground) {
        if ($foreground -and $req.kind -eq 'chat' -and [AiOrg.Win]::IdleMilliseconds() -ge 2000) {
            try {
                Enter-Foreground $hwnd -Immediate
                $script:found = Find-Found
                $current = Find-Matched
                if ($current.Count -ne 1 -or -not [System.Windows.Automation.Automation]::Compare($current[0][0], $doc)) {
                    throw '画面更新中に会話が変わりました。決めた会話を表示して再開してください。'
                }
                $fresh = Get-Pattern $current[0][0] ([System.Windows.Automation.TextPattern]::Pattern)
                if (-not $fresh) { throw '更新後の会話の文字を読めません。' }
                # 調査専用ChatGPTの仮想化対策。今回の依頼が読めない場合だけ最新へ移る。
                $visibleText = $fresh.DocumentRange.GetText(-1)
                if ($req.completion_check -and $req.app -eq 'codex' -and $req.verify -and
                    -not $visibleText.Contains("relay-id: $($req.verify)") -and
                    -not $visibleText.Contains("RESEARCH_BEGIN $($req.verify)")) {
                    Move-ToLatestReply $current[0][0]
                    $fresh = Get-Pattern $current[0][0] ([System.Windows.Automation.TextPattern]::Pattern)
                    if (-not $fresh) { throw '最新位置の会話の文字を読めません。' }
                }
                # 前面にある間に読む。失敗時も必ず元の窓に戻す。
                return $fresh.DocumentRange.GetText(-1)
            } finally { Exit-Foreground }
        }
        return $textPattern.DocumentRange.GetText(-1)
    }
    $inputs = Find-Input
    if ($inputs.Count -eq 0) {
        Show-WithoutActivation $hwnd
        $inputs = Find-Input
    }
    function Test-Draft($text, $candidate) {
        if ($req.app -eq 'gemini') { return [bool]($text -and $text -cne 'Gemini に相談') }
        return [bool]($text -and $text -cne $candidate.Current.Name.Trim())
    }
    if ($req.action -eq 'send') {
        $ready = Wait-StableInput
        $box = $ready[0]; $boxValue = $ready[1]
    } else {
        if ($inputs.Count -ne 1) { throw "入力欄が1つに決まりません（$($inputs.Count) 個）。" }
        $box = $inputs[0]
        $boxValue = Get-Pattern $box ([System.Windows.Automation.ValuePattern]::Pattern)
    }

    if ($req.action -eq 'read' -and $req.refresh) { Show-WithoutActivation $hwnd }
    if ($req.action -eq 'send' -and $req.pending_only) {
        # 手動送信された可能性がある依頼は再送せず、空欄と会話への反映を待つ。
        $pendingDraft = ([string]$boxValue.Current.Value).Trim()
        if ($pendingDraft -and $pendingDraft -cne $box.Current.Name.Trim()) {
            throw 'PENDING_INPUT: 入力欄の文は上書きせず待っています。'
        }
        if (-not $textPattern.DocumentRange.GetText(-1).Contains("relay-id: $($req.nonce)")) {
            throw 'PENDING_INPUT: 手動送信・編集の可能性があります。再送せず会話への反映を待っています。'
        }
        Restore-UserWindow
        Out-Result @{ ok = $true; conversation = $doc.Current.Name; restore_failed = $script:restoreFailed }
        exit 0
    }
    function Read-CompletedChatGPTReply($document, $pattern, [string]$verify) {
        if (-not $verify) { return $null }
        $start = [System.Windows.Automation.Text.TextPatternRangeEndpoint]::Start
        $end = [System.Windows.Automation.Text.TextPatternRangeEndpoint]::End
        $footer = $null; $reply = $null
        foreach ($element in @(Find-All $document $CT::Button)) {
            # 実測した返答の操作欄。コードやユーザー文のコピー操作は名前が異なる。
            if ($element.Current.Name -cne 'コピーする') { continue }
            $range = $pattern.RangeFromChild($element)
            $before = $pattern.DocumentRange.Clone()
            $before.MoveEndpointByRange($end, $range, $start)
            $text = $before.GetText(-1)
            # 仮想化で依頼の先頭が読めない場合も、末尾IDとユーザー操作欄を照合。
            $ids = [regex]::Matches($text, '(?m)^relay-id: ' + [regex]::Escape($verify) + '\r?$')
            if ($ids.Count -lt 1 -or $ids.Count -gt 2) { continue }
            $last = $ids[$ids.Count - 1]
            $tail = $text.Substring($last.Index + $last.Length)
            # 任意の前置きは捨てない。依頼末尾〜assistant見出しの実測したUIだけ許可。
            $userFooter = '^\s*(?:展開\s*)?\uFFFC?\s*\d{1,2}:\d{2}\s*メッセージをコピーする\s*メッセージを編集\s*(?:作業時間: [0-9hms 分秒.]+\s*)?\uFFFC?\s*ChatGPT の発言:\s*(?<body>[\s\S]*)$'
            $match = [regex]::Match($tail, $userFooter)
            if (-not $match.Success) { continue }
            $body = $match.Groups['body'].Value.Trim()
            if (($body -split "`r?`n")[0].Trim() -cne "RESEARCH_BEGIN $verify") { continue }
            # 終了印で切らず、実際の操作欄直前まで全て残す。後段の厳格な印照合を通す。
            if ($null -eq $footer -or $range.CompareEndpoints($start, $footer, $start) -lt 0) {
                $footer = $range; $reply = $body
            }
        }
        return $reply
    }
    function Read-ClaudeChatReply($document, $pattern, [string]$verify) {
        if (-not $verify) { return $null }
        $begin = "RESEARCH_BEGIN $verify"
        $reply = $null; $count = 0
        foreach ($article in @(Find-All $document $CT::Group)) {
            $children = @($article.FindAll([System.Windows.Automation.TreeScope]::Children, [System.Windows.Automation.Condition]::TrueCondition))
            # 実測したassistant記事だけ。利用者の引用や思考領域は本文にしない。
            if (@($children | Where-Object { $_.Current.Name -ceq "Claude の応答：$begin" }).Count -ne 1) { continue }
            if (@($children | Where-Object { $_.Current.ControlType -eq $CT::ToolBar -and $_.Current.Name -ceq 'メッセージアクション' }).Count -ne 1) { continue }
            foreach ($body in @($children | Where-Object { $_.Current.ControlType -eq $CT::Group })) {
                $parts = @($body.FindAll([System.Windows.Automation.TreeScope]::Children, [System.Windows.Automation.Condition]::TrueCondition))
                if ($parts.Count -lt 1 -or $parts[0].Current.ControlType -ne $CT::Text -or $parts[0].Current.Name -cne $begin) { continue }
                $text = $pattern.RangeFromChild($body).GetText(-1).Trim()
                if (($text -split "`r?`n")[0].Trim() -cne $begin) { continue }
                # 終了印による切り捨てはしない。全本文を後段の厳密な照合へ渡す。
                $reply = $text; $count++
            }
        }
        if ($count -eq 1) { return $reply }
        return $null
    }
    # 通常の中継（調査でない時）に使う。返答の操作欄の直前までを返す。
    # 境界が決まらなければ $null。まだ書いている途中と分かれば $false。
    # 終了印では切らない。印の後に本文が続いていれば、それも残して後段の照合で止める。
    function Read-UntilReplyControls($document, $pattern, [string]$app, [string]$verify) {
        if (-not $verify) { return $null }
        $start = [System.Windows.Automation.Text.TextPatternRangeEndpoint]::Start
        $end = [System.Windows.Automation.Text.TextPatternRangeEndpoint]::End
        $controls = @()
        if ($app -eq 'codex') {
            # コードやユーザー文のコピー操作は名前が異なる。
            $controls = @(Find-All $document $CT::Button | Where-Object { $_.Current.Name -ceq 'コピーする' })
        } elseif ($app -eq 'claude') {
            # 最後の返答だけを使うので、後ろから探す（長い会話の記事を全部は調べない）。
            $articles = @(Find-All $document $CT::Group)
            for ($i = $articles.Count - 1; $i -ge 0; $i--) {
                $children = @($articles[$i].FindAll([System.Windows.Automation.TreeScope]::Children, [System.Windows.Automation.Condition]::TrueCondition))
                # 利用者の文にも同じ名前の操作欄があり得るので、返答の記事だけを見る。
                if (@($children | Where-Object { ([string]$_.Current.Name).StartsWith('Claude の応答：', [StringComparison]::Ordinal) }).Count -ne 1) { continue }
                $bars = @($children | Where-Object { $_.Current.ControlType -eq $CT::ToolBar -and $_.Current.Name -ceq 'メッセージアクション' })
                if ($bars.Count -eq 0) { return $false }
                if ($bars.Count -eq 1) { $controls = @($bars[0]) }
                break
            }
        }
        if ($controls.Count -eq 0) { return $null }
        $footer = $null
        foreach ($control in $controls) {
            $range = $pattern.RangeFromChild($control)
            if ($null -eq $footer -or $range.CompareEndpoints($start, $footer, $start) -gt 0) { $footer = $range }
        }
        $before = $pattern.DocumentRange.Clone()
        $before.MoveEndpointByRange($end, $footer, $start)
        $after = $pattern.DocumentRange.Clone()
        $after.MoveEndpointByRange($start, $footer, $start)
        # 操作欄より後ろに今回の依頼や別の返答があれば、この操作欄は今回の返答のものではない。
        if ($after.GetText(-1) -cmatch ('relay-id: |ChatGPT の発言:|メッセージを編集|RELAY: [A-Z_]+ ' + [regex]::Escape($verify))) { return $null }
        $text = $before.GetText(-1)
        if ($text -cnotmatch ('(?:relay-id:|RELAY: [A-Z_]+) ' + [regex]::Escape($verify) + '(?![0-9A-Za-z-])')) { return $null }
        return $text
    }
    if ($req.action -eq 'read') {
        $replyText = Read-ReplyText ([bool]$req.foreground)
        $bounded = $false; $writing = $false
        if (-not $req.completion_check -and $req.kind -eq 'chat') {
            try {
                $cut = Read-UntilReplyControls $doc $textPattern ([string]$req.app) ([string]$req.verify)
                if ($cut -is [string]) { $replyText = $cut; $bounded = $true } elseif ($cut -is [bool]) { $writing = $true }
            } catch { Write-Trace ("reply controls unavailable: " + $_.Exception.Message) }
        }
        # 調査モードは安定待ちだけで生成完了としない。肯定的な完了通知が必要。
        # 未知のUIや通知がない画面では false のままにし、最終稿を確定しない。
        $completeNames = @('Claude が応答を完了しました', 'ChatGPT が応答を完了しました', 'Claude has finished responding', 'ChatGPT has finished responding', 'Response complete')
        $responseComplete = $false
        $stopNames = @('停止', 'Stop', 'Stop generating', 'Stop streaming', '生成を停止', '応答を停止')
        if ($req.completion_check) {
            # 応答本文や過去ログに引用された完了文は通知ではない。
            # 読み上げ用の状態領域にある、肯定的な完了通知だけを受け取る。
            foreach ($status in @(Find-All $doc $CT::StatusBar)) {
                if (@((Find-All $status $CT::Text) | Where-Object { $completeNames -ccontains $_.Current.Name }).Count -gt 0) {
                    $responseComplete = $true
                    break
                }
            }
            if ($req.app -eq 'codex' -and $req.kind -eq 'chat') {
                # 現行ChatGPTは完了通知を出さない。今回の返答に結び付くUI境界を使う。
                $responseComplete = $false
                try {
                    $completedReply = Read-CompletedChatGPTReply $doc $textPattern ([string]$req.verify)
                    if ($null -ne $completedReply) { $replyText = $completedReply; $responseComplete = $true }
                } catch { Write-Trace ("ChatGPT reply boundary unavailable: " + $_.Exception.Message) }
            }
            if ($req.app -eq 'claude' -and $req.kind -eq 'chat') {
                try {
                    $scopedReply = Read-ClaudeChatReply $doc $textPattern ([string]$req.verify)
                    if ($null -ne $scopedReply) { $replyText = $scopedReply } else { $responseComplete = $false }
                } catch { $responseComplete = $false; Write-Trace ("Claude reply boundary unavailable: " + $_.Exception.Message) }
            }
            if ($req.app -eq 'gemini') {
                $stopNames += '回答を停止'
                $responseComplete = $false
                $answers = @(Find-All $doc $CT::Group | Where-Object { $_.Current.AutomationId -like 'model-response-message-content*' })
                $copies = @(Find-All $doc $CT::Button | Where-Object { $_.Current.Name -ceq '良い回答' })
                if ($answers.Count -eq 1 -and $copies.Count -eq 1 -and $req.verify) {
                    $body = $textPattern.RangeFromChild($answers[0]).GetText(-1).Trim([char[]]@(' ',10,13,0xfffc))
                    if ($body.StartsWith("RESEARCH_BEGIN $($req.verify)")) { $replyText = $body; $responseComplete = $true }
                }
            }
            if (@((Find-All $window $CT::Button) | Where-Object { $stopNames -ccontains $_.Current.Name }).Count -gt 0) { $responseComplete = $false }
        }
        Restore-UserWindow
        Out-Result @{ ok = $true; conversation = $doc.Current.Name; text = $replyText; draft = $boxValue.Current.Value; response_complete = $responseComplete; bounded = $bounded; writing = $writing; scoped = [bool]($responseComplete -and $req.app -in @('claude','gemini') -and $req.kind -eq 'chat' -and $req.verify -and $req.locate -ceq $req.verify); restore_failed = $script:restoreFailed }
        exit 0
    }
    if ($req.action -ne 'send') { throw "未対応の操作です：$($req.action)" }

    # 書きかけの文は消さない（空か、入力欄の案内文だけのときに送る）。
    $draft = ([string]$boxValue.Current.Value).Trim()
    if (Test-Draft $draft $box) { throw 'RETRY_INPUT: 入力欄に書きかけの文があります。上書きせず待っています。' }
    $nonce = [string]$req.nonce
    if (-not $nonce -or -not ([string]$req.text).Contains($nonce)) { throw '送る文に relay-id がありません。' }

    # 最も近い共通の親の中で送信ボタンを一意に決める。
    function Find-SendButton {
        $walker = [System.Windows.Automation.TreeWalker]::ControlViewWalker
        $parent = $walker.GetParent($box)
        while ($null -ne $parent) {
            $buttons = @(Find-All $parent $CT::Button | Where-Object {
                @('送信', 'Send', 'Send message', 'メッセージを送信', 'プロンプトを送信') -ccontains $_.Current.Name
            })
            if ($buttons.Count -gt 0) {
                if ($buttons.Count -ne 1 -or -not $buttons[0].Current.IsEnabled) {
                    throw '送信ボタンが1つに決まらないか、押せません。送っていません。'
                }
                $invoke = Get-Pattern $buttons[0] ([System.Windows.Automation.InvokePattern]::Pattern)
                if (-not $invoke) { throw '送信ボタンを Invoke できません。送っていません。' }
                return , @($buttons[0], $invoke)
            }
            if ([System.Windows.Automation.Automation]::Compare($parent, $doc) -or [System.Windows.Automation.Automation]::Compare($parent, $window)) { break }
            $parent = $walker.GetParent($parent)
        }
        throw '入力欄の近くに送信ボタンがありません。送っていません。'
    }
    function Confirm-Target {
        Confirm-Gemini
        if ($doc.Current.Name -cne $docName -or -not (Test-Kind @($doc, $window))) {
            throw '表示中の会話かモードが変わりました。送っていません（入力欄を確認してください）。'
        }
        # 新しい木で、古い画面が残っていないかも調べる。
        $script:found = Find-Found
        if ($title -or $locate) {
            $current = Find-Matched
        } else {
            $current = @($found | Where-Object { $_[1] -eq $window -and @(Get-Inputs $_[0]).Count -eq 1 })
        }
        if ($current.Count -ne 1 -or -not [System.Windows.Automation.Automation]::Compare($current[0][0], $doc)) {
            throw '送信先の会話が変わったか、1つに決まりません。送っていません。'
        }
        $currentInputs = Find-Input
        if ($currentInputs.Count -ne 1 -or -not [System.Windows.Automation.Automation]::Compare($currentInputs[0], $box)) {
            throw '入力欄が変わりました。送っていません。'
        }
    }
    # Opening a new chat may take seconds. Recheck idle and the entire target
    # after navigation. Never repeat an input or send that may have succeeded.
    if ($req.create -and $req.kind -eq 'chat' -and $req.completion_check) {
        Wait-Idle
        if (Test-Locked) { throw 'BUSY: 画面のロック解除を待っています。' }
        $script:sendInputTick = [AiOrg.Win]::LastInputTick()
    }
    Confirm-Target
    $draft = ([string]$boxValue.Current.Value).Trim()
    if (Test-Draft $draft $box) { throw 'RETRY_INPUT: 入力欄に書きかけの文があります。上書きせず待っています。' }
    # 一度だけ書き込む。空への変化は、手動送信の可能性があるため再試行しない。
    function Test-Written {
        $actual = ([string]$boxValue.Current.Value).Replace("`r`n", "`n").TrimEnd()
        $expected = ([string]$req.text).Replace("`r`n", "`n").TrimEnd()
        if ($req.completion_check -and $req.app -eq 'claude' -and $req.kind -eq 'chat') {
            # Claude通常ChatのValuePatternは空段落を落とす。非空行・空白・文字は全て照合。
            $actual = [regex]::Replace($actual, "`n{2,}", "`n")
            $expected = [regex]::Replace($expected, "`n{2,}", "`n")
        }
        return $actual -ceq $expected
    }
    # 利用者の入力（マウスの移動を含む）があっても、それだけでは止めない。入力欄がまだ「書き込んだ文そのもの」なら、
    # 入力はこの入力欄に影響していない（打鍵なら文が変わり、Enter や送信ボタンなら空になる）。
    # 書き込んだ文と違う・空になったときだけ、手動の送信や編集の可能性があるので、送信も再送もせずに止まる。
    function Confirm-NoUserInput {
        if ([AiOrg.Win]::LastInputTick() -eq $script:sendInputTick) { return }
        if (Test-Written) { return }
        throw '利用者の入力の後、入力欄の文が書き込んだ文と違います（手動の送信や編集の可能性）。中継からは送信・再送しません。入力欄と会話を確認してください。'
    }
    # 書き込む前に利用者が触ったなら、まだ何も書いていないので、待ってやり直す。
    if ([AiOrg.Win]::LastInputTick() -ne $script:sendInputTick) { throw 'BUSY: 利用者が PC を操作中なので、書き込みを待っています。' }
    $script:writeAttempted = $true
    $boxValue.SetValue([string]$req.text)
    $written = $false
    for ($i = 0; $i -le 75; $i++) {
        if ($i) { Start-Sleep -Milliseconds 200 }
        if (Test-Written) { $written = $true; break }
        if ([AiOrg.Win]::LastInputTick() -ne $script:sendInputTick -and -not ([string]$boxValue.Current.Value).Trim()) {
            throw '書き込みの途中で利用者の入力があり、入力欄が空です（手動の送信の可能性）。中継からは送信・再送しません。入力欄と会話を確認してください。'
        }
    }
    if (-not $written) {
        # Invoke前・利用者の操作なし・空欄である場合だけ、外側で3秒後にやり直せる。
        Confirm-Target
        $remaining = ([string]$boxValue.Current.Value).Trim()
        if ([AiOrg.Win]::LastInputTick() -eq $script:sendInputTick -and (-not $remaining -or $remaining -ceq $box.Current.Name.Trim())) {
            throw 'RETRY_INPUT: SetValue の結果が空欄のままです。まだ送信していないため書き込みをやり直します。'
        }
        throw 'SetValue の結果が送る文と一致しません。送っていません（入力欄を確認してください）。'
    }
    $send = Find-SendButton
    Confirm-Target
    $confirmedSend = Find-SendButton
    if (-not [System.Windows.Automation.Automation]::Compare($send[0], $confirmedSend[0])) { throw '送信ボタンが変わりました。送っていません。' }
    if (-not (Test-Written)) {
        throw '送信直前に入力欄の文が変わりました。送っていません。'
    }
    Confirm-NoUserInput
    # Invoke は1回だけ。タイムアウト・失敗でも再送しない。
    $script:invokeAttempted = $true
    $send[1].Invoke()
    $sent = $false
    # 後ろにある窓は、入力欄が空になったことの反映も遅れる。15秒まで待つ（再送はしない）。
    for ($i = 0; $i -le 50; $i++) {
        if ($i) { Start-Sleep -Milliseconds 300 }
        if (-not ([string]$boxValue.Current.Value).Contains($nonce)) { $sent = $true; break }
    }
    if (-not $sent) { throw '送信後も入力欄に文が残っています。再送せず、画面で送信結果を確認してください。' }
    Restore-UserWindow
    Out-Result @{ ok = $true; conversation = $doc.Current.Name; restore_failed = $script:restoreFailed }
} catch {
    try { Restore-UserWindow } catch { }
    $retryInput = $_.Exception.Message.StartsWith('RETRY_INPUT:')
    $pendingInput = $_.Exception.Message.StartsWith('PENDING_INPUT:') -or ($script:writeAttempted -and -not $script:invokeAttempted -and -not $retryInput)
    $errorMessage = $_.Exception.Message
    if ($pendingInput) {
        Write-Trace "Pending input: $errorMessage"
        $errorMessage = 'PENDING_INPUT: 入力の結果を確定できないため、再送せず会話への反映を待っています。'
    }
    Out-Result @{ ok = $false; error = $errorMessage; retry_input = $retryInput; input_pending = $pendingInput; restore_failed = $script:restoreFailed; launched = [bool]$script:launched }
}
