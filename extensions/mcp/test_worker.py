"""Exercise the real child-process boundary without calling a model or API."""
import os
from pathlib import Path
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

import server  # establish the same imports as the installed entry point
from worker import ClaudeText, claude_environment, isolated_environment
from relay import RelayStopped


class WorkerProcessTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.worker = ClaudeText(Path(temporary.name), 5)

    def test_normal_child_stdin_stdout(self):
        result = self.worker.run([sys.executable, "-c", "import sys;print(sys.stdin.read().upper())"], "hello", None)
        self.assertEqual(result.returncode, 0)
        self.assertEqual(result.stdout.strip(), "HELLO")

    def test_saved_login_confined_to_claude(self):
        with patch("autopilot.ClaudeToken.load", return_value="local-test"), patch.dict(
                os.environ, {"ANTHROPIC_BASE_URL": "https://invalid.example", "OPENAI_API_KEY": "test"}):
            env = claude_environment(self.worker.project)
            self.assertEqual(env["CLAUDE_CODE_OAUTH_TOKEN"], "local-test")
            self.assertEqual(env["CLAUDE_CONFIG_DIR"], str(self.worker.project))
            self.assertNotIn("ANTHROPIC_BASE_URL", env)
            self.assertNotIn("OPENAI_API_KEY", env)
            self.assertNotIn("CLAUDE_CODE_OAUTH_TOKEN", isolated_environment())

    def test_api_endpoint_and_cloud_billing_env_removed(self):
        values = {"ANTHROPIC_API_KEY": "test-only", "ANTHROPIC_BASE_URL": "https://invalid.example",
                  "CLAUDE_CODE_USE_BEDROCK": "1", "CLAUDE_CODE_USE_VERTEX": "1", "GEMINI_API_KEY": "test-only"}
        code = "import os;print(any(k.startswith(('ANTHROPIC_', 'CLAUDE_CODE_USE_')) or k=='GEMINI_API_KEY' for k in os.environ))"
        with patch.dict(os.environ, values):
            result = self.worker.run([sys.executable, "-c", code], "", None)
        self.assertEqual(result.stdout.strip(), "False")

    def test_timeout_terminates_real_child(self):
        self.worker.timeout = 0.1
        started = time.monotonic()
        with self.assertRaises(RelayStopped):
            self.worker.run([sys.executable, "-c", "import time;time.sleep(60)"], "", None)
        self.assertLess(time.monotonic() - started, 8)

    def test_stop_terminates_real_child(self):
        def stop(waiting=False):
            raise RelayStopped("test stop")
        started = time.monotonic()
        with self.assertRaises(RelayStopped):
            self.worker.run([sys.executable, "-c", "import time;time.sleep(60)"], "", stop)
        self.assertLess(time.monotonic() - started, 8)

    def test_large_output_rejected(self):
        with self.assertRaises(RelayStopped):
            self.worker.run([sys.executable, "-c", "print('x' * (2*1024*1024+2))"], "", None)
