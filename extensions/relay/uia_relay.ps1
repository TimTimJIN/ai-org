# ai-org relay：Claude・Codex アプリの画面を UI Automation で読み書きする。
# 標準入力に JSON {"action": "probe|read|send", "app": "claude|codex", "title": "<会話名>", "text": "...", "nonce": "..."}
# 標準出力に JSON {"ok": true, ...} または {"ok": false, "error": "..."}
# 決めた会話が表示されていない・入力欄が1つに決まらない・書きかけの文がある・貼り付けを確かめられない、のどれでも送らずに止まる。
$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

function Out-Result($value) { [Console]::Out.Write(($value | ConvertTo-Json -Compress -Depth 4)) }

try {
    Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms
    Add-Type -Namespace AiOrg -Name Win -MemberDefinition @'
[DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
[DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
[DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int cmd);
[DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
[DllImport("user32.dll")] public static extern void keybd_event(byte vk, byte scan, uint flags, UIntPtr extra);
[DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, IntPtr pid);
[DllImport("kernel32.dll")] public static extern uint GetCurrentThreadId();
[DllImport("user32.dll")] public static extern bool AttachThreadInput(uint a, uint b, bool attach);
[DllImport("user32.dll")] public static extern bool BringWindowToTop(IntPtr h);
'@
    # Windows は、裏で動くプログラムが窓を前面に出すことを止める（直前に利用者の入力がないとき）。
    # 1) そのまま 2) ALT キーを一度押して離す（前面の切り替えの制限が外れる） 3) 前面の窓の入力に一時的に相乗りする、の順に試す。
    # 2) と 3) は、利用者が使っている窓にも ALT が届く・入力に相乗りするので、送るときだけ使う（$force）。
    function Set-Front([IntPtr]$h, [bool]$force = $false) {
        if ([AiOrg.Win]::GetForegroundWindow() -eq $h) { return $true }
        [AiOrg.Win]::SetForegroundWindow($h) | Out-Null
        Start-Sleep -Milliseconds 150
        if ([AiOrg.Win]::GetForegroundWindow() -eq $h) { return $true }
        if (-not $force) { return $false }
        [AiOrg.Win]::keybd_event(0x12, 0, 0, [UIntPtr]::Zero)
        [AiOrg.Win]::keybd_event(0x12, 0, 2, [UIntPtr]::Zero)
        [AiOrg.Win]::SetForegroundWindow($h) | Out-Null
        Start-Sleep -Milliseconds 150
        if ([AiOrg.Win]::GetForegroundWindow() -eq $h) { return $true }
        $fgThread = [AiOrg.Win]::GetWindowThreadProcessId([AiOrg.Win]::GetForegroundWindow(), [IntPtr]::Zero)
        $me = [AiOrg.Win]::GetCurrentThreadId()
        if ($fgThread -and $fgThread -ne $me) { [AiOrg.Win]::AttachThreadInput($me, $fgThread, $true) | Out-Null }
        try {
            [AiOrg.Win]::BringWindowToTop($h) | Out-Null
            [AiOrg.Win]::SetForegroundWindow($h) | Out-Null
        } finally {
            if ($fgThread -and $fgThread -ne $me) { [AiOrg.Win]::AttachThreadInput($me, $fgThread, $false) | Out-Null }
        }
        Start-Sleep -Milliseconds 200
        return ([AiOrg.Win]::GetForegroundWindow() -eq $h)
    }
    $req = [Console]::In.ReadToEnd() | ConvertFrom-Json
    $AE = [System.Windows.Automation.AutomationElement]
    $CT = [System.Windows.Automation.ControlType]
    $desc = [System.Windows.Automation.TreeScope]::Descendants

    # アプリの窓（Claude：Claude デスクトップ、Codex：OpenAI.Codex パッケージの ChatGPT.exe）
    if ($req.app -eq 'claude') { $procName = 'claude'; $pathMark = '\Claude_' }
    elseif ($req.app -eq 'codex') { $procName = 'ChatGPT'; $pathMark = '\OpenAI.Codex_' }
    else { throw "未対応のアプリです：$($req.app)" }
    $ids = @(Get-Process -Name $procName -ErrorAction SilentlyContinue | Where-Object {
        $_.Path -and $_.Path.Contains($pathMark) } | ForEach-Object { $_.Id })
    if ($ids.Count -eq 0) { throw 'アプリが起動していません。' }
    # 本体の窓と、別の窓に出した会話（ポップアウト）の両方を探す。
    $windows = @($AE::RootElement.FindAll([System.Windows.Automation.TreeScope]::Children,
        [System.Windows.Automation.Condition]::TrueCondition) | Where-Object { $ids -contains $_.Current.ProcessId })
    if ($windows.Count -eq 0) { throw 'アプリの窓が見つかりません。' }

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
    $found = @()
    foreach ($attempt in 1..2) {
        foreach ($w in $windows) { foreach ($d in (Get-Docs $w)) { $found += , @($d, $w) } }
        if ($found.Count -gt 0) { break }
        Start-Sleep -Seconds 2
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
                    $ec.Expand(); Start-Sleep -Milliseconds 800
                    $item = @(Find-All $w $CT::MenuItem | Where-Object { $_.Current.Name -ceq $want -or $_.Current.Name.StartsWith("$want ") })
                    if ($item.Count -eq 1) { Invoke-Element $item[0] | Out-Null; Start-Sleep -Seconds 2 } else { $ec.Collapse() }
                }
            }
        }
        # 切り替わったことを確かめる。切り替えのある窓が1つもない、または違うモードのままなら止まる。
        $modes = @($windows | ForEach-Object { Test-Mode $_ })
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
    $matched = Find-Matched
    if ($req.action -eq 'send' -and $req.create -and -not $title) {
        # 新しい会話を作って送る（計画・相談用のチャット）。題名はアプリが返答の後に付けるので、送った文の relay-id で見分ける。
        $main = $null
        foreach ($w in $windows) { Set-Front ([IntPtr]$w.Current.NativeWindowHandle) $true | Out-Null; break }
        Start-Sleep -Milliseconds 800
        Set-Mode
        # 新しいチャットのボタンの名前：ChatGPT アプリは「新しいチャット」、Claude アプリ（チャットのモード）は「新規作成」。
        # 名前の候補を順に探し、最初に見つかった名前のボタンを使う。
        $labels = if ($req.app -eq 'claude') { @('新規チャット', '新しいチャット', '新規作成', 'New chat') } else { @('新しいチャット', 'New chat') }
        $buttons = @()
        foreach ($label in $labels) {
            foreach ($w in $windows) {
                foreach ($e in @($w.FindAll($desc, [System.Windows.Automation.Condition]::TrueCondition))) {
                    $t = $e.Current.ControlType
                    if (($t -eq $CT::Button -or $t -eq $CT::Hyperlink) -and [string]$e.Current.Name -ceq $label) { $buttons += , @($e, $w) }
                }
            }
            if ($buttons.Count -gt 0) { break }
        }
        if ($buttons.Count -lt 1) { throw '「新しいチャット」のボタンが見つかりません。会話名を指定して再開してください。' }
        $main = $buttons[0][1]
        $before = @(Find-Found | Where-Object { $_[1] -eq $main } | ForEach-Object { $_[0].Current.Name })
        if (-not (Invoke-Element $buttons[0][0])) { throw '「新しいチャット」を押せません。' }
        # 新しい会話は、題名がまだない（アプリの決まった名前）。題名の付いた会話（利用者の会話）には送らない。
        $generic = @('ChatGPT', 'Claude', '新しいチャット', '新規チャット', '新規セッション', 'New chat', '新しいチャット - Claude', '新規チャット - Claude', '新規セッション - Claude', 'New chat - Claude')
        foreach ($attempt in 1..10) {
            Start-Sleep -Seconds 1
            $found = Find-Found
            $names = @($found | ForEach-Object { $_[0].Current.Name })
            # 窓には入力欄のない別の画面（名前のない RootWebArea）が並ぶことがあるので、入力欄が1つある画面だけを数える。
            $matched = @($found | Where-Object { $_[1] -eq $main -and @(Get-Inputs $_[0]).Count -eq 1 -and ($generic -ccontains $_[0].Current.Name) })
            # 押す前から同じ名前の画面だけだったなら、まだ切り替わっていないかもしれない。もう少し待つ。
            if ($matched.Count -eq 1 -and $attempt -lt 3 -and ($before -ccontains $matched[0][0].Current.Name)) { $matched = @(); continue }
            if ($matched.Count -eq 1 -and -not ([string]((Get-Pattern $matched[0][0] ([System.Windows.Automation.TextPattern]::Pattern)).DocumentRange.GetText(-1))).Contains('relay-id:')) { break }
            $matched = @()
        }
        if ($matched.Count -ne 1) { throw "新しいチャットを開けませんでした（表示中：$($names -join ' / ')）。" }
    } elseif ($matched.Count -eq 0 -and $req.switch -and $title) {
        # 決めた会話が表示されていない：サイドバーで同じ題名の項目を1つだけ見つけたときに限って切り替える。
        # 見つからなければ、アプリのモードを合わせ、折りたたまれた入れ子の会話（中継が作ったセッションなど）を開いて探し直す。
        foreach ($w in $windows) { Set-Front ([IntPtr]$w.Current.NativeWindowHandle) $true | Out-Null; break }
        Start-Sleep -Milliseconds 800
        # 先にモードを合わせる（チャットとコードで同じ題名があっても、行き先の種類の側だけを探す）。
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
        if ($entries.Count -ne 1) {
            throw "決めた会話「$title」が表示されておらず、サイドバーでも1つに決まりません（$($entries.Count) 件。表示中：$($names -join ' / ')）。"
        }
        if (-not (Invoke-Element $entries[0][0])) { throw "サイドバーの「$title」を押せません。" }
        Wait-Matched
    }
    if ($matched.Count -ne 1) {
        throw "決めた会話「$title」が表示されていません（表示中：$($names -join ' / ')）。その会話を開いてから再開してください。"
    }
    $doc = $matched[0][0]
    $docName = $doc.Current.Name
    $window = $matched[0][1]
    $hwnd = [IntPtr]$window.Current.NativeWindowHandle
    if ([AiOrg.Win]::IsIconic($hwnd)) { [AiOrg.Win]::ShowWindow($hwnd, 9) | Out-Null; Start-Sleep -Milliseconds 800 }
    $textPattern = Get-Pattern $doc ([System.Windows.Automation.TextPattern]::Pattern)
    if ($null -eq $textPattern) { throw '会話の文字を読めません（TextPattern がありません）。' }
    $single = @($found | Where-Object { $_[1] -eq $window }).Count -eq 1
    function Find-Input {
        $list = @(Get-Inputs $doc)
        # 入力欄が会話の外にある作りでも、その窓に会話が1つだけなら、窓の入力欄を使う（分割表示では使わない）。
        if ($list.Count -eq 0 -and $single) { $list = @(Get-Inputs $window) }
        return , $list
    }
    $inputs = Find-Input
    if ($inputs.Count -eq 0) {
        # 前面に出したことのない窓（フォーカスなしで開いたポップアウトなど）は、読み上げ用の木が作られていない。
        # 一度だけ前面に出して木を作らせ、元の窓に戻す。
        $before = [AiOrg.Win]::GetForegroundWindow()
        Set-Front $hwnd $true | Out-Null
        foreach ($attempt in 1..4) { Start-Sleep -Seconds 2; $inputs = Find-Input; if ($inputs.Count -gt 0) { break } }
        if ($before -ne [IntPtr]::Zero -and $before -ne $hwnd) { Set-Front $before | Out-Null }
    }
    if ($inputs.Count -ne 1) { throw "入力欄が1つに決まりません（$($inputs.Count) 個）。" }
    $box = $inputs[0]
    $boxValue = Get-Pattern $box ([System.Windows.Automation.ValuePattern]::Pattern)

    if ($req.action -eq 'read' -and $req.refresh) {
        # 他の窓に隠れた窓は、画面の読み上げ用の木が更新されない（返答が終わっても「実行中」のまま見える）。
        # 一瞬だけ前面に出して更新させ、元の窓に戻す。
        $before = [AiOrg.Win]::GetForegroundWindow()
        if ($before -ne $hwnd) {
            # 裏で動くプログラムの普通の切り替えは、Windows にほぼ必ず止められるので、強い手を使う（回数は中継側で倍々に減らす）。
            Set-Front $hwnd $true | Out-Null
            Start-Sleep -Seconds 2
            if ($before -ne [IntPtr]::Zero) { Set-Front $before $true | Out-Null }
        }
    }
    if ($req.action -eq 'read') {
        Out-Result @{ ok = $true; conversation = $doc.Current.Name; text = $textPattern.DocumentRange.GetText(-1); draft = $boxValue.Current.Value }
        exit 0
    }
    if ($req.action -ne 'send') { throw "未対応の操作です：$($req.action)" }

    # 書きかけの文は消さない（空か、入力欄の案内文だけのときに送る）。
    $draft = ([string]$boxValue.Current.Value).Trim()
    if ($draft -and $draft -ne $box.Current.Name.Trim()) { throw '入力欄に書きかけの文があります。消してから再開してください（中継は消しません）。' }
    $nonce = [string]$req.nonce
    if (-not $nonce -or -not ([string]$req.text).Contains($nonce)) { throw '送る文に relay-id がありません。' }

    $previous = [AiOrg.Win]::GetForegroundWindow()
    $saved = $null
    # クリップボードは、文字だけでなく画像・ファイル・書式などすべての形式を写して、送った後に戻す。
    try {
        $current = [System.Windows.Forms.Clipboard]::GetDataObject()
        if ($null -ne $current) {
            $saved = New-Object System.Windows.Forms.DataObject
            foreach ($format in $current.GetFormats($false)) {
                try { $value = $current.GetData($format, $false); if ($null -ne $value) { $saved.SetData($format, $false, $value) } } catch { }
            }
            if ($saved.GetFormats().Count -eq 0) { $saved = $null }
        }
    } catch { $saved = $null }
    try {
        if (-not (Set-Front $hwnd $true)) { throw 'アプリの窓を前面にできませんでした（Windows が切り替えを止めました）。' }
        Start-Sleep -Milliseconds 200
        $box.SetFocus()
        Start-Sleep -Milliseconds 200
        [System.Windows.Forms.Clipboard]::SetText([string]$req.text)
        [System.Windows.Forms.SendKeys]::SendWait('^v')
        # 長い文は、入力欄に反映されるまで時間がかかる（数千字で1秒を超える）。最大6秒待つ。
        $pasted = $false
        for ($i = 0; $i -lt 20; $i++) {
            Start-Sleep -Milliseconds 300
            if (([string]$boxValue.Current.Value).Contains($nonce)) { $pasted = $true; break }
        }
        if (-not $pasted) { throw '貼り付けた文を入力欄で確かめられません。送っていません（入力欄に文が残っていれば消してください）。' }
        if ([AiOrg.Win]::GetForegroundWindow() -ne $hwnd) { throw '貼り付けの間に別の窓が前面になりました。送っていません（入力欄の文を確かめてください）。' }
        # Enter の直前に、表示中の会話がまだ決めた会話かを確かめ直す（その間に別の会話へ切り替わっていないか）。
        if ($doc.Current.Name -cne $docName) { throw "貼り付けの間に表示中の会話が変わりました（$($doc.Current.Name)）。送っていません（入力欄の文を確かめてください）。" }
        # モード（チャット／コード）も確かめ直す。チャットの行き先の文を、コードの会話に送らない。
        if (-not (Test-Kind @($doc, $window))) { throw "アプリのモードが「$wantMode」ではありません。送っていません（入力欄の文を確かめてください）。" }
        [System.Windows.Forms.SendKeys]::SendWait('{ENTER}')
        $sent = $false
        for ($i = 0; $i -lt 20; $i++) {
            Start-Sleep -Milliseconds 300
            if (-not ([string]$boxValue.Current.Value).Contains($nonce)) { $sent = $true; break }
        }
        if (-not $sent) { throw 'Enter を押しても入力欄から文が消えません。送れたか、画面を確かめてください。' }
    } finally {
        try { if ($null -ne $saved) { [System.Windows.Forms.Clipboard]::SetDataObject($saved, $true) } else { [System.Windows.Forms.Clipboard]::Clear() } } catch { }
        if ($previous -ne [IntPtr]::Zero -and $previous -ne $hwnd) { Set-Front $previous $true | Out-Null }
    }
    Out-Result @{ ok = $true; conversation = $doc.Current.Name }
} catch {
    Out-Result @{ ok = $false; error = $_.Exception.Message }
}
