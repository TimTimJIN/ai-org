"""Exercise the decision gate without injecting keys or opening an app."""
from pathlib import Path
import shutil
import subprocess
import unittest


class ReviewTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which("powershell.exe"), "Windows PowerShell")
    def test_all_enter_conditions(self):
        script = """
$ErrorActionPreference='Stop'
. ./review_enter.ps1
foreach ($mask in 0..127) {
    $flags=@(0..6 | ForEach-Object { [bool]($mask -band (1 -shl $_)) })
    if ((Test-ReviewReady @flags) -ne ($mask -eq 127)) { throw "mask $mask" }
}
"""
        subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script],
                       cwd=Path(__file__).parent, check=True, timeout=20)

    def test_immediate_check_preserves_slow_path(self):
        src = (Path(__file__).parents[1] / "relay" / "uia_relay.ps1").read_text(encoding="utf-8-sig")
        for count, delay in [(75, 200), (50, 300)]:
            self.assertIn(f"for ($i = 0; $i -le {count}; $i++) {{\n"
                          f"        if ($i) {{ Start-Sleep -Milliseconds {delay} }}", src)
        self.assertEqual(src.count("$send[1].Invoke()"), 1)
        self.assertLess(src.index("$script:invokeAttempted = $true"), src.index("$send[1].Invoke()"))

    @unittest.skipUnless(shutil.which("powershell.exe"), "Windows PowerShell")
    def test_document_readiness_without_borrowing_real_windows(self):
        script = r"""
$ErrorActionPreference='Stop'
$src=Get-Content ../relay/uia_relay.ps1 -Raw -Encoding UTF8
$a=$src.IndexOf('    # Recheck in the background')
$b=$src.IndexOf('    $names = @($found', $a)
$probe=[scriptblock]::Create($src.Substring($a,$b-$a))
$windows=@([pscustomobject]@{Current=@{NativeWindowHandle=1}},[pscustomobject]@{Current=@{NativeWindowHandle=2}})
function Start-Sleep($Milliseconds) { $script:elapsed+=$Milliseconds }
function Enter-Foreground($h) {
    if ($h -ne 1 -or $returned) { throw 'wrong target' }
    $script:borrowed++
}
function Exit-Foreground {
    if ($borrowed -ne 1) { throw 'unexpected return' }
    $script:returned++
}
function Test-LaunchWait { return $false }
function Get-Docs($w) {
    if ($elapsed -ge $ready -or ($mode -eq 'instant' -and $borrowed)) {
        if ($fail) { throw 'synthetic' }
        return $w.Current.NativeWindowHandle
    }
}
$count=0
foreach ($row in @(
    @(0,0,0),@(1,250,0),@(251,1000,0),@(1001,2000,0),
    @(2001,4000,0),@(4000,4000,0),@(4001,4250,1),
    @(4251,5000,1),@(9000,9000,1),@(9001,9000,1),
    @(9001,4000,1,'instant'),@(9001,4000,0,'probe'),@(4001,4250,1,'throw')
)) {
    $count++
    $ready,$expected,$front,$mode=$row
    $fail=$mode -eq 'throw'
    $req=@{action=if ($mode -eq 'probe') {'probe'} else {'send'}}
    $elapsed=$borrowed=$returned=0
    $caught=$false
    try { . $probe } catch { if ($_.Exception.Message -ne 'synthetic') {throw}; $caught=$true }
    if ($caught -ne $fail -or $elapsed -ne $expected -or $borrowed -ne $front -or $returned -ne $front) {
        throw "timing or restoration: $row"
    }
    if ($found.Count -eq 2 -and ($found[0][0] -ne 1 -or $found[1][0] -ne 2)) { throw "window order: $row" }
    if (!$fail -and $found.Count -ne (2*[int]($ready -le $elapsed -or $mode -eq 'instant'))) { throw "window count: $row" }
}
Write-Output "passed $count"
"""
        result = subprocess.run(
            ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script],
            cwd=Path(__file__).parent, check=True, timeout=20, stdout=subprocess.PIPE,
        )
        self.assertEqual(result.stdout.strip(), b"passed 13")
