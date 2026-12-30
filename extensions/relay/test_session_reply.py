"""一時 JSONL と偽アプリだけで検証する。実機アプリには触れない。"""
import json
import os
from pathlib import Path
import shutil
import subprocess
from tempfile import TemporaryDirectory
import unittest

from session_reply import SessionReply, matches_request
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
    def test_turn_events(self):
        def event(kind, turn):
            return {"type": "event_msg", "payload": {"type": kind, "turn_id": turn}}

        start = [event("task_started", "a"), codex("user", PROMPT)]
        final, done = codex("assistant", REPLY), event("task_complete", "a")
        final["payload"]["phase"] = "final_answer"
        usage = [{"type": "token_usage_record"}, {"type": "event_msg", "payload": {"type": "token_count"}}]
        late = event("item_completed", "old")
        next_turn = event("task_started", "b")
        context = {"type": "turn_context", "payload": {"turn_id": "b"}}
        for tail, expected in [
                ([late, final, done], REPLY), ([final, late, *usage, done], REPLY),
                ([final, done, late], REPLY), ([event("turn_aborted", "old"), final, done], REPLY),
                ([final, event("task_complete", "old"), done], REPLY),
                ([final, done, next_turn], REPLY),
                ([final, done, context, codex("assistant", "updated\nRELAY: APPROVED n-1"), DONE], REPLY),
                ([final, done, next_turn, codex("user", "new")], None),
                ([final, next_turn, DONE], None)]:
            with self.subTest(tail=tail):
                self.path.write_bytes(b"")
                self.append(*start, *tail)
                self.assertEqual(self.reader("codex").poll(), expected)

    def test_queued_command(self):
        for source in ("human", "peer", None):
            queued = {"type": "attachment", "attachment": {
                "type": "queued_command", "origin": {"kind": source}, "prompt": "new"}}
            for prefix in ([], [assistant(REPLY)]):
                with self.subTest(source=source, prefix=prefix):
                    self.path.write_bytes(b"")
                    self.append(user(PROMPT), *prefix, queued, assistant(REPLY))
                    self.assertEqual(self.reader("claude").poll(), None if source == "human" else REPLY)

    def test_confirmed(self):
        newer = "updated\nRELAY: APPROVED n-1"
        for app in ("claude", "codex"):
            if app == "claude":
                start = [user(PROMPT)]
                notice = [user("<task-notification>x</task-notification>")]
                def reply(text):
                    return [assistant(text)]
                boundaries = [[user("new")]]
            else:
                start = [{"type": "turn_context", "payload": {"turn_id": "a"}}, codex("user", PROMPT)]
                notice = [codex("user", "<environment_context>x</environment_context>")]
                def reply(text):
                    return [codex("assistant", text), DONE]
                boundaries = [[codex("user", "new")],
                              [{"type": "event_msg", "payload": {"type": "turn_aborted"}}],
                              [{"type": "turn_context", "payload": {"turn_id": "b"}}, codex("user", "new")]]
            unfinished = ([assistant(newer, "tool_use")] if app == "claude"
                          else [codex("assistant", newer)])
            cases = [(unfinished + notice + ([DONE] if app == "codex" else []), REPLY),
                     (notice + reply(newer.replace("APPROVED", "UNKNOWN")), REPLY),
                     (notice + reply(newer.removesuffix(" n-1")), REPLY),
                     (notice, REPLY), (notice + reply("ok"), REPLY),
                     (reply("ok"), REPLY), (notice + reply(newer), newer),
                     (notice + reply(newer + "\nquote"), REPLY),
                     (notice + reply(newer.replace("n-1", "other")), REPLY)]
            cases.extend((boundary + reply(newer), None) for boundary in boundaries)
            for tail, expected in cases:
                for split in (False, True):
                    with self.subTest(app=app, tail=tail, split=split):
                        self.path.write_bytes(b"")
                        reader = self.reader(app)
                        self.append(*start, *reply(REPLY))
                        if split:
                            self.assertEqual(reader.poll(), REPLY)
                        self.append(*tail)
                        self.assertEqual(reader.poll(), expected)

    def test_automatic_user_records_keep_request(self):
        for event in (user("<task-notification>done</task-notification>"),
                      dict(user("This session is being continued from a previous conversation"),
                           isCompactSummary=True), dict(user("context"), isMeta=True)):
            with self.subTest(event=event):
                self.path.write_bytes(b"")
                self.append(user(PROMPT), assistant("待機"), event, assistant(REPLY))
                self.assertEqual(self.reader().poll(), REPLY)
        context = "<environment_context>cwd</environment_context>"
        self.path.write_bytes(b"")
        self.append(codex("user", PROMPT), codex("user", context), codex("assistant", REPLY), DONE)
        reader = self.reader("codex")
        self.assertEqual(reader.poll(), REPLY)
        self.append(codex("user", context + "\n別の依頼"), codex("assistant", REPLY), DONE)
        self.assertIsNone(reader.poll())

    def test_notification_sequences(self):
        reminder = "<system-reminder>x</system-reminder>"
        side = "<side-sessions-event>x</side-sessions-event>"
        task = "<task-notification>x</task-notification>"
        relay = '<relay from="a" session="b" current-time="c">note</relay>'
        for event, keep in [
            (user(reminder), True), (user(reminder * 2 + side), True),
            (user(reminder * 3 + side), True), (user(task + reminder), True),
            (dict(user(relay), origin={"kind": "task-notification"}), True),
            (dict(user(task), origin={"kind": "task-notification"}), True),
            (dict(user(reminder), origin={"kind": "human"}), False),
            (user(reminder + "new" + reminder), False), (user(reminder + "new"), False),
            (user(relay), False), (user("<system-reminder>broken"), False),
            (user("[Request interrupted by user]"), False),
            (user("<command-name>stop</command-name>"), False),
        ]:
            with self.subTest(event=event):
                self.path.write_bytes(b"")
                self.append(user(PROMPT), assistant("waiting"), event)
                reader = self.reader()
                self.assertIsNone(reader.poll())
                self.append(assistant(REPLY))
                self.assertEqual(reader.poll(), REPLY if keep else None)

    def test_codex_turn_boundaries(self):
        agents = "# AGENTS.md instructions for repo\n\n<INSTRUCTIONS>x</INSTRUCTIONS>"
        env = "<environment_context>cwd</environment_context>"
        question = "<send_user_message_question_reply>yes</send_user_message_question_reply>"
        def turn(value):
            return {"type": "turn_context", "payload": {"turn_id": value}}
        for body, tid, keep in [
            (agents, "a", True), (agents.replace(" for repo", ""), "a", True),
            (agents + env, "a", True), (question, "a", True), (env, "b", False),
            (agents + "new", "a", False), (question + "new", "a", False),
            ("new", "a", False), (agents, "b", False),
        ]:
            with self.subTest(body=body, tid=tid):
                self.path.write_bytes(b"")
                final = codex("assistant", REPLY)
                final["payload"]["phase"] = "final_answer"
                self.append(turn("a"), codex("user", PROMPT),
                            {"type": "response_item", "payload": {"type": "function_call"}},
                            turn(tid), codex("user", body), turn(tid), final, DONE)
                self.assertEqual(self.reader("codex").poll(), REPLY if keep else None)
        self.path.write_bytes(b"")
        self.append(turn("a"), codex("user", PROMPT), codex("assistant", REPLY),
                    {"type": "event_msg", "payload": {"type": "task_complete", "turn_id": "b"}})
        self.assertIsNone(self.reader("codex").poll())

    def test_tool_lines_extend_wait_without_completing(self):
        for app in ("claude", "codex"):
            with self.subTest(app=app):
                self.path.write_bytes(b"")
                self.append(user(PROMPT) if app == "claude" else codex("user", PROMPT))
                reader = self.reader(app)
                now = 0

                def sleep(seconds):
                    nonlocal now
                    now += seconds
                    if now >= 20:
                        self.append(assistant(REPLY)) if app == "claude" else self.append(codex("assistant", REPLY), DONE)
                    elif app == "claude":
                        self.append(assistant("", "tool_use"))
                    else:
                        self.append(codex("assistant", "途中", "commentary"))

                adapter = AppAdapter(CODEX, "会話", call=lambda request: {"ok": True, "text": REPLY},
                                     sleep=sleep, clock=lambda: now, idle_timeout=6,
                                     records_factory=lambda *args: reader)
                self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
                self.assertEqual(now, 20)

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
        self.append(user("引用です\n" + "x" * 1024 + "\n" + PROMPT), assistant(REPLY))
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

    def test_claude_real_paste_envelope_and_user_prefix(self):
        # 実記録の形（id だけを例示用に置換）。利用者が付けた「。」も包みの前にある。
        wrapped = '<pasted_content id="e543">\n' + PROMPT + '\n</pasted_content id="e543">'
        for prefix in ("", "。", "補足です\n"):
            with self.subTest(prefix=prefix):
                self.path.write_text("", encoding="utf-8")
                self.append(user(prefix + wrapped), assistant(REPLY))
                self.assertEqual(self.reader().poll(), REPLY)

    def test_codex_real_backslash_lines_and_unwrapped_setvalue_form(self):
        # Codex の実記録では先頭行にバックスラッシュが付き、末尾行には付いていない。
        pasted = "relay-id: n-1\\\n本文\\\n\\\nrelay-id: n-1"
        both_edges = "relay-id: n-1\\\r\n本文\r\nrelay-id: n-1\\\r\n"
        for text in (PROMPT, pasted, both_edges):
            with self.subTest(text=text):
                self.path.write_text("", encoding="utf-8")
                self.append(codex("user", text), codex("assistant", REPLY, "final"), DONE)
                self.assertEqual(self.reader("codex").poll(), REPLY)

    def test_request_match_requires_two_exact_id_lines_near_both_edges(self):
        for text in ("relay-id: n-1", "prefix relay-id: n-1\nrelay-id: n-1",
                     PROMPT + "\n" + "x" * 1025, "x" * 1025 + "\n" + PROMPT,
                     PROMPT.replace("n-1", "n-10"), " ",
                     "relay-id: other\n引用\nrelay-id: n-1"):
            with self.subTest(text=text):
                self.assertFalse(matches_request(text, "n-1"))
        self.assertTrue(matches_request(PROMPT, "n-1"))

    def test_assistant_wrapped_prompt_does_not_select_session(self):
        wrapped = '<pasted_content id="e543">\n' + PROMPT + '\n</pasted_content id="e543">'
        self.append(user("別の依頼"), assistant(wrapped), assistant(REPLY))
        self.assertIsNone(self.reader().poll())

    def test_codex_phase_filters_commentary_and_requires_task_complete(self):
        intermediate = codex("assistant", "RELAY: APPROVED n-1")
        intermediate["payload"].pop("channel")
        intermediate["payload"]["phase"] = "commentary"
        final = codex("assistant", REPLY)
        final["payload"].pop("channel")
        final["payload"]["phase"] = "final_answer"
        self.append(codex("user", PROMPT), intermediate, DONE)
        reader = self.reader("codex")
        self.assertIsNone(reader.poll())
        self.append(final)
        self.assertIsNone(reader.poll())
        self.append(DONE)
        self.assertEqual(reader.poll(), REPLY)

    def test_phase_takes_priority_over_channel(self):
        event = codex("assistant", REPLY, "final")
        event["payload"]["phase"] = "commentary"
        self.append(codex("user", PROMPT), event, DONE)
        self.assertIsNone(self.reader("codex").poll())


