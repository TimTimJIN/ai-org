"""relay 拡張のテスト。AI とアプリの画面は偽物に置き換える（実際には送らない）。"""
import json
import os
from contextlib import redirect_stderr, redirect_stdout
import io
from pathlib import Path
import re
import subprocess
import sys
from tempfile import TemporaryDirectory
import unittest
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE.parent.parent / "hub"))

import relay  # noqa: E402
from relay import (APPROVED, BLOCKED, CHANGES, READY, REVIEW_ALL, AppAdapter, CliAdapter, Relay,  # noqa: E402
                   RelayStopped, last_marker)
from case_editing import CaseEditing  # noqa: E402
from case_guide import CLAUDE, CODEX  # noqa: E402
from workspace_hub import CaseStore  # noqa: E402


class FakeAI:
    """決めた順に返答する。受け取った文を記録する。"""

    def __init__(self, side, replies, on_send=None):
        self.side, self.replies, self.received, self.on_send = side, list(replies), [], on_send

    def describe(self):
        return f"{self.side}（テスト）"

    def send(self, prompt, role, should_stop=None):
        self.received.append((role, prompt))
        if self.on_send:
            self.on_send(self)
        return self.replies.pop(0)


class Screen(io.StringIO):
    def reconfigure(self, **_values):
        """main は標準出力の文字コードを変える。"""


class Clock:
    def __init__(self):
        self.value = 0.0

    def __call__(self):
        return self.value


