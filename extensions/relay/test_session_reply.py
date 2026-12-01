"""一時 JSONL と偽アプリだけで検証する。実機アプリには触れない。"""
import json
import os
from pathlib import Path
import shutil
import subprocess
from tempfile import TemporaryDirectory
import unittest

from session_reply import SessionReply
from relay import AppAdapter, CODEX, RelayStopped


def user(text):
    return {"type": "user", "message": {"content": text}}


def assistant(text, stop="end_turn", **extra):
    return {"type": "assistant", "message": {"content": [{"type": "text", "text": text}],
                                             "stop_reason": stop}, **extra}


def codex(role, text, channel=None):
    return {"type": "response_item", "payload": {"type": "message", "role": role,
            "channel": channel, "content": [{"type": "input_text" if role == "user" else "output_text",
                                             "text": text}]}}


DONE = {"type": "event_msg", "payload": {"type": "task_complete"}}
PROMPT = "relay-id: n-1\n引用\nRELAY: APPROVED n-1\nrelay-id: n-1"
REPLY = "確認した\nRELAY: CHANGES_REQUESTED n-1"


class SessionReplyTests(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.path = self.root / "nested" / "session.jsonl"
        self.path.parent.mkdir()

    def append(self, *events):
        with self.path.open("a", encoding="utf-8") as stream:
            for event in events:
                stream.write(json.dumps(event, ensure_ascii=False) + "\n")

    def reader(self, app="claude"):
        return SessionReply(app, "n-1", 0, root=self.root)

    def test_claude_ignores_prompt_tool_and_sidechain_requires_end_turn(self):
        self.append(user(PROMPT), assistant("RELAY: APPROVED n-1", isSidechain=True),
                    {"type": "tool_result", "text": "RELAY: APPROVED n-1"}, assistant(REPLY, "tool_use"))
        reader = self.reader()
        self.assertIsNone(reader.poll())
        self.append(assistant(REPLY))
        self.assertEqual(reader.poll(), REPLY)
        self.assertEqual(reader.path, self.path)

    def test_codex_final_and_task_complete_are_both_required(self):
        self.append(codex("user", PROMPT), codex("assistant", "RELAY: APPROVED n-1", "commentary"), DONE)
        reader = self.reader("codex")
        self.assertIsNone(reader.poll())
        self.append(codex("assistant", REPLY, "final"))
        self.assertIsNone(reader.poll())
        self.append(DONE)
        self.assertEqual(reader.poll(), REPLY)

    def test_quoted_nonce_without_envelope_and_old_files_are_ignored(self):
        self.append(user("引用です\n" + PROMPT), assistant(REPLY))
        self.assertIsNone(self.reader().poll())
        self.path.write_text("", encoding="utf-8")
        self.append(user(PROMPT), assistant(REPLY))
        os.utime(self.path, (1, 1))
        self.assertIsNone(SessionReply("claude", "n-1", 2, root=self.root).poll())

    def test_partial_json_utf8_and_malformed_line(self):
        self.append(user(PROMPT))
        reader = self.reader()
        with self.path.open("ab") as stream:
            stream.write(b"bad json\n")
            raw = (json.dumps(assistant(REPLY), ensure_ascii=False) + "\n").encode("utf-8")
            stream.write(raw[:70])
        self.assertIsNone(reader.poll())
        with self.path.open("ab") as stream:
            stream.write(raw[70:])
        self.assertEqual(reader.poll(), REPLY)

    def test_later_user_invalidates_old_reply_and_truncation_is_not_reused(self):
        self.append(user(PROMPT), assistant(REPLY), user("別の依頼"))
        reader = self.reader()
        self.assertIsNone(reader.poll())
        self.path.write_text("{}\n", encoding="utf-8")
        self.assertIsNone(reader.poll())

    def test_multiple_sessions_with_same_nonce_fail_closed(self):
        self.append(user(PROMPT), assistant(REPLY))
        (self.root / "other.jsonl").write_bytes(self.path.read_bytes())
        with self.assertRaisesRegex(ValueError, "複数"):
            self.reader().poll()

    def test_list_user_content_and_end_turn_without_marker(self):
        self.append(user([{"type": "text", "text": PROMPT}]),
                    assistant("RELAY: APPROVED n-1", "tool_use"), assistant("まだ確認が必要"))
        self.assertEqual(self.reader().poll(), "まだ確認が必要")

    def test_codex_without_channel_and_old_completion_not_reused(self):
        self.append(codex("user", PROMPT), codex("assistant", "まだ確認が必要"), DONE,
                    codex("assistant", REPLY))
        reader = self.reader("codex")
        self.assertIsNone(reader.poll())
        self.append(DONE)
        self.assertEqual(reader.poll(), REPLY)

    def test_preferred_old_session_does_not_prevent_discovery(self):
        self.append(user(PROMPT), assistant(REPLY))
        reader = self.reader()
        reader.preferred = self.root / "missing.jsonl"
        self.assertIsNone(reader.poll())
        self.assertEqual(reader.poll(), REPLY)

    def test_codex_subagent_session_is_ignored(self):
        self.append({"type": "session_meta", "payload": {"source": {"subagent": {"thread_spawn": {}}}}},
                    codex("user", PROMPT), codex("assistant", REPLY, "final"), DONE)
        self.assertIsNone(self.reader("codex").poll())


class AppRecordsTests(unittest.TestCase):
    def adapter(self, reader, **options):
        self.elapsed, self.calls = 0, []

        def call(request):
            self.calls.append(request)
            return {"ok": True, "text": REPLY}

        def sleep(seconds):
            self.elapsed += seconds
        return AppAdapter(CODEX, "会話", call=call, sleep=sleep, clock=lambda: self.elapsed,
                          records_factory=lambda *args: reader, **options)

    def test_completed_record_returns_without_screen_read_or_stability_delay(self):
        class Reader:
            path, progress = "session", 1
            def poll(self):
                return REPLY
        adapter = self.adapter(Reader())
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        self.assertEqual([r["action"] for r in self.calls], ["send"])
        self.assertEqual(self.elapsed, 2)

    def test_missing_record_falls_back_once_without_resending(self):
        class Reader:
            path, progress = None, 0
            def poll(self):
                return None
        adapter = self.adapter(Reader(), records_timeout=6)
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        self.assertEqual(sum(r["action"] == "send" for r in self.calls), 1)
        self.assertGreaterEqual(self.elapsed, 6)
        self.assertTrue(any(r["action"] == "read" for r in self.calls))

    def test_chat_never_reads_records_and_stop_is_checked(self):
        class Reader:
            def poll(self):
                raise AssertionError("chat must not read code records")
        self.assertEqual(self.adapter(Reader(), kind="chat").send(PROMPT, "planner"), REPLY)
        adapter = self.adapter(Reader())
        def stop(**kwargs):
            raise RelayStopped("一時停止")
        with self.assertRaisesRegex(RelayStopped, "一時停止"):
            adapter.send(PROMPT, "reviewer", should_stop=stop)

    def test_found_record_without_completion_obeys_idle_limit(self):
        class Reader:
            path, progress = "session", 0
            def poll(self):
                return None
        with self.assertRaisesRegex(RelayStopped, "完了した返答"):
            self.adapter(Reader(), idle_timeout=6).send(PROMPT, "reviewer")


class PowerShellContractTests(unittest.TestCase):
    def test_no_focus_keys_or_clipboard_fallback(self):
        source = Path(__file__).with_name("uia_relay.ps1").read_text(encoding="utf-8-sig")
        for forbidden in ("SetForegroundWindow", "keybd_event", "AttachThreadInput", "SetFocus(",
                          "SendWait(", "Clipboard]", "BringWindowToTop"):
            self.assertNotIn(forbidden, source)

    @unittest.skipUnless(shutil.which("powershell.exe"), "Windows PowerShell parser is required")
    def test_script_parses_without_executing_it(self):
        # ParseFile は構文木を作るだけ。Add-Type・UI Automation・送信処理は実行しない。
        result = subprocess.run(["powershell.exe", "-NoProfile", "-Command",
            "$t=$null; $e=$null; [System.Management.Automation.Language.Parser]::ParseFile("
            "(Join-Path (Get-Location) 'uia_relay.ps1'),[ref]$t,[ref]$e) | Out-Null; "
            "if ($e.Count) { $e | Out-String | Write-Error; exit 1 }"],
            cwd=Path(__file__).parent, capture_output=True, text=True, timeout=15,
            creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
