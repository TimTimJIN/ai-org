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
