"""実画面で見つかった本文境界を偽TextRangeで検証。実アプリは操作しない。"""
from pathlib import Path
import shutil
import subprocess
from tempfile import TemporaryDirectory
import unittest


class NativeReplyTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which('powershell.exe'), 'Windows PowerShellが必要')
    def test_latest_position_only_invokes_unique_control_while_idle(self):
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        begin = source.index('    function Move-ToLatestReply')
        function = source[begin:source.index('    function Read-ReplyText', begin)]
        harness = r'''$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
Add-Type 'namespace AiOrg {public static class Win {public static int Idle=3000; public static int IdleMilliseconds(){return Idle;}}}'
$CT=[System.Windows.Automation.ControlType]
function Find-All($doc,$kind){return $doc.Buttons}
function Get-Pattern($button,$kind){if($script:noPattern){return $null};return $button.Pattern}
__FUNCTION__
foreach($mode in @('valid','busy','duplicate','missing','unknown','no-pattern')) {
 $script:called=0;$script:noPattern=$mode -eq 'no-pattern'
 $pattern=[pscustomobject]@{}
 $pattern|Add-Member ScriptMethod Invoke {$script:called++}
 $name=if($mode -eq 'unknown'){'不明なボタン'}else{'一番下までスクロール'}
 $button=[pscustomobject]@{Current=[pscustomobject]@{Name=$name};Pattern=$pattern}
 $doc=[pscustomobject]@{Buttons=@($button)}
 if($mode -eq 'duplicate'){$doc.Buttons=@($button,$button)}
 if($mode -eq 'missing'){$doc.Buttons=@()}
 [AiOrg.Win]::Idle=if($mode -eq 'busy'){0}else{3000}
 Move-ToLatestReply $doc
 if($script:called -ne $(if($mode -eq 'valid'){1}else{0})){throw "wrong invoke: $mode"}
}
'''.replace('__FUNCTION__', function)
        with TemporaryDirectory() as temporary:
            path = Path(temporary) / 'fake-latest.ps1'
            path.write_text(harness, encoding='utf-8-sig')
            result = subprocess.run(['powershell.exe', '-NoProfile', '-File', str(path)],
                                    capture_output=True, text=True, encoding='utf-8', errors='replace')
        self.assertEqual(result.returncode, 0, result.stderr)

    @unittest.skipUnless(shutil.which('powershell.exe'), 'Windows PowerShellが必要')
    def test_claude_article_scope_keeps_whole_body_and_rejects_ambiguity(self):
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        begin = source.index('    function Read-ClaudeChatReply')
        function = source[begin:source.index("    if ($req.action -eq 'read') {", begin)]
        harness = r'''$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
$CT=[System.Windows.Automation.ControlType]
function Node($type,$name,$children=@(),$text='') {
 $n=[pscustomobject]@{Current=[pscustomobject]@{ControlType=$type;Name=$name};Children=$children;Text=$text}
 $n | Add-Member ScriptMethod FindAll {param($scope,$condition) return $this.Children}
 return $n
}
function Find-All($root,$kind){return $root.Children}
__FUNCTION__
foreach($mode in @('valid','trailing','prefix','user','no-toolbar','duplicate','wrong-id')) {
 $begin='RESEARCH_BEGIN nonce';$text="$begin`n全文`nRELAY: APPROVED nonce"
 if($mode -eq 'trailing'){$text+="`n捨てない末尾"}
 $parts=@((Node $CT::Text $begin))
 if($mode -eq 'prefix'){$parts=@((Node $CT::Text '前置き'))+$parts;$text="前置き`n"+$text}
 $body=Node $CT::Group '' $parts $text
 $name=if($mode -eq 'user'){"あなたの入力：$begin"}else{"Claude の応答：$begin"}
 $children=@((Node $CT::Text $name),$body)
 if($mode -ne 'no-toolbar'){$children+=Node $CT::ToolBar 'メッセージアクション'}
 $article=Node $CT::Group '' $children
 $doc=Node $CT::Group '' @($article)
 if($mode -eq 'duplicate'){$doc.Children=@($article,$article)}
 $pattern=[pscustomobject]@{}
 $pattern | Add-Member ScriptMethod RangeFromChild {param($node) $range=[pscustomobject]@{Text=$node.Text};$range|Add-Member ScriptMethod GetText {param($count) return $this.Text};return $range}
 $verify=if($mode -eq 'wrong-id'){'other'}else{'nonce'}
 $actual=Read-ClaudeChatReply $doc $pattern $verify
 if($mode -in @('valid','trailing')){if($actual -cne $text){throw "body changed: $mode"}}
 elseif($null -ne $actual){throw "unexpected body: $mode"}
}
'''.replace('__FUNCTION__', function)
        with TemporaryDirectory() as temporary:
            path = Path(temporary) / 'fake-claude-scope.ps1'
            path.write_text(harness, encoding='utf-8-sig')
            result = subprocess.run(['powershell.exe', '-NoProfile', '-File', str(path)],
                                    capture_output=True, text=True, encoding='utf-8', errors='replace')
        self.assertEqual(result.returncode, 0, result.stderr)

    @unittest.skipUnless(shutil.which('powershell.exe'), 'Windows PowerShellが必要')
    def test_claude_research_readback_only_normalizes_empty_paragraphs(self):
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        begin = source.index('    function Test-Written {')
        function = source[begin:source.index('    # 利用者の入力', begin)]
        harness = r'''
$ErrorActionPreference='Stop'
__FUNCTION__
foreach($mode in @('same','paragraphs','character','line','indent','dev','codex')){
 $expected="先頭`n`n  本文`n`n末尾"
 $actual=$expected.Replace("`n`n","`n")
 if($mode -eq 'same'){$actual=$expected}
 if($mode -eq 'character'){$actual=$actual.Replace('本文','本')}
 if($mode -eq 'line'){$actual=$actual.Replace("`n末尾",'末尾')}
 if($mode -eq 'indent'){$actual=$actual.Replace('  本文','本文')}
 $req=[pscustomobject]@{text=$expected;completion_check=($mode -ne 'dev');app=$(if($mode -eq 'codex'){'codex'}else{'claude'});kind='chat'}
 $boxValue=[pscustomobject]@{Current=[pscustomobject]@{Value=$actual}}
 if((Test-Written) -ne ($mode -in @('same','paragraphs'))){throw "wrong readback: $mode"}
}
'''.replace('__FUNCTION__', function)
        with TemporaryDirectory() as temporary:
            path = Path(temporary) / 'fake-readback.ps1'
            path.write_text(harness, encoding='utf-8-sig')
            result = subprocess.run(['powershell.exe', '-NoProfile', '-File', str(path)],
                                    capture_output=True, text=True, encoding='utf-8', errors='replace')
        self.assertEqual(result.returncode, 0, result.stderr)

    @unittest.skipUnless(shutil.which('powershell.exe'), 'Windows PowerShellが必要')
    def test_body_boundary_requires_user_edit_heading_and_response_footer(self):
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        begin = source.index('    function Read-CompletedChatGPTReply')
        function = source[begin:source.index("    if ($req.action -eq 'read') {", begin)]
        harness = r'''
$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
Add-Type @'
using System;
public class FakeRange {
 public string Text; public int S,E;
 public FakeRange(string t,int s,int e){Text=t;S=s;E=e;}
 public FakeRange Clone(){return new FakeRange(Text,S,E);}
 public FakeRange FindText(string n,bool backward,bool ignoreCase){
   int p=Text.IndexOf(n,S,E-S,StringComparison.Ordinal);
   return p<0 ? null : new FakeRange(Text,p,p+n.Length);
 }
 public void MoveEndpointByRange(int mine,FakeRange other,int endpoint){
   int p=endpoint==0 ? other.S : other.E;
   if(mine==0){S=p;if(E<S)E=S;}else{E=p;if(S>E)S=E;}
 }
 public int CompareEndpoints(int mine,FakeRange other,int endpoint){return (mine==0?S:E)-(endpoint==0?other.S:other.E);}
 public string GetText(int count){return Text.Substring(S,E-S);}
}
public static class FakeCT { public static string Text="text"; public static string Button="button"; }
'@
$CT=[FakeCT]
function Find-All($root,$kind){return @($root.Children | Where-Object {$_.Kind -eq $kind})}
function Write-Trace([string]$message){}
__FUNCTION__
foreach($mode in @('one-id','two-ids','prefix','trailing','no-footer','no-edit','no-heading','wrong-id','repeated-id','spoof-heading')){
 $body="RESEARCH_BEGIN nonce`n`n全文`n`nRELAY: READY_FOR_REVIEW nonce"
 if($mode -eq 'prefix'){$body="捨ててはいけない前置き`n"+$body}
 if($mode -eq 'trailing'){$body+="`n終了印の後の本文"}
 if($mode -eq 'repeated-id'){$body+="`nrelay-id: nonce`nrelay-id: nonce"}
 if($mode -eq 'spoof-heading'){$body="前置き`nChatGPT の発言:`n"+$body}
 $text="relay-id: nonce`n展開`n￼`n20:44`nメッセージをコピーする`nメッセージを編集`n作業時間: 40s`n￼`nChatGPT の発言:`n$body`nコピーする`nフィードバック"
 if($mode -eq 'no-edit'){$text=$text.Replace('メッセージを編集','編集不明')}
 if($mode -eq 'no-heading'){$text=$text.Replace('ChatGPT の発言:','不明な見出し')}
 if($mode -eq 'two-ids'){$text="relay-id: nonce`n依頼先頭`n"+$text}
 $elements=@()
 foreach($item in @(@('button','メッセージを編集'),@('text','ChatGPT の発言:'),@('button','コピーする'))){
   if(($mode -eq 'no-footer' -and $item[1] -eq 'コピーする') -or
      ($mode -eq 'no-edit' -and $item[1] -eq 'メッセージを編集') -or
      ($mode -eq 'no-heading' -and $item[1] -eq 'ChatGPT の発言:')){continue}
   $at=if($item[1] -eq 'コピーする'){$text.LastIndexOf($item[1])}else{$text.IndexOf($item[1])}
   $elements+= [pscustomobject]@{Kind=$item[0];Current=[pscustomobject]@{Name=$item[1]};Range=[FakeRange]::new($text,$at,$at+$item[1].Length)}
 }
 if($mode -eq 'spoof-heading'){
   $at=$text.LastIndexOf('ChatGPT の発言:')
   $elements+=[pscustomobject]@{Kind='text';Current=[pscustomobject]@{Name='ChatGPT の発言:'};Range=[FakeRange]::new($text,$at,$at+13)}
 }
 $doc=[pscustomobject]@{Children=$elements}
 $pattern=[pscustomobject]@{DocumentRange=[FakeRange]::new($text,0,$text.Length)}
 $pattern | Add-Member ScriptMethod RangeFromChild {param($element) return $element.Range.Clone()}
 $nonce=if($mode -eq 'wrong-id'){'different'}else{'nonce'}
 $actual=Read-CompletedChatGPTReply $doc $pattern $nonce
 if($mode -in @('one-id','two-ids','trailing')){
   if($actual -cne $body){throw "body changed: $mode"}
 }elseif($null -ne $actual){throw "unexpected body: $mode"}
}
'''.replace('__FUNCTION__', function)
        with TemporaryDirectory() as temporary:
            path = Path(temporary) / 'fake-native-boundary.ps1'
            path.write_text(harness, encoding='utf-8-sig')
            result = subprocess.run(['powershell.exe', '-NoProfile', '-File', str(path)],
                                    capture_output=True, text=True, encoding='utf-8', errors='replace')
        self.assertEqual(result.returncode, 0, result.stderr)

    @unittest.skipUnless(shutil.which('powershell.exe'), 'Windows PowerShellが必要')
    def test_ordinary_reply_is_cut_only_at_its_own_controls(self):
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        begin = source.index('    function Read-UntilReplyControls')
        function = source[begin:source.index("    if ($req.action -eq 'read') {", begin)]
        harness = r'''$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
Add-Type @'
using System;
public class FakeRange {
 public string Text; public int S,E;
 public FakeRange(string t,int s,int e){Text=t;S=s;E=e;}
 public FakeRange Clone(){return new FakeRange(Text,S,E);}
 public void MoveEndpointByRange(int mine,FakeRange other,int endpoint){
   int p=endpoint==0 ? other.S : other.E;
   if(mine==0){S=p;if(E<S)E=S;}else{E=p;if(S>E)S=E;}
 }
 public int CompareEndpoints(int mine,FakeRange other,int endpoint){return (mine==0?S:E)-(endpoint==0?other.S:other.E);}
 public string GetText(int count){return Text.Substring(S,E-S);}
}
'@
$CT=[System.Windows.Automation.ControlType]
function Node($type,$name,$children=@(),$at=0) {
 $n=[pscustomobject]@{Current=[pscustomobject]@{ControlType=$type;Name=$name};Children=$children;At=$at}
 $n | Add-Member ScriptMethod FindAll {param($scope,$condition) return $this.Children}
 return $n
}
function Find-All($root,$kind){return @($root.Children | Where-Object {$_.Current.ControlType -eq $kind})}
__FUNCTION__
foreach($app in @('codex','claude')){
 foreach($mode in @('one','no-id','trailing','older','generating','scrolled','no-controls','other-id','longer-id','user-controls','next')){
  $control=if($app -eq 'codex'){'コピーする'}else{'メッセージアクション'}
  $user=if($app -eq 'codex'){'メッセージをコピーする'}else{'メッセージアクション'}
  $old="relay-id: old`n$user`n前の返答`nRELAY: PLANNED old`n$control`nフィードバック`n"
  $head="relay-id: nonce`n依頼`nrelay-id: nonce`n$user`n"
  $body="本文`nRELAY: PLANNED nonce"
  if($mode -eq 'no-id'){$body="本文`nRELAY: PLANNED"}
  if($mode -eq 'trailing'){$body+="`n終了印の後の本文"}
  if($mode -eq 'scrolled'){$head=''}
  if($mode -eq 'other-id'){$head=$head.Replace('nonce','n-2');$body=$body.Replace('nonce','n-2')}
  if($mode -eq 'longer-id'){$head=$head.Replace('nonce','nonce-2');$body=$body.Replace('nonce','nonce-2')}
  $want=$head+$body+"`n"
  if($mode -in @('older','generating')){$want=$old+$want}
  $text=$want
  $marks=@()
  if($mode -in @('older','generating')){$marks+=,@($old.LastIndexOf($control),$true)}
  if($mode -notin @('generating','no-controls','user-controls')){$marks+=,@($text.Length,$true);$text+="$control`nフィードバック"}
  elseif($mode -eq 'generating'){$marks+=,@($text.Length,$false)}
  if($mode -eq 'next'){$text+="`nrelay-id: later`n次の依頼"}
  $elements=@()
  foreach($mark in $marks){
   if($app -eq 'codex'){if($mark[1]){$elements+=Node ($CT::Button) $control @() $mark[0]}}
   else{
    $children=@((Node ($CT::Text) 'Claude の応答：本文'))
    if($mark[1]){$children+=Node ($CT::ToolBar) $control @() $mark[0]}
    $elements+=Node ($CT::Group) '' $children
   }
  }
  if($mode -eq 'user-controls'){
   $at=$text.IndexOf($user)
   if($app -eq 'codex'){$elements+=Node ($CT::Button) $user @() $at}
   else{$elements+=Node ($CT::Group) '' @((Node ($CT::Text) 'あなたの入力：依頼'),(Node ($CT::ToolBar) $user @() $at))}
  }
  $doc=Node ($CT::Group) '' $elements
  $pattern=[pscustomobject]@{DocumentRange=[FakeRange]::new($text,0,$text.Length)}
  $pattern | Add-Member ScriptMethod RangeFromChild {param($node) return [FakeRange]::new($this.DocumentRange.Text,$node.At,$node.At+1)}
  $actual=Read-UntilReplyControls $doc $pattern $app 'nonce'
  if($mode -in @('one','no-id','trailing','older','scrolled')){
   if($actual -cne $want){throw "wrong text: $app $mode [$actual]"}
  }elseif($app -eq 'claude' -and $mode -eq 'generating'){
   if($actual -isnot [bool] -or $actual){throw "still writing: [$actual]"}
  }elseif($null -ne $actual){throw "unexpected text: $app $mode [$actual]"}
 }
}
if($null -ne (Read-UntilReplyControls $doc $pattern 'gemini' 'nonce')){throw 'unknown app'}
if($null -ne (Read-UntilReplyControls $doc $pattern 'claude' '')){throw 'no request'}
'''.replace('__FUNCTION__', function)
        with TemporaryDirectory() as temporary:
            path = Path(temporary) / 'fake-controls.ps1'
            path.write_text(harness, encoding='utf-8-sig')
            result = subprocess.run(['powershell.exe', '-NoProfile', '-File', str(path)],
                                    capture_output=True, text=True, encoding='utf-8', errors='replace')
        self.assertEqual(result.returncode, 0, result.stderr)

    @unittest.skipUnless(shutil.which('powershell.exe'), 'Windows PowerShellが必要')
    def test_launch_only_before_chat_send_for_stopped_or_tray_apps(self):
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        begin = source.index('    function Get-AppIds')
        flow = source.index('    $ids = Get-AppIds', begin)
        end = source.index("throw 'アプリの窓が見つかりません。'", flow)
        end = source.index('    }', end) + len('    }')
        functions, main = source[begin:flow], source[flow:end]
        harness = r'''$ErrorActionPreference='Stop'
Add-Type 'namespace AiOrg {public static class Win {public static int Idle=3000; public static int IdleMilliseconds(){return Idle;}}}'
__FUNCTIONS__
function Get-AppIds { return , @($script:ids) }
function Get-AppWindows($appIds) { if ($script:started -and $script:showAfterStart) { return , @('window') }; return , @($script:windows) }
function Start-Process { param($FilePath, $ArgumentList) $script:started += 1; $script:command = @($FilePath, $ArgumentList) }
function Test-Path { param($LiteralPath, $PathType) return $script:exists }
function Test-TrustedLauncher($path, $organization) { $script:checked = $organization; return $script:trusted }
function Test-Locked { return $script:locked }
function Write-Trace($m) { }
function Start-Sleep { param($Milliseconds, $Seconds) }
$cases = @(
 @{n='claude-stopped'; app='claude'; ids=@(); windows=@(); expect='BUSY: アプリを起動しました'; start=1; show=$true},
 @{n='claude-tray'; app='claude'; ids=@(1); windows=@(); expect='BUSY: アプリを起動しました'; start=1; show=$true},
 @{n='gemini-stopped'; app='gemini'; ids=@(); windows=@(); expect='BUSY: アプリを起動しました'; start=1; show=$false},
 @{n='no-launch-flag'; app='claude'; ids=@(); windows=@(); launch=$false; expect='アプリが起動していません。'; start=0},
 @{n='tray-no-flag'; app='claude'; ids=@(1); windows=@(); launch=$false; expect='アプリの窓が見つかりません。'; start=0},
 @{n='read'; app='claude'; action='read'; ids=@(); windows=@(); expect='アプリが起動していません。'; start=0},
 @{n='code-kind'; app='claude'; kind='code'; ids=@(); windows=@(); expect='アプリが起動していません。'; start=0},
 @{n='codex'; app='codex'; ids=@(); windows=@(); expect='アプリが起動していません。'; start=0},
 @{n='user-busy'; app='claude'; ids=@(); windows=@(); idle=0; expect='BUSY: 利用者が PC を操作中'; start=0},
 @{n='locked'; app='gemini'; ids=@(); windows=@(); locked=$true; expect='BUSY: 画面がロック'; start=0},
 @{n='missing-launcher'; app='gemini'; ids=@(); windows=@(); exists=$false; expect='アプリの起動ファイルが見つかりません'; start=0},
 @{n='running'; app='claude'; ids=@(1); windows=@('window'); expect=''; start=0},
 @{n='untrusted'; app='gemini'; ids=@(); windows=@(); trusted=$false; expect='アプリの起動ファイルの署名を確認できません'; start=0},
 @{n='launch-wait-stopped'; app='claude'; ids=@(); windows=@(); launch=$false; wait=$true; expect='BUSY: 起動したアプリの窓の表示を待っています'; start=0},
 @{n='launch-wait-tray'; app='gemini'; ids=@(1); windows=@(); launch=$false; wait=$true; expect='BUSY: 起動したアプリの窓の表示を待っています'; start=0},
 @{n='pending-only'; app='claude'; ids=@(); windows=@(); pending=$true; expect='アプリが起動していません。'; start=0},
 @{n='pending-wait'; app='claude'; ids=@(1); windows=@(); launch=$false; wait=$true; pending=$true; expect='アプリの窓が見つかりません。'; start=0}
)
foreach ($c in $cases) {
 $launch = if ($c.ContainsKey('launch')) { $c.launch } else { $true }
 $action = if ($c.action) { $c.action } else { 'send' }
 $kind = if ($c.kind) { $c.kind } else { 'chat' }
 $req = [pscustomobject]@{action=$action; app=$c.app; kind=$kind; launch=$launch; launch_wait=[bool]$c.wait; pending_only=[bool]$c.pending}
 $script:ids = $c.ids; $script:windows = $c.windows; $script:started = 0; $script:launched = $false
 $script:showAfterStart = [bool]$c.show; $script:locked = [bool]$c.locked
 $script:exists = if ($c.ContainsKey('exists')) { $c.exists } else { $true }
 $script:trusted = if ($c.ContainsKey('trusted')) { $c.trusted } else { $true }; $script:checked = $null
 [AiOrg.Win]::Idle = if ($c.ContainsKey('idle')) { $c.idle } else { 3000 }
 $message = ''
 try {
__MAIN__
 } catch { $message = $_.Exception.Message }
 if ($c.expect) { if (-not $message.StartsWith($c.expect)) { throw "$($c.n): unexpected message [$message]" } }
 elseif ($message) { throw "$($c.n): unexpected error [$message]" }
 if ($script:started -ne $c.start) { throw "$($c.n): started $($script:started) times" }
 if ($script:launched -ne ($c.start -eq 1)) { throw "$($c.n): launched flag $($script:launched)" }
 if ($c.n -eq 'claude-stopped' -and $script:checked -cne 'Microsoft Corporation') { throw 'claude signer' }
 if ($c.n -eq 'gemini-stopped' -and $script:checked -cne 'Google LLC') { throw 'gemini signer' }
 if ($c.n -eq 'claude-stopped' -and ($script:command[0] -notlike '*\explorer.exe' -or $script:command[1] -cne 'shell:AppsFolder\Claude_pzs8sxrjxfjjc!Claude')) { throw 'claude launch command' }
 if ($c.n -eq 'gemini-stopped' -and ($script:command[0] -notlike '*\Google\Gemini\Gemini.exe' -or $null -ne $script:command[1])) { throw 'gemini launch command' }
}
'''.replace('__FUNCTIONS__', functions).replace('__MAIN__', main)
        with TemporaryDirectory() as temporary:
            path = Path(temporary) / 'fake-launch.ps1'
            path.write_text(harness, encoding='utf-8-sig')
            result = subprocess.run(['powershell.exe', '-NoProfile', '-File', str(path)],
                                    capture_output=True, text=True, encoding='utf-8', errors='replace')
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)

    @unittest.skipUnless(shutil.which('powershell.exe'), 'Windows PowerShellが必要')
    def test_trusted_launcher_checks_os_signature_and_organization(self):
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        begin = source.index('    function Test-TrustedLauncher')
        function = source[begin:source.index('    function Start-StoppedApp', begin)]
        harness = ("$ErrorActionPreference='Stop'\n" + function + r'''
$explorer = "$env:WINDIR\explorer.exe"
if (-not (Test-TrustedLauncher $explorer 'Microsoft Corporation')) { throw 'explorer should be trusted' }
if (Test-TrustedLauncher $explorer 'Google LLC') { throw 'organization must match' }
if (Test-TrustedLauncher $explorer 'Microsoft') { throw 'organization must match exactly' }
$unsigned = Join-Path $env:TEMP ('ai-org-unsigned-' + [guid]::NewGuid() + '.exe')
[IO.File]::WriteAllBytes($unsigned, [byte[]](0x4d, 0x5a, 0, 0))
try { if (Test-TrustedLauncher $unsigned 'Google LLC') { throw 'unsigned file must fail' } } finally { Remove-Item -LiteralPath $unsigned }
''')
        with TemporaryDirectory() as temporary:
            path = Path(temporary) / 'fake-trust.ps1'
            path.write_text(harness, encoding='utf-8-sig')
            result = subprocess.run(['powershell.exe', '-NoProfile', '-File', str(path)],
                                    capture_output=True, text=True, encoding='utf-8', errors='replace')
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)

    def test_launch_waits_are_gated_and_before_any_send(self):
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        # 起動後の読み込み待ち（BUSY）は、自動起動の対象だけ。送信ボタンの Invoke より前にある。
        invoke = source.index('$send[1].Invoke()')
        for message in ('アプリの画面の読み込みを待っています', '「新しいチャット」のボタンの表示を待っています',
                        'アプリのモード切り替えの表示を待っています'):
            at = source.index(message)
            self.assertLess(at, invoke)
            previous = source.rindex('\n', 0, source.rindex('\n', 0, at))  # 同じ行か、直前の if の行
            self.assertIn('Test-LaunchWait', source[previous:at], message)
        # 起動・起動待ちは、書き込み後の反映待ち（pending_only）では行わない。結果に launched を返す。
        target = source[source.index('    function Test-LaunchTarget'):source.index('    function Test-CanLaunch')]
        self.assertIn('-not $req.pending_only', target)
        self.assertIn('launched = [bool]$script:launched', source)
        # Find-Found は配列を1つの値で返す。パイプに直接つなぐと1件ずつ絞れない（実機で新規チャットを見失った）。
        self.assertNotIn('Find-Found |', source)
        # Gemini のサイドバーは、新規チャットが表示されておらず閉じているときだけ1回開く（開いたものを閉じない）。
        side = source[source.index('$buttons = Find-NewChatButtons'):source.index('$freshGemini = @()')]
        self.assertIn("$freshNow.Count -eq 0 -and $closers.Count -eq 0", side)
        self.assertIn("$menus.Count -eq 1", side)
        self.assertLess(side.count('Invoke-Element'), 2)
        # 起動は送る前の1回の呼び出しの中だけ。窓を待っても待たなくても、その回は送らずに BUSY で返す。
        start = source.index('    function Start-StoppedApp')
        body = source[start:source.index('    $ids = Get-AppIds', start)]
        self.assertTrue(body.rstrip().endswith("throw 'BUSY: アプリを起動しました。画面の準備を待っています（まだ送っていません）。'\n    }"))


if __name__ == '__main__':
    unittest.main()
