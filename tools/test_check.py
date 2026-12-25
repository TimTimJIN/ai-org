import contextlib
import io
import json
import tempfile
import unittest
import time
from pathlib import Path
from unittest.mock import patch
import check


class CheckTests(unittest.TestCase):
    def test_default_jobs(self):
        for platform, count, expected in (("nt", None, 3), ("nt", 15, 3),
                                          ("nt", 16, 4), ("posix", 16, 3)):
            with patch.object(check.os, "name", platform), \
                    patch.object(check.os, "process_cpu_count", return_value=count, create=True):
                self.assertEqual(check.default_jobs(), expected)

    def test_selection(self):
        for paths in (None, [], ["hub/session.py"], ["unknown"], ["README.md", "tools/check.py"]):
            self.assertEqual(check.select(paths), set(check.SUITES))
        self.assertEqual(check.select(["docs/DESIGN.md"]), {"tools"})
        self.assertEqual(check.select(["extensions/relay/relay.py"]),
                         {"tools", "extensions/relay", "extensions/autopilot", check.MCP})
        self.assertEqual(check.select(["extensions/mcp/test_mcp.py"]), {"tools", check.MCP})

    def simulate(self, strict=False, failure=False, jobs=1):
        with tempfile.TemporaryDirectory() as tmp:
            report = Path(tmp) / "report.json"
            args = ["check", "--jobs", str(jobs), "--report", str(report)] + (["--require-mcp"] if strict else [])
            output = io.StringIO()
            with patch.object(check.sys, "argv", args), patch.object(check, "changes", return_value=["README.md"]), \
                    patch.dict(check.os.environ, AI_ORG_MCP_PYTHON=""), \
                    patch.object(check.importlib.util, "find_spec", return_value=None), \
                    patch.object(check, "run_suite") as run, contextlib.redirect_stdout(output):
                run.return_value.stdout = b"sample"
                run.return_value.returncode = int(failure)
                status = check.main()
                self.assertEqual(run.call_count, len(check.SUITES) - 1 + int(jobs >= 3))
            self.assertNotIn("すべて成功", output.getvalue())
            data = json.loads(report.read_text())
            self.assertEqual(data["jobs"], jobs)
            self.assertEqual([r["suite"] for r in data["results"]], list(check.SUITES))
            self.assertEqual(data["results"][-1]["state"], "unavailable")
            return status, data["missed"]

    def test_optional_missing(self):
        self.assertEqual(self.simulate(), (0, []))

    def test_required_missing(self):
        self.assertEqual(self.simulate(strict=True), (1, []))

    def test_missed_failure(self):
        status, missed = self.simulate(failure=True)
        self.assertEqual(status, 1)
        self.assertIn("hub", missed)

    def test_parallel_failure(self):
        for jobs in (3, 4):
            with self.subTest(jobs=jobs):
                status, missed = self.simulate(failure=True, jobs=jobs)
                self.assertEqual(status, 1)
                self.assertIn("hub", missed)

    def test_dev_inventory(self):
        def part(names, ran):
            return "passed", 1, "\nDEV-INVENTORY " + json.dumps([names, ran])

        names = ["a", "b", "c"]
        first = part(names, ["a", "c"])
        other = part(names, ["b"])
        self.assertEqual(check.merge_dev([first, other])[0], "passed")
        for bad in (part(names, []), part(names, ["b", "a"]), part(names, ["d"]),
                    part(names[::-1], ["b"]), ("passed", 2, "no receipt"),
                    ("failed", 1, other[2]), ("passed", 1, "\nDEV-INVENTORY [[],1]")):
            self.assertEqual(check.merge_dev([first, bad])[0], "failed")
        self.assertEqual(check.merge_dev([part([], []), part([], [])])[0], "failed")

    def test_dev_parts_in_isolated_processes(self):
        with tempfile.TemporaryDirectory() as tmp:
            def run_parts():
                parts = []
                for i in range(2):
                    child = check.run_suite([check.sys.executable, "--dev-part", str(i)], tmp)
                    parts.append(("failed" if child.returncode else "passed", 1, child.stdout.decode()))
                return check.merge_dev(parts)

            fixture = Path(tmp) / "test_dev.py"
            fixture.write_text("import unittest\nclass DevExtensionTests(unittest.TestCase):\n"
                               "    def test_one(self): pass\n    def test_two(self): pass\n")
            Path(tmp, "test_extra.py").write_text("import unittest\nclass Extra(unittest.TestCase):\n"
                                                  "    def test_extra(self): pass\n")
            state, _, log = run_parts()
            self.assertEqual(state, "passed", log)
            self.assertIn("Dev verified 3 tests", log)
            with fixture.open("a") as f:
                f.write("    def test_z(self): self.fail('fixture')\n")
            self.assertEqual(run_parts()[0], "failed")
            fixture.write_text("import unittest\nclass DevExtensionTests(unittest.TestCase):\n"
                               "    def test_one(self): self.skipTest('fixture')\n")
            state, _, log = run_parts()
            self.assertEqual(state, "passed", log)
            self.assertIn("Dev skipped test_dev.DevExtensionTests.test_one", log)
            fixture.write_text("import unittest\nclass DevExtensionTests(unittest.TestCase):\n"
                               "    def run(self, result): result.startTest(self)\n"
                               "    def test_one(self): pass\n")
            self.assertEqual(run_parts()[0], "failed")
            fixture.write_text("invalid syntax !")
            self.assertEqual(run_parts()[0], "failed")

    def test_report_collision_before_tests(self):
        with patch.object(check.sys, "argv", ["check", "--report", __file__]), \
                patch.object(check, "execute") as execute, contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(SystemExit):
                check.main()
            execute.assert_not_called()

    def test_failed_process_logged(self):
        for error in (OSError("missing"), check.subprocess.TimeoutExpired("cmd", 480)):
            with patch.object(check, "run_suite", side_effect=error):
                state, _, log = check.execute("hub", None)
            self.assertEqual(state, "failed")
            self.assertIn(str(error), log)

    def test_child_isolation_and_deadline(self):
        with tempfile.TemporaryDirectory() as tmp:
            probe = Path(tmp) / "test_probe.py"
            probe.write_text('''import os
import unittest
from pathlib import Path

class Probe(unittest.TestCase):
    def test_env(self):
        root = Path(os.environ["TEMP"])
        Path("location").write_text(str(root), encoding="utf8")
        self.assertNotIn("AI_ORG_TOKEN_FILE", os.environ)
        self.assertEqual({k for k in os.environ if k.startswith("GIT_")}, {"GIT_TERMINAL_PROMPT"})
        self.assertEqual(Path(os.environ["AI_ORG_DATA"]), root / "data")
        self.assertEqual(Path(os.environ["AI_ORG_CONFIG"]), root / "config.json")
''', encoding="utf8")
            cmd = [check.sys.executable, "-m", "unittest", "discover"]
            with patch.dict(check.os.environ, AI_ORG_TOKEN_FILE="sentinel", AI_ORG_DATA="parent",
                            GIT_DIR="dummy", GIT_WORK_TREE="dummy", GIT_INDEX_FILE="dummy",
                            GIT_CONFIG_COUNT="0"):
                result = check.run_suite(cmd, tmp)
            self.assertEqual(result.returncode, 0, result.stdout)
            location = (Path(tmp) / "location").read_text(encoding="utf8")
            self.assertFalse(Path(location).exists())

    @unittest.skipUnless(check.os.name == "nt", "Windows job")
    def test_job_ends_descendant(self):
        with tempfile.TemporaryDirectory() as tmp:
            probe = Path(tmp) / "test_wait.py"
            probe.write_text('''import subprocess, sys
subprocess.run([sys.executable, "-c",
                "from pathlib import Path; import time; f=Path('locked').open('w'); time.sleep(20)"])
''', encoding="utf8")
            cmd = [check.sys.executable, "-m", "unittest", "discover"]
            result = check.run_suite(cmd, tmp, timeout=3)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(b"timeout", result.stdout)
            # A live descendant would keep this file open on Windows.
            deadline = time.monotonic() + 5
            while True:
                try:
                    (Path(tmp) / "locked").unlink()
                    break
                except PermissionError:
                    if time.monotonic() >= deadline:
                        raise
                    time.sleep(0.05)