class AppRecordsTests(unittest.TestCase):
    def test_missing_record_notice_once(self):
        from unittest.mock import patch
        class Missing:
            path, progress = None, 0
            def poll(self):
                return None
        adapter = self.adapter(Missing(), idle_timeout=70)
        notices = []
        with patch("builtins.print", lambda msg, **kw: notices.append((self.elapsed, msg))):
            with self.assertRaises(RelayStopped):
                adapter.send(PROMPT, "reviewer")
        self.assertEqual([at for at, msg in notices if "記録が見つかりません" in msg], [30])

    def test_safe_input_failure_retries_after_three_seconds_and_honors_stop(self):
        from relay import InputNotReady
        from unittest.mock import patch
        from types import SimpleNamespace
        for restore_failed in (False, True):
            result = {"ok": False, "error": "RETRY_INPUT: empty", "retry_input": True,
                      "restore_failed": restore_failed}
            adapter = self.adapter(None)
            with patch("relay.subprocess.run", return_value=SimpleNamespace(stdout=json.dumps(result), stderr="")):
                with self.assertRaises(RelayStopped if restore_failed else InputNotReady):
                    adapter.powershell({"action": "send"})
        adapter = self.adapter(None, bounded=True)
        original = adapter.call
        failures = [2]
        def call(request):
            if request["action"] == "send" and failures[0]:
                failures[0] -= 1
                raise InputNotReady("empty")
            return original(request)
        adapter.call = call
        delays = []
        def sleep(seconds):
            delays.append(seconds)
            self.elapsed += seconds
        adapter.sleep = sleep
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        self.assertEqual(delays[:2], [3, 3])
        self.assertEqual(sum(r["action"] == "send" for r in self.calls), 1)
        failures[0] = 1
        def stop(**kwargs):
            raise RelayStopped("user stop")
        with self.assertRaisesRegex(RelayStopped, "user stop"):
            adapter.send(PROMPT, "reviewer", should_stop=stop)
        # 手動送信の可能性がある応答では、以後は書き込みを禁じた確認だけを3秒ごとに行う。
        adapter = self.adapter(None)
        requests = []
        def pending(request):
            requests.append(request)
            if len(requests) == 1:
                raise InputNotReady("possibly sent", pending=True)
            if len(requests) == 2:
                raise InputNotReady("draft still present")
            return {"ok": True}
        adapter.call = pending
        adapter.request("send", text=PROMPT, nonce="n-1")
        self.assertEqual(self.elapsed, 6)
        self.assertFalse(requests[0].get("pending_only", False))
        self.assertTrue(all(r.get("pending_only") for r in requests[1:]))

    def test_chat_foreground_refresh_is_spaced_and_code_never_borrows(self):
        for kind in ("chat", "code"):
            with self.subTest(kind=kind):
                adapter = self.adapter(None, kind=kind, screen_text="running", idle_timeout=50)
                original = adapter.call
                foreground_at = []
                def call(request):
                    if request.get("foreground"):
                        foreground_at.append(self.elapsed)
                    return original(request)
                adapter.call = call
                with self.assertRaises(RelayStopped):
                    adapter.send(PROMPT, "planner")
                self.assertEqual(foreground_at, [16, 32, 48] if kind == "chat" else [])
                self.assertEqual(sum(r["action"] == "send" for r in self.calls), 1)

    def adapter(self, reader, screen_text=REPLY, bounded=False, **options):
        self.elapsed, self.calls = 0, []

        def call(request):
            self.calls.append(request)
            return {"ok": True, "text": screen_text, "bounded": bounded}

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

    def test_screen_waits_for_late_record_even_after_initial_search(self):
        owner = self
        class Reader:
            path, progress = None, 0
            def poll(self):
                if owner.elapsed >= 32:
                    self.path = "session"
                    return "保存済み " + REPLY
        adapter = self.adapter(Reader(), records_timeout=30, idle_timeout=90)
        self.assertEqual(adapter.send(PROMPT, "reviewer"), "保存済み " + REPLY)
        self.assertEqual(sum(r["action"] == "send" for r in self.calls), 1)
        self.assertGreater(self.elapsed, 30)
        self.assertTrue(any(r["action"] == "read" for r in self.calls))

    def test_chat_waits_for_boundary_even_after_writing_disappears(self):
        adapter = self.adapter(None, kind="chat", idle_timeout=20)
        original = adapter.call
        def read(request):
            screen = original(request)
            if self.elapsed <= 2:
                screen["writing"] = True
            if self.elapsed >= 12:
                screen.update(bounded=True, text="確定 " + REPLY)
            return screen
        adapter.call = read
        self.assertEqual(adapter.send(PROMPT, "planner"), "確定 " + REPLY)
        with self.assertRaisesRegex(RelayStopped, "境界"):
            self.adapter(None, kind="chat", idle_timeout=10).send(PROMPT, "planner")
        self.assertEqual(sum(r["action"] == "send" for r in self.calls), 1)

    def test_chat_never_reads_records_and_stop_is_checked(self):
        class Reader:
            def poll(self):
                raise AssertionError("chat must not read code records")
        self.assertEqual(self.adapter(Reader(), kind="chat", bounded=True).send(PROMPT, "planner"), REPLY)
        adapter = self.adapter(Reader())
        def stop(**kwargs):
            raise RelayStopped("一時停止")
        with self.assertRaisesRegex(RelayStopped, "一時停止"):
            adapter.send(PROMPT, "reviewer", should_stop=stop)

    def test_locked_screen_does_not_block_record_completion(self):
        from relay import UserBusy
        owner = self
        class Reader:
            path, progress = "session", 0
            def poll(self):
                return REPLY if owner.elapsed >= 4 else None
        adapter = self.adapter(Reader())
        original = adapter.call
        def locked(request):
            if request["action"] == "read":
                raise UserBusy("locked")
            return original(request)
        adapter.call = locked
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        self.assertEqual(self.elapsed, 4)

    def test_locked_screen_without_records_obeys_idle_limit(self):
        from relay import UserBusy
        adapter = self.adapter(None, idle_timeout=6)
        original = adapter.call
        def locked(request):
            if request["action"] == "read":
                raise UserBusy("locked")
            return original(request)
        adapter.call = locked
        with self.assertRaisesRegex(RelayStopped, "変わらず"):
            adapter.send(PROMPT, "reviewer")
        self.assertEqual(self.elapsed, 6)

    def test_pre_send_busy_does_not_consume_record_search_deadline(self):
        from relay import UserBusy
        owner = self
        class Reader:
            path, progress = None, 0
            def poll(self):
                if owner.elapsed >= 39:
                    self.path = "session"
                    return REPLY
                return None
        adapter = self.adapter(Reader(), records_timeout=4, idle_timeout=60, screen_text="running")
        original = adapter.call
        def busy(request):
            if request["action"] == "send" and owner.elapsed < 35:
                raise UserBusy("busy")
            return original(request)
        adapter.call = busy
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        self.assertEqual(self.elapsed, 39)

    def test_found_record_without_completion_obeys_idle_limit(self):
        class Reader:
            path, progress = "session", 0
            def poll(self):
                return None
        with self.assertRaisesRegex(RelayStopped, "変わらず"):
            self.adapter(Reader(), screen_text="実行中", idle_timeout=6).send(PROMPT, "reviewer")

    def test_record_can_win_after_screen_reads_have_started(self):
        owner = self
        class Reader:
            path, progress = None, 0
            def poll(self):
                if owner.elapsed >= 4:
                    self.path, self.progress = "session", 1
                    return REPLY
                return None
        adapter = self.adapter(Reader(), screen_text="実行中")
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        self.assertEqual([r["action"] for r in self.calls], ["send", "read"])
        self.assertEqual(self.elapsed, 4)

    def test_missing_record_search_slows_after_deadline_but_screen_continues(self):
        owner, polls = self, []
        class Reader:
            path, progress = None, 0
            def poll(self):
                polls.append(owner.elapsed)
                return None
        adapter = self.adapter(Reader(), screen_text="実行中", records_timeout=4, idle_timeout=12)
        with self.assertRaisesRegex(RelayStopped, "記録が見つかりません"):
            adapter.send(PROMPT, "reviewer")
        self.assertEqual(polls, [2, 4, 8, 12])
        self.assertGreater(sum(r["action"] == "read" for r in self.calls), 2)
        self.assertEqual(sum(r["action"] == "send" for r in self.calls), 1)

    def test_found_record_pending_completion_blocks_even_bounded_screen(self):
        class Reader:
            path, progress = "session", 0
            def poll(self):
                self.progress += 1
                if self.progress == 6:
                    return "保存済み " + REPLY
        adapter = self.adapter(Reader(), bounded=True, idle_timeout=8)
        self.assertEqual(adapter.send(PROMPT, "reviewer"), "保存済み " + REPLY)
        self.assertEqual(self.elapsed, 12)

    def test_stalled_record_never_accepts_screen_marker(self):
        class Reader:
            path, progress = "session", 0
            def poll(self):
                return None
        adapter = self.adapter(Reader(), idle_timeout=10)
        original = adapter.call
        def read(request):
            screen = original(request)
            if self.elapsed >= 8:
                screen["text"] = f"経過 {min(self.elapsed, 16)} " + REPLY
            return screen
        adapter.call = read
        with self.assertRaisesRegex(RelayStopped, "記録.*完了"):
            adapter.send(PROMPT, "reviewer")
        self.assertEqual(self.elapsed, 10)
        self.assertEqual(sum(r["action"] == "send" for r in self.calls), 1)

    def test_user_busy_waits_and_retries_without_sending_twice(self):
        from relay import UserBusy
        self.elapsed, calls, busy = 0, [], [2]

        def call(request):
            calls.append(request["action"])
            if request["action"] == "send" and busy[0]:
                busy[0] -= 1
                raise UserBusy("利用者が操作中")
            return {"ok": True, "text": REPLY, "bounded": True}

        def sleep(seconds):
            self.elapsed += seconds
        adapter = AppAdapter(CODEX, "会話", call=call, sleep=sleep, clock=lambda: self.elapsed,
                             records_factory=lambda *args: None)
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        self.assertEqual(calls.count("send"), 3)       # BUSY の間は何も送っていないので、やり直す

        def always_busy(request):
            raise UserBusy("x")
        stopped = AppAdapter(CODEX, "会話", call=always_busy, sleep=lambda s: None, clock=lambda: 0,
                             idle_timeout=10, records_factory=lambda *a: None)
        with self.assertRaisesRegex(RelayStopped, "待ちました"):
            stopped.send(PROMPT, "reviewer")

    def test_launch_flag_only_on_send_and_wait_counts_screen_time(self):
        from relay import UserBusy
        self.elapsed, requests, busy = 0, [], [2]

        def call(request):
            requests.append(dict(request))
            if request["action"] == "send" and busy[0]:
                busy[0] -= 1
                raise UserBusy("アプリを起動しました")
            return {"ok": True, "text": REPLY, "bounded": True}

        def sleep(seconds):
            self.elapsed += seconds
        adapter = AppAdapter(CODEX, "会話", call=call, sleep=sleep, clock=lambda: self.elapsed,
                             records_factory=lambda *args: None, launch=True)
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        sends = [r for r in requests if r["action"] == "send"]
        self.assertEqual(len(sends), 3)
        self.assertTrue(all(r.get("launch") is True for r in sends))
        self.assertFalse(any("launch" in r for r in requests if r["action"] != "send"))
        # 既定では送らない（中継の既存の行き先は起動しない）。
        requests.clear()
        AppAdapter(CODEX, "会話", call=call, sleep=sleep, clock=lambda: self.elapsed,
                   records_factory=lambda *args: None).send(PROMPT, "reviewer")
        self.assertFalse(any("launch" in r for r in requests))

        # 画面側の1回が長い（起動待ち30秒）ときも、待機の上限は実時間で効く。
        attempts = []

        def slow_busy(request):
            attempts.append(1)
            self.elapsed += 30
            raise UserBusy("アプリを起動しました")
        self.elapsed = 0
        slow = AppAdapter(CODEX, "会話", call=slow_busy, sleep=sleep, clock=lambda: self.elapsed,
                          idle_timeout=100, records_factory=lambda *a: None, launch=True)
        with self.assertRaisesRegex(RelayStopped, "待ちました"):
            slow.send(PROMPT, "reviewer")
        self.assertLessEqual(len(attempts), 3)

    def test_launch_happens_at_most_once_per_send_and_never_while_pending(self):
        from relay import InputNotReady, UserBusy, UserStop
        self.elapsed, requests = 0, []
        script = ["launched", "busy", "busy", "pending", "busy", None]

        def call(request):
            requests.append(dict(request))
            step = script.pop(0) if request["action"] == "send" and script else None
            if step == "launched":
                error = UserBusy("アプリを起動しました")
                error.launched = True
                raise error
            if step == "busy":
                raise UserBusy("窓の表示を待っています")
            if step == "pending":
                raise InputNotReady("反映待ち", pending=True)
            return {"ok": True, "text": REPLY, "bounded": True}

        def sleep(seconds):
            self.elapsed += seconds
        adapter = AppAdapter(CODEX, "会話", call=call, sleep=sleep, clock=lambda: self.elapsed,
                             records_factory=lambda *a: None, launch=True)
        self.assertEqual(adapter.send(PROMPT, "reviewer"), REPLY)
        sends = [r for r in requests if r["action"] == "send"]
        self.assertEqual([bool(r.get("launch")) for r in sends], [True, False, False, False, False, False])
        self.assertEqual([bool(r.get("launch_wait")) for r in sends], [False, True, True, True, False, False])
        self.assertEqual([bool(r.get("pending_only")) for r in sends], [False] * 4 + [True, True])

        # 起動待ちの sleep の後、送り直す前に停止要求を確かめる（停止なら送らない）。
        requests.clear()
        stops = []

        def stop(waiting=False):
            stops.append(waiting)
            if len(stops) == 2:  # sleep の後の確認
                raise UserStop("一時停止")

        def launched_once(request):
            requests.append(dict(request))
            error = UserBusy("アプリを起動しました")
            error.launched = True
            raise error
        stopped = AppAdapter(CODEX, "会話", call=launched_once, sleep=sleep, clock=lambda: self.elapsed,
                             records_factory=lambda *a: None, launch=True)
        with self.assertRaises(UserStop):
            stopped.send(PROMPT, "reviewer", should_stop=stop)
        self.assertEqual(len(requests), 1)

    def test_screen_reports_launch_to_adapter(self):
        from unittest import mock
        from relay import UserBusy
        adapter = AppAdapter(CODEX, "会話", records_factory=lambda *a: None)
        output = '{"ok": false, "error": "BUSY: アプリを起動しました", "launched": true}'
        with mock.patch("relay.subprocess.run", return_value=subprocess.CompletedProcess([], 0, output, "")):
            with self.assertRaises(UserBusy) as caught:
                adapter.powershell({"action": "send"})
        self.assertTrue(caught.exception.launched)
        with mock.patch("relay.subprocess.run", return_value=subprocess.CompletedProcess(
                [], 0, '{"ok": false, "error": "BUSY: 操作中"}', "")):
            with self.assertRaises(UserBusy) as caught:
                adapter.powershell({"action": "send"})
        self.assertFalse(caught.exception.launched)

    def test_second_send_verifies_previous_relay_id_and_restore_failure_is_reported(self):
        import contextlib
        import io
        self.elapsed, requests = 0, []

        def call(request):
            requests.append(dict(request))
            result = {"ok": True, "bounded": True, "text": REPLY.replace("n-1", request.get("nonce") or "n-1")}
            if request["action"] == "send":
                result["restore_failed"] = True
            return result

        def sleep(seconds):
            self.elapsed += seconds
        adapter = AppAdapter(CODEX, "会話", call=call, sleep=sleep, clock=lambda: self.elapsed,
                             records_factory=lambda *args: None)
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            adapter.send(PROMPT, "reviewer")
        sends = [r for r in requests if r["action"] == "send"]
        self.assertIsNone(sends[0]["verify"])                    # 初めての送信は確かめる relay-id がない
        self.assertIn("戻せませんでした", err.getvalue())         # 窓を戻せなかったことを知らせる
        self.assertEqual(len(sends), 1)                          # 戻せなくても再送しない
        second = PROMPT.replace("n-1", "n-2")
        with contextlib.redirect_stderr(io.StringIO()):
            try:
                adapter.send(second, "reviewer")
            except RelayStopped:
                pass
        sends = [r for r in requests if r["action"] == "send"]
        self.assertEqual(sends[1]["verify"], "n-1")             # 2回目は、前に送った relay-id で会話を確かめる

    def test_error_with_restore_failure_reports_both(self):
        from unittest import mock
        import relay as relay_module
        adapter = AppAdapter(CODEX, "会話", records_factory=lambda *a: None)
        done = subprocess.CompletedProcess([], 0, '{"ok": false, "error": "照合できません", "restore_failed": true}', "")
        with mock.patch.object(relay_module.subprocess, "run", return_value=done):
            with self.assertRaisesRegex(RelayStopped, "照合できません.*戻せませんでした"):
                adapter.powershell({"action": "send"})

    def test_busy_with_restore_failure_stops_without_retrying(self):
        from unittest import mock
        import relay as relay_module
        for action in ("send", "read"):
            with self.subTest(action=action):
                sleeps = []
                adapter = AppAdapter(CODEX, "会話", idle_timeout=5, sleep=sleeps.append,
                                     records_factory=lambda *a: None)
                done = subprocess.CompletedProcess([], 0,
                    '{"ok": false, "error": "BUSY: 利用者が操作中", "restore_failed": true}', "")
                with mock.patch.object(relay_module.subprocess, "run", return_value=done) as run:
                    with self.assertRaisesRegex(RelayStopped, "戻せませんでした"):
                        adapter.request(action)
                self.assertEqual(run.call_count, 1)
                self.assertEqual(sleeps, [])

    def test_found_record_does_not_refresh_hidden_window(self):
        class Reader:
            path, progress = "session", 0
            def poll(self):
                return None
        adapter = self.adapter(Reader(), screen_text="実行中", idle_timeout=40, refresh_after=4)
        with self.assertRaises(RelayStopped):
            adapter.send(PROMPT, "reviewer")
        self.assertFalse(any(r.get("refresh") for r in self.calls if r["action"] == "read"))


class PowerShellContractTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which("powershell.exe"), "Windows PowerShell is required")
    def test_refresh_and_input_settling_with_fake_objects(self):
        # 入力の判定・安定待ち・再読込だけを抽出。本体スクリプト・実機・Win32には触れない。
        source = Path(__file__).with_name("uia_relay.ps1").read_text(encoding="utf-8-sig")
        helpers = source[source.index("    function Wait-StableInput"):source.index("    $inputs = Find-Input\n", source.index("    function Wait-StableInput"))]
        start = source.index("    function Test-Draft")
        helpers += source[start:source.index("\n    }", start) + 6]
        harness = r'''
$req=[pscustomobject]@{app='gemini'}
if ((Test-Draft 'Gemini に相談' $null) -or -not (Test-Draft 'user draft' $null)) {throw 'Gemini draft detection'}
$req.app='claude'
Add-Type -TypeDefinition @'
namespace AiOrg { public static class Win {
    public static uint Idle=3000;
    public static uint IdleMilliseconds() { return Idle; }
}}
namespace System.Windows.Automation {
    public static class Automation { public static bool Compare(object a,object b) { return object.ReferenceEquals(a,b); } }
    public static class ValuePattern { public static string Pattern="value"; }
    public static class TextPattern { public static string Pattern="text"; }
}
'@
function Start-Sleep { param($Milliseconds) $script:sleeps++ }
function Find-Input {
    if ($mode -eq 'restore' -and $script:sleeps -ge 1) { $new.Value.Current.Value='user draft' }
    $box = if ($mode -eq 'unstable' -and $script:sleeps % 2 -eq 0) {$old}
           elseif ($script:sleeps -lt 1) {$old} else {$new}
    return , @($box)
}
function Get-Pattern($element,$pattern) {
    if ($pattern -eq 'value') { return $element.Value }
    return $freshPattern
}
foreach ($mode in @('replace','restore','unstable')) {
    $old=[pscustomobject]@{Current=[pscustomobject]@{Name='prompt'}; Value=[pscustomobject]@{Current=[pscustomobject]@{Value=''}}}
    $new=[pscustomobject]@{Current=[pscustomobject]@{Name='prompt'}; Value=[pscustomobject]@{Current=[pscustomobject]@{Value=''}}}
    $script:sleeps=0; $stopped=$false
    try { $ready=Wait-StableInput } catch {
        if ($_.Exception.Message -notmatch '書きかけ|安定しません') {throw}
        $stopped=$true
    }
    if ($mode -eq 'replace') {
        if ($stopped -or -not [object]::ReferenceEquals($ready[0],$new) -or $script:sleeps -lt 2) {throw 'did not wait for replacement to settle'}
    } elseif (-not $stopped) {throw "unsafe input accepted: $mode"}
}
$doc=New-Object PSObject
$req=[pscustomobject]@{kind='chat'}
$hwnd=[IntPtr]1
$range=New-Object PSObject
$range | Add-Member ScriptMethod GetText {param($length) return 'old'}
$textPattern=[pscustomobject]@{DocumentRange=$range}
$freshRange=New-Object PSObject
$freshRange | Add-Member ScriptMethod GetText {
    param($length)
    if ($script:front -ne 1) {throw 'read after restoring window'}
    if ($mode -eq 'read-error') {throw 'expected read error'}
    return 'fresh'
}
$freshPattern=[pscustomobject]@{DocumentRange=$freshRange}
function Find-Found { }
function Find-Matched {
    $target=if ($mode -eq 'wrong') {New-Object PSObject} else {$doc}
    return , @(, @($target,'window'))
}
function Enter-Foreground {param($h,[switch]$Immediate) if (-not $Immediate) {throw 'must not wait'}; $script:front=1; $script:enters++}
function Exit-Foreground {$script:front=0; $script:exits++}
foreach ($mode in @('idle','busy','code','wrong','read-error')) {
    $script:enters=0; $script:exits=0; $script:front=0
    [AiOrg.Win]::Idle=if ($mode -eq 'busy') {0} else {3000}
    $req.kind=if ($mode -eq 'code') {'code'} else {'chat'}
    $stopped=$false
    try {$text=Read-ReplyText $true} catch {
        if ($_.Exception.Message -notmatch '会話が変わり|expected read error') {throw}
        $stopped=$true
    }
    $borrow=@('idle','wrong','read-error') -contains $mode
    $want=if ($borrow) {1} else {0}
    if ($script:enters -ne $want -or $script:exits -ne $want -or $script:front -ne 0) {throw "borrow/restore mismatch: $mode"}
    if ($stopped -ne (@('wrong','read-error') -contains $mode)) {throw "unexpected read result: $mode"}
    if (-not $stopped -and $text -cne $(if ($borrow) {'fresh'} else {'old'})) {throw "wrong text: $mode"}
}
'''
        with TemporaryDirectory() as temp:
            path = Path(temp) / "settle-refresh-test.ps1"
            path.write_text("$ErrorActionPreference='Stop'\n" + helpers + harness, encoding="utf-8-sig")
            result = subprocess.run(["powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", str(path)],
                                    capture_output=True, encoding="mbcs", errors="replace", timeout=20,
                                    creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
        self.assertEqual(result.returncode, 0, result.stderr)

    @unittest.skipUnless(shutil.which("powershell.exe"), "Windows PowerShell is required")
    def test_single_write_with_user_input_and_delayed_readback(self):
        # 本体の送信ブロックを偽オブジェクトで実行。Win32・実機アプリは使わない。
        source = Path(__file__).with_name("uia_relay.ps1").read_text(encoding="utf-8-sig")
        block = source[source.index("    # 一度だけ書き込む。"):source.index("    Restore-UserWindow\n    Out-Result @{ ok = $true; conversation = $doc.Current.Name; restore_failed")]
        harness = r'''
Add-Type -TypeDefinition @'
namespace AiOrg { public static class Win {
    public static uint Tick = 10;
    public static uint LastInputTick() { return Tick; }
}}
namespace System.Windows.Automation { public static class Automation {
    public static bool Compare(object a, object b) { return object.ReferenceEquals(a,b); }
}}
'@
function Start-Sleep { param($Milliseconds) }
function Confirm-Target { }
function Find-SendButton { return , @($button, $button) }
$req = [pscustomobject]@{text='relay-id: test'; nonce='test'}
$nonce = 'test'
$script:sendInputTick = 10
foreach ($mode in @('normal','mouse-move','manual-send','edit','empty','before-write')) {
    [AiOrg.Win]::Tick = 10
    $script:writes = 0; $script:invokes = 0
    $boxValue = [pscustomobject]@{Current=[pscustomobject]@{Value=''}}
    $boxValue | Add-Member ScriptMethod SetValue {
        param($text)
        $script:writes++
        $this.Current.Value = $text
        if ($mode -eq 'manual-send') { $this.Current.Value=''; [AiOrg.Win]::Tick=11 }
        if ($mode -eq 'edit') { $this.Current.Value+='x'; [AiOrg.Win]::Tick=11 }
        if ($mode -eq 'empty') { $this.Current.Value='' }
        if ($mode -eq 'mouse-move') { [AiOrg.Win]::Tick=11 }
    }
    $button = New-Object PSObject
    $button | Add-Member ScriptMethod Invoke {
        $script:invokes++; $boxValue.Current.Value=''
    }
    if ($mode -eq 'before-write') { [AiOrg.Win]::Tick=11 }
    $stopped = $false
    try { & ([scriptblock]::Create($block)) } catch {
        if ($_.Exception.Message -notmatch 'BUSY:|利用者の入力|SetValue の結果') { throw }
        $stopped = $true
    }
    $wantWrites = if ($mode -eq 'before-write') {0} else {1}
    # マウスの移動など、入力欄に影響しない入力では止めずに1回だけ送る。
    $sends = @('normal','mouse-move') -contains $mode
    $wantInvokes = if ($sends) {1} else {0}
    if ($script:writes -ne $wantWrites -or $script:invokes -ne $wantInvokes -or $stopped -ne (-not $sends)) {
        throw "Unexpected $mode writes=$script:writes invokes=$script:invokes stopped=$stopped"
    }
}
'''
        with TemporaryDirectory() as temp:
            path = Path(temp) / "single-write-test.ps1"
            path.write_text("$ErrorActionPreference='Stop'\n$block = @'\n" + block + "\n'@\n" + harness, encoding="utf-8-sig")
            result = subprocess.run(["powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", str(path)],
                                    capture_output=True, encoding="mbcs", errors="replace", timeout=20,
                                    creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_no_focus_keys_or_clipboard_fallback(self):
        source = Path(__file__).with_name("uia_relay.ps1").read_text(encoding="utf-8-sig")
        # 送信・入力には、フォーカス・キー・クリップボードを使わない。
        for forbidden in ("SetFocus(", "SendWait(", "Clipboard]"):
            self.assertNotIn(forbidden, source)
        # 窓を前面にする Set-Front は、利用者が触っていないこと（Wait-Idle）を確かめる Enter-Foreground と、
        # 元の窓に戻す Exit-Foreground からだけ呼ぶ。
        enter = source[source.index("function Enter-Foreground"):source.index("function Exit-Foreground")]
        self.assertLess(enter.index("Wait-Idle"), enter.index("Set-Front"))
        exit_start = source.index("function Exit-Foreground")
        exit_body = source[exit_start:source.index("$req = ", exit_start)]
        restore = source[source.index("function Restore-UserWindow"):]
        restore = restore[:restore.index("\n    }\n") if "\n    }\n" in restore else restore.index("\r\n    }\r\n")]
        callers = [line.strip() for line in source.splitlines()
                   if "Set-Front " in line and not line.strip().startswith("function Set-Front")]
        restore_window = source[source.index("function Restore-Window"):source.index("function Exit-Foreground")]
        allowed = [line.strip() for line in (enter + exit_body + restore + restore_window).splitlines() if "Set-Front " in line]
        self.assertTrue(allowed)
        self.assertEqual(sorted(set(callers)), sorted(set(allowed)))
        # 送る操作は、利用者が触っていないときに始める（書き込みでアプリが前面に出るため）。
        self.assertIn("if ($req.action -eq 'send') { Wait-Idle;", source)

    def test_review_safeguards_are_in_place(self):
        source = Path(__file__).with_name("uia_relay.ps1").read_text(encoding="utf-8-sig").replace("\r\n", "\n")
        # SetValue は一回だけ。手動送信で空になっても書き直さない。
        self.assertEqual(source.count('$boxValue.SetValue([string]$req.text)'), 1)
        self.assertIn('Confirm-NoUserInput\n    # Invoke は1回だけ。', source)
        # 同じ題名が複数あるとき、見えている項目に絞るのは、前に送った relay-id で確かめられるときだけ。
        narrow = source[source.index("if ($list.Count -gt 1"):]
        self.assertTrue(narrow.startswith("if ($list.Count -gt 1 -and $req.verify)"))
        self.assertIn('Contains("relay-id: $($req.verify)")', source)
        # 会話を開き直す分岐（読むときも通る）は、モードの切り替え・サイドバーの Invoke の前に、利用者が触っていないのを待つ。
        reopen = source[source.index("} elseif ($matched.Count -eq 0 -and $req.switch -and $title) {"):]
        self.assertLess(reopen.index("Wait-Idle"), reopen.index("Set-Mode"))
        self.assertLess(reopen.index("Wait-Idle"), reopen.index("Invoke-Element"))
        # すでに表示されている会話も、題名が1つに決まらなければ relay-id で確かめる（止まった後の再実行で別の会話に送らない）。
        displayed = source[source.index("$sameTitle = Find-Entries"):]
        self.assertLess(displayed.index("if ($sameTitle.Count -ne 1)"), displayed.index("送っていません"))
        self.assertLess(source.index("$sameTitle = Find-Entries"), source.index("$boxValue.SetValue([string]$req.text)"))
        # 利用者の窓に戻せたときだけ、戻し先を消す。
        restore = source[source.index("function Restore-UserWindow"):]
        restore = restore[:restore.index("\n    }\n")]
        self.assertLess(restore.index("if (-not $ok) { return }"), restore.index("$script:userWindow = [IntPtr]::Zero"))

    @unittest.skipUnless(shutil.which("powershell.exe"), "Windows PowerShell parser is required")
    def test_displayed_conversation_guard_with_real_powershell_arrays(self):
        # 本体の当該ガードだけを抽出。アプリ・Win32・UIA の実オブジェクトには触れない。
        source = Path(__file__).with_name("uia_relay.ps1").read_text(encoding="utf-8-sig")
        start = source.index("    if ($req.action -eq 'send' -and $title -and $req.verify")
        guard = source[start:source.index("    if ($matched.Count -ne 1)", start)]
        harness = r'''
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
function Find-Entries {
    $list = @()
    for ($i=0; $i -lt $script:count; $i++) { $list += $i }
    return , $list
}
$range = New-Object PSObject
$range | Add-Member ScriptMethod GetText { param($length) return $script:screenText }
$fakePattern = [pscustomobject]@{ DocumentRange=$range }
function Get-Pattern($element, $pattern) { return $fakePattern }
$req = [pscustomobject]@{ action='send'; verify='prior-request' }
$title = 'conversation'
$script:mustVerify = $false
$matched = , @([pscustomobject]@{}, [pscustomobject]@{})
$guard = [scriptblock]::Create($guardSource)
foreach ($case in @(
    @{ count=0; text='wrong conversation'; stop=$true },
    @{ count=2; text='wrong conversation'; stop=$true },
    @{ count=1; text='wrong conversation'; stop=$false },
    @{ count=0; text='relay-id: prior-request'; stop=$false },
    @{ count=2; text='relay-id: prior-request'; stop=$false }
)) {
    $script:count = $case.count
    $script:screenText = $case.text
    $stopped = $false
    try { & $guard } catch {
        if (-not $_.Exception.Message.Contains('送っていません')) { throw }
        $stopped = $true
    }
    if ($stopped -ne $case.stop) {
        throw "Guard result mismatch: count=$($case.count), stopped=$stopped"
    }
}
'''
        with TemporaryDirectory() as temp:
            path = Path(temp) / "guard-test.ps1"
            path.write_text("$ErrorActionPreference='Stop'\n$guardSource = @'\n" + guard + "\n'@\n" + harness,
                            encoding="utf-8-sig")
            result = subprocess.run(["powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", str(path)],
                                    capture_output=True, text=True, timeout=15,
                                    creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
        self.assertEqual(result.returncode, 0, result.stderr)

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
