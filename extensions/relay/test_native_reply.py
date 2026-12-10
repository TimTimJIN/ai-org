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


if __name__ == '__main__':
    unittest.main()