class RelayTests(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.store = CaseStore(self.root / "data" / "cases")
        self.case_id = self.store.create("中継", "目的", plan="claude-implements")["id"]
        self.clock = Clock()

    def relay(self, claude, codex, **options):
        return Relay(self.store, self.case_id, self.root, {CLAUDE: claude, CODEX: codex}, clock=self.clock,
                     stamp="run1", head=lambda: "base123", **options)

    def test_review_names_everything_at_once(self):
        claude = FakeAI(CLAUDE, [f"した\nRELAY: {READY}", f"直した\nRELAY: {READY}"])
        codex = FakeAI(CODEX, [f"ここが違う\nRELAY: {CHANGES}", f"よい\nRELAY: {APPROVED}"])
        self.relay(claude, codex, plan_first=False).run("機能を足す")
        self.assertEqual((len(claude.received), len(codex.received)), (2, 2))
        for role, prompt in claude.received + codex.received:
            review = role == "reviewer"
            self.assertEqual(REVIEW_ALL in prompt, review)
            self.assertEqual("字数と件数の上限はない" in prompt, review)
            self.assertEqual("500字以内" in prompt, not review)
        self.assertIn("同じ種類の穴", claude.received[1][1])

    def test_native_relay_has_the_same_words(self):
        text = (Path(__file__).parents[2] / "native/extensions/relay/prompts_windows.go").read_text(encoding="utf-8")
        words = "".join(re.findall(r'"([^"]*)"', text.split("const reviewAll = ")[1].split("\n\n")[0]))
        self.assertEqual(words, REVIEW_ALL)
        for name, value in (("countRule", relay.COUNT_RULE), ("recheck", relay.RECHECK)):
            self.assertEqual(re.search(rf'\b{name}\s+= "([^"]*)"', text)[1], value)

    def test_saved_report_ends_with_the_marker_of_the_reply(self):
        # 報告ファイルの途中の引用は印に数えず、最後の印が画面と違えば画面の印に置き換える。
        for saved, body in ((f"例：\nRELAY: {APPROVED}\n全文", f"例：\nRELAY: {APPROVED}\n全文"),
                            (f"全文\nRELAY: {BLOCKED}", "全文"), (f"全文\nRELAY: {READY}", "全文"), ("全文", "全文")):
            claude = FakeAI(CLAUDE, [f"画面の一部\nRELAY: {READY}"])
            run = self.relay(claude, FakeAI(CODEX, []))
            run.run_dir.mkdir(parents=True, exist_ok=True)

            def save(_ai, run=run, saved=saved):
                nonce = re.search(r"relay-id: (\S+)\s*$", claude.received[-1][1])[1]
                (run.run_dir / f"{nonce}.md").write_text(saved, encoding="utf-8")
            claude.on_send = save
            reply, marker = run.ask("claude-code", "implementer", "実装して")
            self.assertEqual((reply.rstrip(), marker), (body, READY))

    # レビューから始める ------------------------------------------------------
    def review_first(self, claude, codex, **options):
        options.setdefault("check_base", lambda: None)  # start1 は実在しない。
        run = self.relay(claude, codex, review_from="start1", report="元の報告", **options)
        out = io.StringIO()
        try:
            with redirect_stdout(out):
                run.run()
        finally:
            self.screen = out.getvalue()
            self.kinds = [json.loads(line) for line in (run.run_dir / "events.jsonl").read_text(encoding="utf-8").splitlines()]
            self.assertFalse((run.relay_dir / "RUNNING").exists())
        return run

    def test_review_first_approved_at_once(self):
        claude, codex = FakeAI(CLAUDE, []), FakeAI(CODEX, [f"長い返答の本文\n指摘の件数: 0\nRELAY: {APPROVED}"])
        self.review_first(claude, codex)
        (role, prompt), = codex.received
        self.assertEqual((role, claude.received), ("reviewer", []))
        for text in ("元の報告", "git diff start1..HEAD", REVIEW_ALL, relay.COUNT_RULE):
            self.assertIn(text, prompt)
        self.assertNotIn(relay.RECHECK, prompt)
        self.assertEqual(self.store.roles(self.case_id)["plan"], "codex-implements")  # 指定がなければ入れ替える
        self.assertEqual(self.screen, "[ai-org relay] レビュー（Codex）：APPROVED　指摘の件数：0\n")
        self.assertEqual([(e["marker"], e["findings"]) for e in self.kinds if e["kind"] == "review"], [(APPROVED, 0)])
        self.assertIn("長い返答の本文", str(self.kinds))

    def test_review_first_fixes_in_new_conversations(self):
        class Talk(FakeAI):
            renewed = 0

            def new_conversation(self):
                self.renewed += 1
        # 相談の提案を断って聞き直すときは、編集権を持ったままなので同じ会話を続ける。
        claude = Talk(CLAUDE, ["質問\nRELAY: CONSULT", f"直した\nRELAY: {READY}"])
        codex = Talk(CODEX, [f"ここが違う\n指摘の件数: ２\nRELAY: {CHANGES}", f"よい\nRELAY: {APPROVED}"])
        self.review_first(claude, codex, keep_roles=True)
        self.assertEqual((claude.renewed, codex.renewed, len(claude.received), len(codex.received)), (1, 2, 2, 2))
        fix, again, recheck = claude.received[0][1], claude.received[1][1], codex.received[1][1]
        for text in ("ここが違う", "元の報告", "git diff start1..HEAD", "担当は入れ替えない"):
            self.assertIn(text, fix)
        self.assertNotIn("担当を入れ替える", fix)
        self.assertIn("断られました", again)
        self.assertIn("ここが違う", again)
        self.assertNotIn("元の報告", again)
        for text in ("直した", "元の報告", "ここが違う", relay.RECHECK, "git diff start1..HEAD"):
            self.assertIn(text, recheck)
        self.assertEqual(self.store.roles(self.case_id)["plan"], "claude-implements")
        self.assertIn("レビュー（Codex）：CHANGES_REQUESTED　指摘の件数：2\n", self.screen)
        self.assertIn("APPROVED　指摘の件数：不明\n", self.screen)
        self.assertNotIn("ここが違う", self.screen)
        self.assertIn("担当は入れ替えずに", str(self.kinds))

    def test_review_first_keeps_every_limit(self):
        changes = f"b\nRELAY: {CHANGES}"
        claude, codex = FakeAI(CLAUDE, [f"a\nRELAY: {READY}"]), FakeAI(CODEX, [changes] * 2)
        with self.assertRaisesRegex(RelayStopped, "上限（2 回）"):
            self.review_first(claude, codex, max_reviews=2)
        self.assertEqual((len(claude.received), len(codex.received)), (1, 2))
        with self.assertRaisesRegex(RelayStopped, "累積入力"):
            self.review_first(FakeAI(CLAUDE, []), FakeAI(CODEX, []), max_input_chars=100)

        def later(_ai):
            self.clock.value += 10 * 60
        claude = FakeAI(CLAUDE, [])
        with self.assertRaises(relay.TimeLimit):
            self.review_first(claude, FakeAI(CODEX, [changes], on_send=later), max_minutes=5)
        for name in ("STOP", "PENDING", "RUNNING"):
            codex = FakeAI(CODEX, [])
            run = self.relay(claude, codex, review_from="start1", report="r")
            (run.relay_dir / name).touch()
            with self.assertRaises(RelayStopped):
                run.run()
            self.assertEqual(codex.received, [])
            (run.relay_dir / name).unlink()

        def pause(_ai):
            CaseEditing(self.store, self.case_id).request_pause()
        with self.assertRaisesRegex(relay.UserStop, "一時停止"):
            self.review_first(claude, FakeAI(CODEX, [changes], on_send=pause))
        self.assertEqual(claude.received, [])
        self.assertEqual(self.store.roles(self.case_id)["plan"], "claude-implements")

    def test_review_first_needs_a_free_case_and_both_inputs(self):
        for bad in ({"review_from": "x"}, {"report": "x"}, {"review_from": "x", "report": " "}):
            with self.assertRaisesRegex(RelayStopped, "両方"):
                self.relay(FakeAI(CLAUDE, []), FakeAI(CODEX, []), **bad)
        for args in (("依頼",), (None, 2)):
            with self.assertRaisesRegex(RelayStopped, "1ラウンド"):
                self.relay(FakeAI(CLAUDE, []), FakeAI(CODEX, []), review_from="x", report="r").run(*args)
        CaseEditing(self.store, self.case_id).acquire("別の会話")
        codex = FakeAI(CODEX, [])
        with self.assertRaisesRegex(RelayStopped, "別の会話"):
            self.review_first(FakeAI(CLAUDE, []), codex)
        self.assertEqual(codex.received, [])

    def test_review_first_checks_the_edit_right_before_every_new_conversation(self):
        def keep_claim(ai):
            CaseEditing(self.store, self.case_id).acquire(ai.side + " relay run1")
        # 修正担当が編集権を返さずに READY を返した。
        changes, ready = f"b\nRELAY: {CHANGES}", f"a\nRELAY: {READY}"
        claude, codex = FakeAI(CLAUDE, [ready], on_send=keep_claim), FakeAI(CODEX, [changes])
        with self.assertRaisesRegex(RelayStopped, "Claude Code relay run1 が編集権を持ったまま"):
            self.review_first(claude, codex)
        self.assertEqual((len(claude.received), len(codex.received)), (1, 1))

    def test_review_first_does_not_ask_the_fixer_while_somebody_holds_the_edit_right(self):
        def other(_ai):
            CaseEditing(self.store, self.case_id).acquire("別の会話")
        claude = FakeAI(CLAUDE, [])
        with self.assertRaisesRegex(RelayStopped, "別の会話 が編集権を持ったまま"):
            self.review_first(claude, FakeAI(CODEX, [f"b\nRELAY: {CHANGES}"], on_send=other))
        self.assertEqual(claude.received, [])

    def test_review_first_lets_a_declined_question_keep_the_edit_right(self):
        editing = CaseEditing(self.store, self.case_id)
        claims = []

        def work(ai):
            if len(ai.received) == 1:
                claims.append(editing.acquire("Claude Code relay run1"))
            else:
                editing.release(claims[0])
        claude = FakeAI(CLAUDE, ["質問\nRELAY: CONSULT", f"直した\nRELAY: {READY}"], on_send=work)
        codex = FakeAI(CODEX, [f"b\nRELAY: {CHANGES}", f"よい\nRELAY: {APPROVED}"])
        self.review_first(claude, codex, keep_roles=True)
        self.assertEqual((len(claude.received), len(codex.received)), (2, 2))

    def test_review_first_stops_when_a_conversation_cannot_go_on(self):
        class Lost(FakeAI):
            session = None

            def new_conversation(self):
                self.session = None
        changes, question = f"b\nRELAY: {CHANGES}", "質問\nRELAY: CONSULT"
        claude, codex = Lost(CLAUDE, [question]), FakeAI(CODEX, [changes])
        with self.assertRaisesRegex(RelayStopped, "会話ID"):
            self.review_first(claude, codex)
        self.assertEqual(len(claude.received), 1)
        codex = Lost(CODEX, [question])
        with self.assertRaisesRegex(RelayStopped, "会話ID"):
            self.review_first(FakeAI(CLAUDE, []), codex)
        self.assertEqual(len(codex.received), 1)

    def test_review_first_checks_the_changes_before_every_review(self):
        changes, ready, question = f"b\nRELAY: {CHANGES}", f"取り消した\nRELAY: {READY}", "質問\nRELAY: CONSULT"
        for claude, codex, fine in (([], [], 0), ([ready], [changes], 1), ([], [question], 1)):
            claude, codex, results = FakeAI(CLAUDE, claude), FakeAI(CODEX, codex), [None] * fine

            def check():
                if not results:
                    raise RelayStopped("変更がありません。")
                results.pop()
            with self.assertRaisesRegex(RelayStopped, "変更がありません"):
                self.review_first(claude, codex, check_base=check, keep_roles=True)
            self.assertEqual((claude.replies, codex.replies, len(codex.received)), ([], [], fine))

    def test_review_first_never_passes_on_an_empty_reply(self):
        marks = "指摘の件数: 2\n"
        for mark in (f"RELAY: {CHANGES}", f"\n \n**RELAY: {CHANGES}**", f"{marks}RELAY: {CHANGES}", f"{marks}\n`RELAY: {CHANGES}`",
                     f"```\nrelay-id: x\n```\n---\nRELAY: {CHANGES}", f"指摘の件数: **2**\nRELAY: {CHANGES}",
                     f"\u3000指摘の件数: 2\nRELAY: {CHANGES}", f"- 指摘の件数: 2\nRELAY: {CHANGES}"):
            claude, codex = FakeAI(CLAUDE, []), FakeAI(CODEX, [mark])
            with self.assertRaisesRegex(RelayStopped, "Codex の返答に指摘の本文がない"):
                self.review_first(claude, codex)
            self.assertEqual((claude.received, codex.replies), ([], []), mark)
        for mark in (f"RELAY: {READY}", f"\n**RELAY: {READY}**"):
            claude, codex = FakeAI(CLAUDE, [mark]), FakeAI(CODEX, [f"b\nRELAY: {CHANGES}"])
            with self.assertRaisesRegex(RelayStopped, "Claude Code の返答に報告の本文がない"):
                self.review_first(claude, codex)
            self.assertEqual((claude.replies, len(codex.received)), ([], 1), mark)
        # 短くても、中身があれば渡す。
        claude, codex = FakeAI(CLAUDE, [f"済\nRELAY: {READY}"]), FakeAI(CODEX, [f"a.py:3\nRELAY: {CHANGES}", f"RELAY: {APPROVED}"])
        self.review_first(claude, codex, keep_roles=True)
        self.assertEqual((len(claude.received), len(codex.received)), (1, 2))

    def test_requests_name_commands_that_exist(self):
        def commands(side):
            run = self.relay(FakeAI(CLAUDE, []), FakeAI(CODEX, []))
            other = CODEX if side == CLAUDE else CLAUDE
            return run.header(side, "implementer", other, 1) + run.work_steps(side, other)
        for side in (CLAUDE, CODEX):  # データフォルダーに作業コマンドがなければ、中継と同じ版のものを使う。
            text = commands(side)
            self.assertEqual(text.count((relay.HOME / "hub" / "ai_org.py").as_posix()), 3)
            self.assertNotIn(str(self.store.root.parent), text.replace(str(self.store.root), ""))
        self.assertTrue((relay.HOME / "hub" / "ai_org.py").is_file())
        (self.store.root.parent / "ai_org.exe").touch()
        path = (self.store.root.parent / "ai_org.exe").as_posix()
        for side in (CLAUDE, CODEX):
            text = commands(side)
            for command in ("status", "start", "finish"):
                self.assertRegex(text, re.escape(path) + f"'? {command} --case {self.case_id}")
            self.assertNotIn("ai_org.py", text)
        # Claude Code は Bash、Codex は PowerShell。
        self.assertEqual(relay.shell_command(CLAUDE, Path("C:/a b/it's.exe")), "'C:/a b/it'\\''s.exe'")
        self.assertEqual(relay.shell_command(CODEX, Path("C:/a b/it's.exe")), "& 'C:/a b/it''s.exe'")
        self.assertEqual(relay.shell_command(CODEX, Path("C:/AI駆動×AI駆動/a.exe")), "C:/AI駆動×AI駆動/a.exe")

    def test_kept_roles_still_need_the_returned_edit_right(self):
        ready, approved = f"実装\nRELAY: {READY}", f"よい\nRELAY: {APPROVED}"
        self.relay(FakeAI(CLAUDE, [ready]), FakeAI(CODEX, [approved]), keep_roles=True).run("x")
        self.assertEqual(self.store.roles(self.case_id)["plan"], "claude-implements")

        def keep_claim(ai):
            CaseEditing(self.store, self.case_id).acquire(ai.side)
        with self.assertRaisesRegex(RelayStopped, "持ったまま"):
            self.relay(FakeAI(CLAUDE, [ready], on_send=keep_claim), FakeAI(CODEX, [approved]), keep_roles=True).run("x")

    def test_findings(self):
        for text, count in (("指摘の件数: 3", 3), ("**指摘の件数：１２件**", 12), ("指摘の件数: 1\nx\n`指摘の件数: 0`", 0),
                            ("指摘の件数: <数>", None), ("本文に 指摘の件数: 3", None), ("", None)):
            self.assertEqual(relay.findings(text), count, text)

    # Go 版の TestRelayLines と同じ表。
    def test_lines_the_relay_asks_for(self):
        for text, count, body in (
                ("指摘の件数: **2**", 2, False),
                ("\u3000指摘の件数: 2", 2, False),
                ("- 指摘の件数: 2", 2, False),
                ("1. **指摘の件数**： `２` 件。", 2, False),
                ("## 指摘の件数 : 12件", 12, False),
                ("> * __指摘の件数:__ 2\\", 2, False),
                ("・指摘の件数：\u00a0２\u3000", 2, False),
                ("「指摘の件数: 2」", 2, False),
                ("| 指摘の件数: 2 |", 2, False),
                ("\u200b指摘の件数: 2\ufeff", 2, False),
                ("```text\n指摘の件数: 2\n```", 2, False),
                ("- RELAY: **CHANGES_REQUESTED** x-1", None, False),
                ("\u3000**RELAY:** CHANGES\\_REQUESTED `x-1`", None, False),
                ("「ＲＥＬＡＹ： CHANGES_REQUESTED」", None, False),
                ("1) RELAY: CHANGES_REQUESTED relay-id: x-1", None, False),
                ("- relay-id: **x-1**", None, False),
                ("\u3000relay\u2011id： `x-1`", None, False),
                ("**Relay-ID**: x-1", None, False),
                ("***\n- \n\u3000", None, False),
                ("指摘の件数: 2 a.py:3 が違う", None, True),
                ("指摘の件数: 2（a.py:3）", None, True),
                ("- 指摘の件数: 1/2", None, True),
                ("本文に 指摘の件数: 3", None, True),
                ("指摘の件数: 2\n- a.py:3", 2, True),
                ("- RELAY: CHANGES_REQUESTED x-1 a.py:3 が違う", None, True),
                ("relay-id: x-1 の扱いが違う", None, True),
                ("relay-id の扱いが違う", None, True),
                ("```a.py```", None, True),
                ("①", None, True),
                ("2件", None, True),
                ("RELAY: CHANGES_REQUESTED x-1 " + "-" * 3000, None, False), ("RELAY: CHANGES_REQUESTED " + "-" * 3000 + " 違う", None, True),
                ("relay-id: x-1 " * 300 + "違う", None, True),
                ("RELAY: CHANGES_REQUESTED x-1 (指摘の件数: 2)", None, False),
                ("指摘の件数: 2 / RELAY: CHANGES_REQUESTED x-1", None, False),
                ("relay-id: x-1、指摘の件数: 2件", None, False),
                ("RELAY: CHANGES_REQUESTED x-1 (指摘の件数: 2) a.py:3", None, True),
        ):
            for ending in (text, text.replace("\n", "\r\n")):
                self.assertEqual((relay.findings(ending), relay.has_body(ending)), (count, body), ending)

    # Go 版の TestOwnMark と同じ表。最後の行だけを見て、読めなければ前の行には戻らない。
    def test_review_first_takes_only_the_mark_for_its_request(self):
        for text, marker in (
                ("よい\nRELAY: APPROVED r-1", "APPROVED"),
                ("よい\n**RELAY: APPROVED `r-1`**\n\n", "APPROVED"),
                ("よい\nRELAY: APPROVED", "APPROVED"),
                ("よい\n`RELAY: APPROVED`", "APPROVED"),
                ("RELAY: APPROVED r-1\n追記", None),
                ("RELAY: APPROVED r-0\nRELAY: CHANGES_REQUESTED r-1", "CHANGES_REQUESTED"),
                ("RELAY: APPROVED r-1\nRELAY: CHANGES_REQUESTED", "CHANGES_REQUESTED"),
                ("RELAY: APPROVED r-1\nRELAY: の行を書いた", None),
                ("よい\nRELAY: APPROVED r-0", None),
                ("よい\nRELAY: APPROVED r-10", None),
                ("よい\nRELAY: APPROVED **r-0**", None),
                ("よい\n`RELAY: APPROVED` r-0", None),
                ("RELAY: BLOCKED r-1\nRELAY: APPROVED r-0", None),
                ("RELAY: APPROVED r-1\nRELAY: CHANGES_REQUESTED r-0\n追記", None),
                ("RELAY: APPROVED r-1\nRELAY: CHANGES_REQUESTED\n追記", None),
                ("RELAY: APPROVED r-1\n- RELAY: CHANGES_REQUESTED r-1", None),
                ("RELAY: APPROVED r-1\n\u3000RELAY: **CHANGES_REQUESTED** r-1", None),
                ("RELAY: APPROVED r-1\nRELAY: SOMETHING r-1", None),
                ("RELAY: APPROVED です", None),
                ("RELAY: APPROVED r-1 は例です。承認できません", None),
                ("RELAY: CHANGES_REQUESTED r-1 (指摘の件数: 2)", None),
                ("RELAY: APPROVED r-1_x", None),
                ("RELAY: APPROVED r-1。ただし a.py:3", None),
                ("RELAY: APPROVED r-1 は例です\nRELAY: CHANGES_REQUESTED r-1", "CHANGES_REQUESTED"),
                ("RELAY: APPROVED r-1\nRELAY: APPROVED r-1 は例です", None),
                ("RELAY: APPROVED r-1 ❌", None),
                ("「\nRELAY: APPROVED r-1」", "APPROVED"),
                ("> **RELAY: APPROVED `r-1`** \u3000", "APPROVED"),
                ("RELAY: APPROVED r-1。", "APPROVED"),
                ("RELAY: APPROVED r-1\\", "APPROVED"),
                ("> RELAY: APPROVED r-1\n修正が必要\n指摘の件数: 2 / RELAY: CHANGES_REQUESTED r-1", None),
                ("> RELAY: APPROVED r-1\n止まる\nRELAY: blocked r-1", None),
                ("RELAY: APPROVED r-1\nrelay: CHANGES_REQUESTED r-1", None),
                ("RELAY: APPROVED r-1\nRELAY CHANGES_REQUESTED r-1", None),
                ("RELAY: APPROVED r-1\n結果は RELAY: CHANGES_REQUESTED r-1", None),
                ("RELAY: APPROVED r-1\n指摘の件数: 2", None),
                ("RELAY: APPROVED r-1\n```", None),
                ("よい\n\u3000RELAY: APPROVED r-1", None),
                ("よい\nRELAY: APPROVED r-1\n \u3000\n\t\n", "APPROVED"),
                ("", None),
        ):
            for ending in (text, text.replace("\n", "\r\n")):
                self.assertEqual(relay.own_marker(ending, "r-1"), marker, ending)
        for old in (APPROVED, CHANGES):
            codex, claude = FakeAI(CODEX, [f"よい\nRELAY: {old} run-1-aaaaaa"]), FakeAI(CLAUDE, [])
            with self.assertRaisesRegex(RelayStopped, "Codex の返答に終わりの印"):
                self.review_first(claude, codex)
            self.assertEqual((claude.received, self.store.roles(self.case_id)["plan"]), ([], "claude-implements"))
        claude, codex = FakeAI(CLAUDE, [f"直した\nRELAY: {READY} run-1-aaaaaa"]), FakeAI(CODEX, [f"違う\nRELAY: {CHANGES}"])
        with self.assertRaisesRegex(RelayStopped, "Claude Code の返答に終わりの印"):
            self.review_first(claude, codex)

    # 通常の中継も、最後の行の印に別の依頼の relay-id が付いていれば受け取らない（Go 版の TestClosing と同じ例）。
    def test_normal_final_only(self):
        for tail in ("追記", "RELAY: UNKNOWN", "RELAY: BLOCKED other", "RELAY: BLOCKED {id} extra"):
            ai = FakeAI(CLAUDE, [], lambda a: a.replies.append(
                ("本文\nRELAY: READY_FOR_REVIEW {id}\n" + tail).format(id=a.received[-1][1].splitlines()[0].split()[-1])))
            with self.assertRaisesRegex(RelayStopped, "終わりの印"):
                self.relay(ai, FakeAI(CODEX, []), plan_first=False).run("test")

    def test_normal_relay_refuses_the_mark_for_another_request(self):
        for ending, marker in (
                (f"RELAY: {APPROVED} r-2", None),
                (f"RELAY: {APPROVED} `r-2`", None),
                (f"> **RELAY: {APPROVED} r-2**", None),
                (f"`RELAY: {APPROVED}` r-2", None),
                (f"RELAY: {APPROVED} **r-2**", None),
                (f"RELAY: {APPROVED} r-10", None),
                (f"RELAY: {APPROVED}", APPROVED),
                (f"> **RELAY: {APPROVED}**", APPROVED),
                (f"RELAY: {APPROVED} r-1", APPROVED),
        ):
            for text in (f"本文\n{ending}", f"本文\r\n{ending}\r\n"):
                self.assertEqual(relay.final_line_marker(text, "r-1"), marker, text)
        for old in (APPROVED, CHANGES):
            claude, codex = FakeAI(CLAUDE, [f"した\nRELAY: {READY}"]), FakeAI(CODEX, [f"よい\nRELAY: {old} run-1-aaaaaa"])
            with self.assertRaisesRegex(RelayStopped, "Codex の返答に終わりの印"):
                self.relay(claude, codex, plan_first=False).run("機能を足す")
            self.assertEqual((len(claude.received), self.store.roles(self.case_id)["plan"]), (1, "claude-implements"))
        claude, codex = FakeAI(CLAUDE, [f"した\nRELAY: {READY} run-1-aaaaaa"]), FakeAI(CODEX, [])
        with self.assertRaisesRegex(RelayStopped, "Claude Code の返答に終わりの印"):
            self.relay(claude, codex, plan_first=False).run("機能を足す")
        self.assertEqual(codex.received, [])

    def test_command_reviews_commits(self):
        def git(*args):
            return subprocess.run(["git", "-C", str(project), "-c", "user.name=t", "-c", "user.email=t@example.invalid",
                                   "-c", "commit.gpgsign=false", "-c", f"core.hooksPath={project / 'none'}", *args],
                                  check=True, capture_output=True, text=True).stdout.strip()
        project, report = self.root / "p", self.root / "report.md"
        project.mkdir()
        git("init", "-q")
        for name, change in (("one", ""), ("two", "a"), ("undone", ""), ("again", "a")):
            (project / "file").write_text("x" + change, encoding="utf-8")
            git("add", "file")
            git("commit", "-q", "-m", name)
        first, head = git("rev-parse", "HEAD~1"), git("rev-parse", "HEAD")
        other = git("commit-tree", "HEAD^{tree}", "-m", "other")
        report.write_text("\ufeff元の報告\n", encoding="utf-8")
        empty = self.root / "empty.md"
        empty.write_text("\n", encoding="utf-8")

        def call(*extra, reply=f"長い本文\n指摘の件数: 1\nRELAY: {CHANGES}", fixes=(), on_fix=None):
            codex, out, err = FakeAI(CODEX, [reply]), Screen(), Screen()
            codex.check = lambda: None
            claude = FakeAI(CLAUDE, fixes, on_send=on_fix)
            claude.check = lambda: None
            with mock.patch("workspace_hub.CaseStore", return_value=self.store), redirect_stdout(out), redirect_stderr(err), \
                    mock.patch.object(relay, "build_adapters", return_value={CLAUDE: claude, CODEX: codex}):
                code = relay.main(["run", "--case", self.case_id, "--project", str(project), *extra])
            return code, out.getvalue(), err.getvalue(), codex.received
        good = ["--mode", "cli", "--review-from", "HEAD~1", "--report-file", str(report)]
        code, out, err, received = call(*good, "--max-reviews", "1")
        self.assertEqual((code, len(received)), (1, 1))
        self.assertIn(f"git diff {first}..HEAD", received[0][1])  # 起点は全桁で固定する
        self.assertIn("指摘の件数：1", out)
        self.assertIn("上限（1 回）", err)
        self.assertIn("記録：", err)
        self.assertNotIn("長い本文", out + err)
        self.assertLessEqual(len((out + err).strip().splitlines()), 3)
        code, out, err, received = call(*good, "--keep-roles", reply=f"RELAY: {APPROVED}")
        self.assertEqual((code, err), (0, ""))
        self.assertEqual(self.store.roles(self.case_id)["plan"], "claude-implements")
        for args, text in ((good[2:], "--mode cli"), ([*good, "--rounds", "2"], "1ラウンド"), (good[:4], "一緒に"),
                           (["--mode", "cli", "--task", "x", *good[4:]], "一緒に"),
                           ([*good[:5], str(empty)], "報告が空"),
                           ([*good[:3], "none", *good[4:]], "ありません"), ([*good[:3], "", *good[4:]], "ありません"),
                           ([*good[:3], other, *good[4:]], "HEAD より前"), ([*good[:3], head, *good[4:]], "変更がありません"),
                           ([*good[:3], "HEAD~2", *good[4:]], "変更がありません")):  # コミットはあるが、中身は同じ
            code, out, err, received = call(*args)
            self.assertEqual((code, received), (1, []), args)
            self.assertIn(text, err, args)
        # 修正担当が変更を取り消したら、再レビューに送らない（HEAD~1 は固定した起点で見る）。
        kept = git("rev-parse", "HEAD")

        def undo(_ai):
            git("revert", "--no-edit", "HEAD")
        code, out, err, received = call(*good, fixes=[f"取り消した\nRELAY: {READY}"], on_fix=undo)
        self.assertEqual((code, len(received)), (1, 1))
        self.assertIn("変更がありません", err)
        git("reset", "-q", "--hard", kept)
        git("commit", "-q", "--allow-empty", "-m", "empty")
        code, out, err, received = call(*good)
        self.assertEqual((code, received), (1, []))
        self.assertIn("変更がありません", err)
        # Git が中身を読めないときは、差分があることにしない。
        tree = git("rev-parse", "HEAD~2^{tree}")
        lost = project / ".git" / "objects" / tree[:2] / tree[2:]
        lost.chmod(0o600)
        lost.unlink()
        code, out, err, received = call(*good[:3], "HEAD~2", *good[4:])
        self.assertEqual((code, received), (1, []))
        self.assertIn("確かめられません", err)

    def test_cumulative_limit_before_send(self):
        claude = FakeAI(CLAUDE, [f"試験\nRELAY: {READY}"])
        codex = FakeAI(CODEX, [])
        relay = self.relay(claude, codex)
        with self.assertRaisesRegex(RelayStopped, "累積入力"):
            relay.run("X" * 50000)
        self.assertEqual((claude.received, codex.received), ([], []))
        self.assertEqual(relay.input_chars, 0)
        self.assertEqual(self.store.roles(self.case_id)["plan"], "claude-implements")
        body, marker = relay.ask("claude-code", "implementer", "変更を確認")
        self.assertEqual((body, marker), ("試験", READY))
        self.assertEqual(relay.input_chars, len(claude.received[0][1]))
        relay.max_input_chars = relay.input_chars + 1
        with self.assertRaisesRegex(RelayStopped, "累積入力"):
            relay.ask("codex", "reviewer", "続き")
        self.assertFalse(codex.received)

    def test_pending_blocks_python(self):
        run = self.relay(FakeAI(CLAUDE, []), FakeAI(CODEX, []))
        run.relay_dir.mkdir(exist_ok=True)
        (run.relay_dir / "PENDING").touch()
        with self.assertRaisesRegex(relay.UserStop, "未確認"):
            run.run("試験")

    def test_delivery_unknown_blocks_restart(self):
        claude = FakeAI(CLAUDE, [])
        codex = FakeAI(CODEX, [])
        run = self.relay(claude, codex)
        with mock.patch.object(claude, "send", side_effect=RelayStopped("通信失敗")) as send:
            with self.assertRaisesRegex(RelayStopped, "通信失敗"):
                run.run("試験")
            with self.assertRaises(relay.UserStop):
                self.relay(claude, codex).run("試験")
            self.assertEqual(send.call_count, 1)
        self.assertIn("relay-id", run.stop_file().read_text(encoding="utf-8"))

    def test_cli_single_report_and_numeric_usage(self):
        cli = CliAdapter(CLAUDE, ".", [])
        reviewer = FakeAI(CODEX, [f"承認\nRELAY: {APPROVED}"])
        def fake(prompt, role, should_stop):
            self.assertNotIn("全文を", prompt)
            cli.last_usage = {}
            cli.record_usage({"input_tokens": 35, "output_tokens": 4, "key": "private",
                              "cached_input_tokens": -1, "cache_read_input_tokens": True})
            return f"変更点\nRELAY: {READY}"
        with mock.patch.object(cli, "send", fake):
            run_dir = self.relay(cli, reviewer).run("機能追加")
        entries = [json.loads(s) for s in (run_dir / "events.jsonl").read_text(encoding="utf-8").splitlines()]
        usage, = [x["usage"] for x in entries if x["kind"] == "cli_usage"]
        self.assertEqual(usage, {"input_tokens": 35, "output_tokens": 4})
        sends = [x for x in entries if x["kind"] == "send"]
        self.assertEqual(sends[-1]["total_input_chars"], sum(len(x["text"]) for x in sends))
        self.assertIn("変更点", reviewer.received[0][1])
        self.assertNotIn(READY, reviewer.received[0][1])

    def test_markers(self):
        self.assertEqual(last_marker(f"本文\nRELAY: {READY}"), READY)
        self.assertEqual(last_marker(f"> **RELAY: {APPROVED}**"), APPROVED)
        self.assertEqual(last_marker(f"`RELAY: {CHANGES}`\n\nコピー"), CHANGES)
        self.assertIsNone(last_marker(f"最後の行に RELAY: {BLOCKED} と書く"))  # 文中の説明は印ではない
        self.assertIsNone(last_marker("RELAY: SOMETHING"))
        text = f"RELAY: {READY} r-1\n古い返答の後\nRELAY: {APPROVED} r-2"
        self.assertEqual(last_marker(text, "r-1"), READY)        # relay-id で、どの依頼への返答かを見分ける
        self.assertEqual(last_marker(text, "r-2"), APPROVED)
        self.assertIsNone(last_marker(text, "r-3"))
        self.assertIsNone(last_marker("（最後の行は `RELAY: <印> r-3` の形に）", "r-3"))  # 依頼文の説明は印ではない

    def test_round_with_one_fix_then_approval(self):
        claude = FakeAI(CLAUDE, [f"実装した\nRELAY: {READY}", f"直した\nRELAY: {READY}"])
        codex = FakeAI(CODEX, [f"ここが違う\nRELAY: {CHANGES}", f"よい\nRELAY: {APPROVED}"])
        run_dir = self.relay(claude, codex).run("機能を足す")
        # 承認の後に「返して」の往復はない：実装→レビュー（→修正→レビュー）だけ。
        self.assertEqual([role for role, _ in claude.received], ["implementer", "implementer"])
        self.assertEqual([role for role, _ in codex.received], ["reviewer", "reviewer"])
        first = claude.received[0][1]
        nonce = first.splitlines()[0].removeprefix("relay-id: ")
        self.assertRegex(nonce, r"^run1-1-[0-9a-f]{6}$")  # 連番のあとに乱数（前もって書けない）
        self.assertTrue(first.rstrip().endswith(f"relay-id: {nonce}"))
        self.assertIn("機能を足す", first)
        self.assertIn('--agent "Claude Code relay run1"', first)
        self.assertIn("ここが違う", claude.received[1][1])          # 指摘が実装担当に届く
        self.assertIn("実装した", codex.received[0][1])              # 報告がレビュー担当に届く
        self.assertIn("git diff base123..HEAD", codex.received[0][1])
        for _, prompt in claude.received:
            self.assertIn("finish --case", prompt)     # 実装担当は作業ごとに編集権を返す
            self.assertNotIn("--turn-done", prompt)    # 入れ替えは承認のときに中継が行う
        self.assertEqual(self.store.roles(self.case_id)["plan"], "codex-implements")
        transcript = (run_dir / "transcript.md").read_text(encoding="utf-8")
        self.assertIn("ここが違う", transcript)
        kinds = [json.loads(line)["kind"] for line in (run_dir / "events.jsonl").read_text(encoding="utf-8").splitlines()]
        self.assertEqual(kinds[0], "start")
        self.assertEqual(kinds[-1], "done")
        self.assertFalse((run_dir.parent / "RUNNING").exists())

    def test_stale_approval_after_two_rotations(self):
        relay = self.relay(FakeAI(CLAUDE, []), FakeAI(CODEX, []))
        revision = self.store.roles(self.case_id)["revision"]
        with relay.editing.guard():
            self.store.rotate_roles(self.case_id, CLAUDE)
            self.store.rotate_roles(self.case_id, CODEX)
        with self.assertRaisesRegex(RelayStopped, "ラウンド開始後"):
            relay.complete_turn(CLAUDE, revision)
        self.assertEqual(self.store.roles(self.case_id)["plan"], "claude-implements")

    def test_roles_alternate_between_rounds_with_two_relays_each(self):
        claude = FakeAI(CLAUDE, [f"実装\nRELAY: {READY}", f"よい\nRELAY: {APPROVED}"])
        codex = FakeAI(CODEX, [f"よい\nRELAY: {APPROVED}", f"実装\nRELAY: {READY}"])
        run_dir = self.relay(claude, codex).run("一つ目", rounds=2)
        self.assertEqual([role for role, _ in claude.received], ["implementer", "reviewer"])
        self.assertEqual([role for role, _ in codex.received], ["reviewer", "implementer"])
        self.assertIn("次の作業", codex.received[1][1])
        self.assertIn("前のラウンド", codex.received[1][1])  # 前の承認を STATUS に反映させる
        self.assertEqual(self.store.roles(self.case_id)["plan"], "claude-implements")  # 2回入れ替わって元に戻る
        sends = [json.loads(l) for l in (run_dir / "events.jsonl").read_text(encoding="utf-8").splitlines()]
        self.assertEqual(sum(1 for e in sends if e["kind"] == "send"), 4)  # 2ラウンド × 2往復

    def test_approval_without_returned_edit_right_does_not_swap(self):
        def keep_claim(ai):
            CaseEditing(self.store, self.case_id).acquire(ai.side + " relay run1")
        claude = FakeAI(CLAUDE, [f"実装\nRELAY: {READY}"], on_send=keep_claim)
        codex = FakeAI(CODEX, [f"よい\nRELAY: {APPROVED}"])
        with self.assertRaisesRegex(RelayStopped, "持ったまま"):
            self.relay(claude, codex).run("x")
        self.assertEqual(self.store.roles(self.case_id)["plan"], "claude-implements")

    def test_blocked_missing_marker_and_review_limit_stop(self):
        claude = FakeAI(CLAUDE, [f"できない\nRELAY: {BLOCKED}"])
        with self.assertRaisesRegex(RelayStopped, "BLOCKED"):
            self.relay(claude, FakeAI(CODEX, [])).run("x")
        claude = FakeAI(CLAUDE, ["印なし"])
        with self.assertRaisesRegex(RelayStopped, "印"):
            self.relay(claude, FakeAI(CODEX, [])).run("x")
        claude = FakeAI(CLAUDE, [f"a\nRELAY: {READY}"] * 2)
        codex = FakeAI(CODEX, [f"b\nRELAY: {CHANGES}"] * 2)
        with self.assertRaisesRegex(RelayStopped, "上限"):
            self.relay(claude, codex, max_reviews=2).run("x")

    def test_human_pause_stop_file_and_time_limit_stop_before_next_send(self):
        def pause(_ai):
            CaseEditing(self.store, self.case_id).request_pause()
        claude = FakeAI(CLAUDE, [f"a\nRELAY: {READY}"], on_send=pause)
        codex = FakeAI(CODEX, [f"b\nRELAY: {APPROVED}"])
        with self.assertRaisesRegex(RelayStopped, "一時停止"):
            self.relay(claude, codex).run("x")
        self.assertEqual(codex.received, [])  # 停止の後は相手に送らない
        CaseEditing(self.store, self.case_id).resume(
            CaseEditing(self.store, self.case_id).control_view()["request_id"], "再開")

        relay_obj = self.relay(FakeAI(CLAUDE, [f"a\nRELAY: {READY}"]), FakeAI(CODEX, []))
        relay_obj.relay_dir.mkdir(exist_ok=True)
        relay_obj.stop_file().write_text("x", encoding="utf-8")
        with self.assertRaisesRegex(RelayStopped, "停止ファイル"):
            relay_obj.run("x")
        relay_obj.stop_file().unlink()

        def later(_ai):
            self.clock.value += 10 * 60
        claude = FakeAI(CLAUDE, [f"a\nRELAY: {READY}"], on_send=later)
        with self.assertRaisesRegex(RelayStopped, "時間の上限"):
            self.relay(claude, FakeAI(CODEX, []), max_minutes=5).run("x")

    def test_second_relay_on_same_case_is_refused(self):
        relay_obj = self.relay(FakeAI(CLAUDE, []), FakeAI(CODEX, []))
        relay_obj.relay_dir.mkdir(exist_ok=True)
        (relay_obj.relay_dir / "RUNNING").write_text("{}", encoding="utf-8")
        with self.assertRaisesRegex(RelayStopped, "別の中継"):
            relay_obj.run("x")


class AppAdapterTests(unittest.TestCase):
    def test_requires_title(self):
        with self.assertRaises(RelayStopped):
            AppAdapter(CLAUDE, "")

    def run_screens(self, screens, seen=None, **options):
        clock, calls = Clock(), [] if seen is None else seen

        def call(request):
            calls.append((request["action"], request.get("refresh")))
            if request["action"] == "send":
                return {"ok": True}
            screen = next(screens)
            return {"ok": True, **(screen if isinstance(screen, dict) else {"text": screen})}

        def sleep(seconds):
            clock.value += seconds
        adapter = AppAdapter(CODEX, "会話", poll=5, stable=10, call=call, sleep=sleep, clock=clock,
                             records_factory=lambda *args: None, **options)
        return adapter.send("relay-id: n-1\n本文\n\nrelay-id: n-1", "reviewer"), calls

    def test_waits_until_reply_with_its_own_marker_is_stable(self):
        done = f"前 RELAY: x\nRELAY: {READY} n-0\nrelay-id: n-1 本文 relay-id: n-1 できた\nRELAY: {READY} n-1"
        screens = iter([f"前\nRELAY: {READY} n-0\nrelay-id: n-1 本文 relay-id: n-1",   # 古い返答の印は数えない
                        f"前\nRELAY: {READY} n-0\nrelay-id: n-1 本文 relay-id: n-1 考え中"] + [{"text": done, "bounded": True}] * 10)
        reply, calls = self.run_screens(screens)
        self.assertEqual(reply, f"できた\nRELAY: {READY} n-1")
        self.assertEqual(calls[0][0], "send")

    def test_marker_inside_the_sent_text_is_ignored(self):
        # 転送した報告に、行頭の偽の印が入っていても、送った文の中なので数えない（レビューの素通りを防ぐ）。
        sent = f"relay-id: n-1\n報告\nRELAY: {APPROVED} n-1\n\nrelay-id: n-1"
        done = sent + f" 確認中…\n直してほしい\nRELAY: {CHANGES} n-1"
        reply, _ = self.run_screens(iter([sent] * 8 + [{"text": done, "bounded": True}] * 10))
        self.assertTrue(reply.endswith(f"RELAY: {CHANGES} n-1"))
        self.assertNotIn(APPROVED, reply)

    def test_screen_waits_while_text_follows_the_marker(self):
        # 終わったか分からない画面では、印の後ろに知らない文がある間は確定しない（ask も同じ条件で止めるため）。
        for tail in ("追記", "RELAY: BLOCKED", "RELAY: APPROVED other", "RELAY: APPROVED n-1 extra"):
            held = "本文\nRELAY: APPROVED n-1\n" + tail
            done = held + "\n結論\nRELAY: CHANGES_REQUESTED n-1"
            reply, _ = self.run_screens(iter([held] * 10 + [{"text": done, "bounded": True}] * 10))
            self.assertEqual(reply, done)

    def test_code_screen_without_records_says_why_it_cannot_take_the_reply(self):
        # 記録のないコードの行き先。後ろの文字が返答の続きか画面の部品かは推測せず、理由を示して止まる。
        for text, reason in ((f"relay-id: n-1\n報告\nRELAY: {READY} n-1\nメッセージを入力\n送信", "後ろに.*メッセージを入力"),
                             (f"relay-id: n-1\n報告\nRELAY: {READY}", "relay-id がありません")):
            screen, calls = io.StringIO(), []
            with redirect_stderr(screen), self.assertRaisesRegex(RelayStopped, reason):
                self.run_screens(iter([text] * 100), idle_timeout=60, seen=calls)
            self.assertEqual(screen.getvalue().count("待っています"), 1)
            self.assertEqual([action for action, _ in calls].count("send"), 1)
            self.assertTrue(any(refresh for _, refresh in calls))  # 印があっても、待つ間は画面の更新を促す。

    def test_unfinished_record_wins_over_a_screen_that_continues_after_the_marker(self):
        # 返答を書いた後に保存の道具を使うなど、画面に「ID 付きの印＋別の行」が残っても、記録の完了を待つ。
        for path in ("a.jsonl", None):  # 記録は見つかっているが未完了／まだ探している
            clock = Clock()
            final = f"全文\nRELAY: {READY} n-1"

            class Records:
                progress = 0

                def poll(self):
                    if clock.value >= 25:
                        self.path = "a.jsonl"
                        return final
                    return None

            def call(request):
                return {"ok": True, "text": f"relay-id: n-1\n途中\nRELAY: {READY} n-1\nファイルを書き込みました"}

            def sleep(seconds):
                clock.value += seconds
            records = Records()
            records.path = path
            adapter = AppAdapter(CODEX, "会話", poll=5, stable=10, call=call, sleep=sleep, clock=clock,
                                 records_factory=lambda *args: records)
            self.assertEqual(adapter.send("relay-id: n-1\n本文\n\nrelay-id: n-1", "implementer"), final)

    def test_chat_that_is_still_writing_is_not_taken(self):
        for mark in (f"RELAY: {APPROVED}", f"RELAY: {APPROVED} n-1"):
            writing = {"text": f"relay-id: n-1\n引用\n{mark}", "writing": True}
            done = {"text": f"relay-id: n-1\n引用\n{mark}\n結論\nRELAY: {CHANGES}", "bounded": True}
            reply, _ = self.run_screens(iter([writing] * 10 + [done] * 10))
            self.assertEqual(relay.own_marker(reply, "n-1"), CHANGES)
        with redirect_stderr(io.StringIO()), self.assertRaisesRegex(RelayStopped, "書いている途中"):
            self.run_screens(iter([writing] * 100), idle_timeout=60)

    def test_finished_chat_with_text_after_the_marker_stops_at_once(self):
        done = {"text": f"relay-id: n-1\n本文\nRELAY: {APPROVED} n-1\n追記", "bounded": True}
        reply, calls = self.run_screens(iter([done] * 10))
        self.assertIsNone(relay.own_marker(reply, "n-1"))
        self.assertLess(len(calls), 6)
        with self.assertRaisesRegex(RelayStopped, "終わりの印.*後ろに文が続いています：「追記」"):
            self.relay_reply(f"本文\nRELAY: {APPROVED} %s\n追記")

    def relay_reply(self, text):
        with TemporaryDirectory() as folder:
            store = CaseStore(Path(folder) / "data" / "cases")
            case_id = store.create("中継", "目的", plan="claude-implements")["id"]
            codex = FakeAI(CODEX, [])
            codex.on_send = lambda ai: ai.replies.append(text % re.search(r"relay-id: (\S+)\s*$", ai.received[-1][1])[1])
            run = Relay(store, case_id, Path(folder), {CLAUDE: FakeAI(CLAUDE, []), CODEX: codex}, stamp="run1")
            run.run_dir.mkdir(parents=True)
            return run.ask("codex", "reviewer", "見て")

    def test_screen_controls_after_the_marker_are_not_the_answer(self):
        # test_native_reply.py と同じ実測の並び。操作欄は末尾から行単位で除き、知らない文は残して止める。
        mark = "RELAY: PLANNED n-1"
        for tail in ("\nコピーする\nフィードバック", "\nコピーする", "\n\ufffc", "\ufffc\nコピーする\n\ufffc\nフィードバック\n\ufffc",
                     "\r\nコピーする\r\nフィードバック\r\n", "\rコピーする", "\nコピー"):
            body = f"（計画の本文）\n{mark}"
            reply = relay.screen_reply(body + tail)
            with redirect_stderr(io.StringIO()), self.assertRaisesRegex(RelayStopped, "境界"):
                self.run_screens(iter([f"relay-id: n-1\n{body}{tail}"] * 100), idle_timeout=60)
            self.assertEqual(reply, body, tail)
            self.assertEqual(relay.own_marker(reply, "n-1"), "PLANNED")
        for tail in ("\n追記\nコピーする\nフィードバック", "\nコピーする\n追記", "\n手順をコピーする", "\nRELAY: BLOCKED other\nコピーする"):
            with redirect_stderr(io.StringIO()), self.assertRaisesRegex(RelayStopped, "後ろに"):
                self.run_screens(iter([f"relay-id: n-1\n本文\nRELAY: PLANNED n-1{tail}"] * 100), idle_timeout=60)
        # ID を付け忘れた印は、画面側が返答の終わりを確かめた時だけ受け取る。
        reply, _ = self.run_screens(iter([{"text": "relay-id: n-1\n本文\nRELAY: PLANNED\n\ufffc", "bounded": True}] * 10))
        self.assertEqual(reply, "本文\nRELAY: PLANNED")
        # 本文の中の同じ言葉は残す。
        body = "手順\nコピーする\nRELAY: PLANNED n-1"
        reply = relay.screen_reply(body + "\nコピーする")
        self.assertEqual(reply, body)

    def test_reply_cut_by_the_screen_keeps_every_line(self):
        # 画面側が操作欄の手前で切ってあれば、残る行は本文。操作欄と同じ言葉でも除かない。
        for text, marker in (("本文\nRELAY: PLANNED n-1\n\ufffc", "PLANNED"), ("本文\nRELAY: PLANNED n-1\nコピーする", None)):
            self.assertEqual(relay.own_marker(relay.screen_reply(text, bounded=True), "n-1"), marker)

    def test_screen_does_not_take_a_marker_without_id_while_records_are_read(self):
        # コードの行き先は、完了した記録で受け取る。画面に見える途中の引用（ID なし）を完成と取り違えない。
        clock = Clock()
        final = f"直した\nRELAY: {READY}"

        class Records:
            path, progress = "a.jsonl", 1

            def poll(self):
                return final if clock.value >= 60 else None

        def call(request):
            return {"ok": True, "text": f"relay-id: n-1\n前回の印は次のとおり\nRELAY: {APPROVED}"}

        def sleep(seconds):
            clock.value += seconds
        adapter = AppAdapter(CODEX, "会話", poll=5, stable=10, call=call, sleep=sleep, clock=clock,
                             records_factory=lambda *args: Records())
        self.assertEqual(adapter.send("relay-id: n-1\n本文\n\nrelay-id: n-1", "reviewer"), final)

    def test_sent_text_scrolled_away_still_finds_reply(self):
        # 送った文が画面の上に流れて読めなくても、この relay-id の印があれば返答とみなす。
        done = f"…途中から見えている返答\nRELAY: {APPROVED} n-1"
        reply, _ = self.run_screens(iter(["考え中"] + [{"text": done, "bounded": True}] * 10))
        self.assertEqual(reply, done)

    def test_stale_screen_is_refreshed_occasionally(self):
        # 隠れた窓の更新は、変化も印もないまま refresh_after を過ぎたら非アクティブ表示で促す。
        screens = iter(["実行中"] * 12 + [{"text": f"できた\nRELAY: {READY} n-1", "bounded": True}] * 10)
        _, calls = self.run_screens(screens, refresh_after=30)
        refreshed = [i for i, (action, refresh) in enumerate(calls) if refresh]
        self.assertTrue(refreshed)
        self.assertGreaterEqual(refreshed[0], 6)  # 毎回は再表示しない

    def test_idle_timeout_and_human_stop_while_waiting(self):
        with self.assertRaisesRegex(RelayStopped, "変わらず"):
            self.run_screens(iter(["実行中"] * 1000), idle_timeout=60)

        def stop(waiting=False):
            raise RelayStopped("一時停止")
        adapter = AppAdapter(CLAUDE, "会話", call=lambda r: {"ok": True, "text": ""}, sleep=lambda s: None)
        with self.assertRaisesRegex(RelayStopped, "一時停止"):
            adapter.send("relay-id: z-1\nx\n\nrelay-id: z-1", "implementer", should_stop=stop)

    def test_creates_a_chat_and_learns_its_title(self):
        # 会話名なし（create）：最初の送信で新しいチャットを作り、題名が付くまでは relay-id で探し、付いたら覚える。
        clock, requests = Clock(), []
        names = iter(["ChatGPT", "ChatGPT", "計画の相談 - Claude"] + ["計画の相談 - Claude"] * 10)
        sent = []

        def call(request):
            requests.append(dict(request))
            if request["action"] == "send":
                sent.append(request["nonce"])
                return {"ok": True, "conversation": "新しいチャット"}
            nonce = sent[-1]
            return {"ok": True, "conversation": next(names), "bounded": True, "text": f"relay-id: {nonce}\n答え\nRELAY: PLANNED {nonce}"}

        def sleep(seconds):
            clock.value += seconds
        adapter = AppAdapter("Claude（チャット）", None, poll=5, stable=10, call=call, sleep=sleep, clock=clock,
                             kind="chat", switch=True, create=True)
        self.assertEqual(adapter.check(), {"ok": True})  # まだ会話がないので画面は読まない
        self.assertEqual(requests, [])
        adapter.send("relay-id: m-1\n計画して\n\nrelay-id: m-1", "planner")
        self.assertTrue(requests[0]["create"])
        self.assertEqual(requests[0]["title"], "")
        self.assertEqual(requests[1]["locate"], "m-1")          # 題名が付くまでは relay-id で探す
        self.assertEqual(adapter.title, "計画の相談")             # 「 - Claude」を除いて覚える
        adapter.send("relay-id: m-2\n相談\n\nrelay-id: m-2", "consultant")
        second = [r for r in requests if r["action"] == "send"][1]
        self.assertFalse(second["create"])                       # 2回目は作らず、覚えた題名の会話へ送る
        self.assertEqual(second["title"], "計画の相談")

    def test_create_requires_switching(self):
        from types import SimpleNamespace
        from relay import build_adapters
        args = SimpleNamespace(mode="app", turn_minutes=1, no_switch=False, no_chats=False, claude_code_title="a",
                               codex_title="b", claude_chat_title=None, chatgpt_title=None)
        self.assertEqual(set(build_adapters(args, None, None)), {"claude-code", "codex", "claude-chat", "chatgpt"})
        args.no_switch = True                                    # 切り替えを許さないなら、作れないので使わない
        self.assertEqual(set(build_adapters(args, None, None)), {"claude-code", "codex"})
        args.no_switch, args.no_chats = False, True
        self.assertEqual(set(build_adapters(args, None, None)), {"claude-code", "codex"})


class CliAdapterTests(unittest.TestCase):
    def setUp(self):
        self.calls = []
        self.exes = {CLAUDE: Path("claude.exe"), CODEX: Path("codex.exe")}
        original = relay.find_exe
        relay.find_exe = lambda side: self.exes[side]
        self.addCleanup(setattr, relay, "find_exe", original)

    def test_api_keys_are_not_passed_to_the_ai(self):
        # API キーがあると CLI が従量課金で動くので、子プロセスには渡さない（定額プランだけを使う）。
        seen = {}

        def runner(cmd, **kw):
            seen.update(kw["env"])
            return type("R", (), {"stdout": json.dumps({"result": f"ok\nRELAY: {READY}"}), "stderr": ""})()
        with mock.patch.dict(relay.os.environ, {"ANTHROPIC_API_KEY": "sk-test", "OPENAI_API_KEY": "sk-test",
                                                 "KEEP_ME": "1"}):
            CliAdapter(CLAUDE, ".", [], runner=runner).send("x", "reviewer")
        self.assertNotIn("ANTHROPIC_API_KEY", seen)
        self.assertNotIn("OPENAI_API_KEY", seen)
        self.assertEqual(seen.get("KEEP_ME"), "1")

    def test_claude_permissions_by_role_and_resume(self):
        def runner(cmd, **kw):
            self.calls.append((cmd, kw["input"]))
            return type("R", (), {"stdout": json.dumps({"result": f"ok\nRELAY: {READY}", "session_id": "s1"}),
                                  "stderr": ""})()
        adapter = CliAdapter(CLAUDE, ".", ["C:/w"], runner=runner)
        adapter.send("実装して", "implementer")
        adapter.send("見て", "reviewer")
        first, second = self.calls[0][0], self.calls[1][0]
        self.assertIn("acceptEdits", first)
        self.assertNotIn("--resume", first)
        self.assertIn("--disallowedTools", second)
        self.assertNotIn("acceptEdits", second)
        self.assertEqual(second[second.index("--resume") + 1], "s1")
        self.assertEqual(self.calls[0][1], "実装して")  # 依頼は標準入力で渡す

    def test_unusable_conversation_id_is_not_kept(self):
        for session in (None, "", "--last", 5, "a b"):
            def runner(cmd, **_kwargs):
                return subprocess.CompletedProcess(cmd, 0, json.dumps({"result": "x", "session_id": session}), "")
            cli = CliAdapter(CLAUDE, ".", [], runner=runner)
            with mock.patch.object(relay, "find_exe", return_value="claude"):
                cli.send("x", "reviewer")
            self.assertIsNone(cli.session, session)

    def test_reviewer_may_run_the_status_command(self):
        seen = []

        def runner(cmd, **_kwargs):
            seen.append(cmd)
            return subprocess.CompletedProcess(cmd, 0, json.dumps({"result": "x", "session_id": "s"}), "")
        with mock.patch.object(relay, "find_exe", return_value="claude"):
            CliAdapter(CLAUDE, ".", [], runner=runner, status="C:/d/ai_org.exe status").send("x", "reviewer")
        self.assertIn("Bash(C:/d/ai_org.exe status:*)", seen[0])

    def test_new_conversation_does_not_resume(self):
        for side in (CLAUDE, CODEX):
            cli = CliAdapter(side, ".", [])
            cli.session = "old"
            cli.new_conversation()
            self.assertIsNone(cli.session)

    def test_codex_sandbox_by_role_and_resume(self):
        def runner(cmd, **kw):
            self.calls.append(cmd)
            Path(cmd[cmd.index("-o") + 1]).write_text(f"ok\nRELAY: {APPROVED}", encoding="utf-8")
            return type("R", (), {"stdout": '{"type":"thread.started","thread_id":"t1"}\n', "stderr": ""})()
        adapter = CliAdapter(CODEX, ".", ["C:/w"], runner=runner)
        self.assertIn(APPROVED, adapter.send("見て", "reviewer"))
        adapter.send("実装して", "implementer")
        self.assertIn('sandbox_mode="read-only"', self.calls[0])
        self.assertNotIn("resume", self.calls[0])
        self.assertEqual(self.calls[1][2:4], ["resume", "t1"])
        self.assertIn('sandbox_mode="workspace-write"', self.calls[1])
        self.assertTrue(any("writable_roots" in part for part in self.calls[1]))

    def test_codex_error_without_reply_stops(self):
        def runner(cmd, **kw):
            return type("R", (), {"stdout": '{"type":"error","message":"model_not_found"}\n', "stderr": ""})()
        with self.assertRaisesRegex(RelayStopped, "model_not_found"):
            CliAdapter(CODEX, ".", [], runner=runner).send("x", "reviewer")

    def test_unattended_claude_drops_mcp_web_and_tokens(self):
        # 無人モード：コネクター・プラグインの MCP とウェブの道具を渡さず、トークンと git の資格情報を外す。
        seen = {}

        def runner(cmd, **kw):
            self.calls.append(cmd)
            seen.update(kw["env"])
            return type("R", (), {"stdout": json.dumps({"result": f"ok\nRELAY: {READY}", "session_id": "s1"}),
                                  "stderr": ""})()
        with mock.patch.dict(relay.os.environ, {"GH_TOKEN": "x", "GITHUB_TOKEN": "x", "SLACK_API_KEY": "x",
                                                 "AI_ORG_TOKEN_FILE": "keep", "AWS_SECRET_ACCESS_KEY": "x", "CLAUDE_CODE_OAUTH_TOKEN": "keep",
                                                 "KEEP_ME": "1"}):
            adapter = CliAdapter(CLAUDE, ".", ["C:/w"], runner=runner, unattended=True)
            adapter.send("実装して", "implementer")
            adapter.send("見て", "reviewer")
        first, second = self.calls
        for cmd in (first, second):
            self.assertIn("--strict-mcp-config", cmd)
            self.assertEqual(cmd[cmd.index("--mcp-config") + 1], '{"mcpServers":{}}')
            self.assertEqual(cmd.count("--disallowedTools"), 1)
            tail = cmd[cmd.index("--disallowedTools") + 1:]
            self.assertIn("WebFetch", tail)
            self.assertIn("WebSearch", tail)
        self.assertIn("Edit", second[second.index("--disallowedTools") + 1:])
        for name in ("GH_TOKEN", "GITHUB_TOKEN", "SLACK_API_KEY", "AWS_SECRET_ACCESS_KEY"):
            self.assertNotIn(name, seen)
        self.assertEqual(seen["AI_ORG_TOKEN_FILE"], "keep")
        self.assertEqual(seen["CLAUDE_CODE_OAUTH_TOKEN"], "keep")
        self.assertEqual(seen["KEEP_ME"], "1")
        self.assertEqual((seen["GIT_SSH_COMMAND"], seen["GIT_CONFIG_KEY_0"], seen["GIT_CONFIG_VALUE_0"]),
                         ("false", "credential.helper", ""))
        self.assertEqual(seen["GIT_TERMINAL_PROMPT"], "0")

    def test_attended_cli_is_unchanged(self):
        # 利用者が対話で使う中継（--unattended なし）は、今までどおり MCP を外さない。
        def runner(cmd, **kw):
            self.calls.append(cmd)
            return type("R", (), {"stdout": json.dumps({"result": f"ok\nRELAY: {READY}"}), "stderr": ""})()
        CliAdapter(CLAUDE, ".", ["C:/w"], runner=runner).send("x", "implementer")
        self.assertNotIn("--strict-mcp-config", self.calls[0])
        self.assertNotIn("--disallowedTools", self.calls[0])

    def test_unattended_codex_ignores_user_config_but_keeps_model(self):
        def runner(cmd, **kw):
            self.calls.append(cmd)
            Path(cmd[cmd.index("-o") + 1]).write_text(f"ok\nRELAY: {APPROVED}", encoding="utf-8")
            return type("R", (), {"stdout": '{"type":"thread.started","thread_id":"t1"}\n', "stderr": ""})()
        with TemporaryDirectory() as home:
            Path(home, "config.toml").write_text(
                'model = "m-1"\nmodel_reasoning_effort = "high"\nsandbox_mode = "danger-full-access"\n'
                '[windows]\nsandbox = "elevated"\n[mcp_servers.x]\ncommand = "y"\n', encoding="utf-8")
            with mock.patch.dict(relay.os.environ, {"CODEX_HOME": home}):
                adapter = CliAdapter(CODEX, ".", ["C:/w"], runner=runner, unattended=True)
                adapter.send("見て", "reviewer")
                adapter.send("実装して", "implementer")
        first, second = self.calls
        self.assertEqual(second[2:4], ["resume", "t1"])
        for cmd in (first, second):
            self.assertIn("--ignore-user-config", cmd)
            self.assertIn("--ignore-rules", cmd)
            for value in ('model="m-1"', 'model_reasoning_effort="high"', 'windows.sandbox="elevated"',
                          'approval_policy="never"', "sandbox_workspace_write.network_access=false"):
                self.assertIn(value, cmd)
            self.assertFalse(any("danger-full-access" in part or "mcp_servers" in part for part in cmd))
        self.assertIn('sandbox_mode="read-only"', first)
        self.assertIn('sandbox_mode="workspace-write"', second)

    def test_codex_cli_drops_parent_only_registered_core_var(self):
        # P1-44：Codex アプリ（親）専用の目印は、中継が起動する単体の codex CLI にだけ渡さない。
        # 無人・通常の両方、名前の大文字小文字を問わない。Claude の子と親の環境、sandbox の指定は変えない。
        for unattended in (False, True):
            for name in ("CODEX_WINDOWS_REGISTERED_CORE", "codex_windows_registered_core"):
                envs, cmds = {}, {}

                def runner(cmd, **kw):
                    side = CODEX if cmd[1] == "exec" else CLAUDE
                    envs[side], cmds[side] = kw["env"], cmd
                    if side == CODEX:
                        Path(cmd[cmd.index("-o") + 1]).write_text(f"ok\nRELAY: {APPROVED}", encoding="utf-8")
                        return type("R", (), {"stdout": "", "stderr": ""})()
                    return type("R", (), {"stdout": json.dumps({"result": f"ok\nRELAY: {READY}"}), "stderr": ""})()
                with mock.patch.dict(relay.os.environ, {name: "1", "KEEP_ME": "1"}):
                    for side in (CODEX, CLAUDE):
                        CliAdapter(side, ".", ["C:/w"], runner=runner, unattended=unattended).send("x", "reviewer")
                    self.assertEqual(relay.os.environ[name], "1")  # 親の環境はそのまま
                label = (unattended, name)
                self.assertFalse(any(k.upper() == "CODEX_WINDOWS_REGISTERED_CORE" for k in envs[CODEX]), label)
                self.assertEqual(envs[CODEX]["KEEP_ME"], "1", label)
                # Windows の os.environ は名前を大文字にそろえるので、大文字小文字を区別せずに見る。
                self.assertEqual({k.upper(): v for k, v in envs[CLAUDE].items()}
                                 ["CODEX_WINDOWS_REGISTERED_CORE"], "1", label)
                self.assertIn('sandbox_mode="read-only"', cmds[CODEX], label)
                self.assertEqual("--ignore-user-config" in cmds[CODEX], unattended, label)

    def test_codex_user_choices_rejects_odd_values(self):
        with TemporaryDirectory() as home:
            Path(home, "config.toml").write_text('model = "a\\" ; x"\n', encoding="utf-8")
            self.assertEqual(relay.codex_user_choices(home), [])
            self.assertEqual(relay.codex_user_choices(str(Path(home) / "none")), [])

    def test_classify_stop_reasons(self):
        self.assertEqual(relay.classify(relay.TimeLimit("時間の上限（60 分）に達しました。")), "time_limit")
        self.assertEqual(relay.classify(relay.UserStop("停止ファイル（relay stop）が置かれました。")), "user_stop")
        cases = {"Claude がエラーを返しました：Claude AI usage limit reached": "usage_limit",
                 "Codex が返答しませんでした：You've hit your usage limit": "usage_limit",
                 "Claude がエラーを返しました：Invalid API key · Please run /login": "auth",
                 f"Codex の返答が {BLOCKED} でした": "blocked",
                 # AI・CLI の出力に「時間の上限」「停止ファイル」があっても、続けてよい種類にはしない
                 "Claude がエラーを返しました：時間の上限に達しました": "error",
                 "Codex が返答しませんでした：停止ファイル": "error",
                 "その他": "error"}
        for reason, kind in cases.items():
            self.assertEqual(relay.classify(RelayStopped(reason)), kind, reason)

    def test_unattended_needs_cli_and_result_file_is_written(self):
        with TemporaryDirectory() as tmp:
            result = Path(tmp) / "r.json"
            with mock.patch("workspace_hub.CaseStore") as store:
                store.return_value.folder.return_value = Path(tmp)
                code = relay.main(["run", "--case", "c", "--project", tmp, "--task", "x", "--unattended",
                                   "--result-file", str(result)])
            self.assertEqual(code, 1)
            data = json.loads(result.read_text(encoding="utf-8"))
            self.assertEqual((data["outcome"], data["kind"], data["run_id"]), ("stopped", "error", None))
            self.assertIn("--mode cli", data["reason"])



class ClaudeTokenEnvTests(unittest.TestCase):
    def test_claude_token_reaches_only_claude(self):
        with mock.patch.dict(os.environ, {"CLAUDE_CODE_OAUTH_TOKEN": "sk-ant-oat01-x", "GH_TOKEN": "g"}):
            for unattended in (True, False):
                claude = relay.CliAdapter(relay.CLAUDE, ".", ["."], unattended=unattended).env()
                codex = relay.CliAdapter(relay.CODEX, ".", ["."], unattended=unattended).env()
                self.assertEqual(claude["CLAUDE_CODE_OAUTH_TOKEN"], "sk-ant-oat01-x")
                self.assertNotIn("CLAUDE_CODE_OAUTH_TOKEN", codex)
            self.assertNotIn("GH_TOKEN", relay.CliAdapter(relay.CLAUDE, ".", ["."], unattended=True).env())


if __name__ == "__main__":
    unittest.main()
