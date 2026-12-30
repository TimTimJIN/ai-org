"""行き先の規則（router）と、4つの行き先を使う中継の流れのテスト。AI は偽物（実際には送らない）。"""
import json
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
import unittest

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE.parent.parent / "hub"))

import router  # noqa: E402
from router import (CHATGPT, CLAUDE_CHAT, CLAUDE_CODE, CODEX_EP, CONSULT, DONE, IMPLEMENT, PLAN, REVIEW,  # noqa: E402
                    STOP, RoundState)
from relay import Relay, RelayStopped  # noqa: E402
from case_guide import CLAUDE, CODEX  # noqa: E402
from workspace_hub import CaseStore  # noqa: E402

ALL = {CLAUDE_CHAT, CLAUDE_CODE, CHATGPT, CODEX_EP}


class RouterTests(unittest.TestCase):
    def state(self, implementer=CLAUDE, available=ALL, **kw):
        reviewer = CODEX if implementer == CLAUDE else CLAUDE
        return RoundState(implementer, reviewer, available=set(available), **kw)

    def test_plan_goes_to_the_other_vendors_chat(self):
        d = router.first_step(self.state(CLAUDE))
        self.assertEqual((d.step, d.endpoint), (PLAN, CHATGPT))          # Claude Code が実装 → ChatGPT が計画
        self.assertIn("別の視点", d.reason)
        d = router.first_step(self.state(CODEX))
        self.assertEqual((d.step, d.endpoint), (PLAN, CLAUDE_CHAT))      # Codex が実装 → Claude が計画
        d = router.first_step(self.state(CLAUDE, {CLAUDE_CHAT, CLAUDE_CODE, CODEX_EP}))
        self.assertEqual(d.endpoint, CLAUDE_CHAT)                         # 別の会社がなければ同じ会社のチャット
        d = router.first_step(self.state(CLAUDE, {CLAUDE_CODE, CODEX_EP}))
        self.assertEqual((d.step, d.endpoint), (IMPLEMENT, CLAUDE_CODE))  # チャットがなければ計画を省く
        d = router.first_step(self.state(CLAUDE, plan_first=False))
        self.assertEqual(d.step, IMPLEMENT)
        d = router.first_step(self.state(CLAUDE, {CLAUDE_CODE, CHATGPT}))
        self.assertEqual(d.step, STOP)                                    # レビュー担当の行き先がない

    def test_standard_flow_follows_roles(self):
        s = self.state(CODEX)
        self.assertEqual(router.after(s, PLAN, "PLANNED", CLAUDE_CHAT).endpoint, CODEX_EP)
        d = router.after(s, IMPLEMENT, "READY_FOR_REVIEW", CODEX_EP)
        self.assertEqual((d.step, d.endpoint), (REVIEW, CLAUDE_CODE))
        d = router.after(s, REVIEW, "CHANGES_REQUESTED", CLAUDE_CODE)
        self.assertEqual((d.step, d.endpoint), (IMPLEMENT, CODEX_EP))
        self.assertEqual(router.after(s, REVIEW, "APPROVED", CLAUDE_CODE).step, DONE)
        self.assertEqual(router.after(s, IMPLEMENT, "BLOCKED", CODEX_EP).step, STOP)
        self.assertEqual(router.after(s, IMPLEMENT, "APPROVED", CODEX_EP).step, STOP)   # 想定外の印

    def test_consult_proposal_is_accepted_within_limits_and_answer_returns(self):
        s = self.state(CLAUDE)
        for _ in range(router.MAX_CONSULTS):
            d = router.after(s, IMPLEMENT, "CONSULT", CLAUDE_CODE)
            self.assertEqual((d.step, d.endpoint), (CONSULT, CHATGPT))   # 相談も別の会社のチャットへ
            back = router.after(s, CONSULT, "ANSWERED", CHATGPT)
            self.assertEqual((back.step, back.endpoint), (IMPLEMENT, CLAUDE_CODE))
        d = router.after(s, IMPLEMENT, "CONSULT", CLAUDE_CODE)
        self.assertEqual((d.step, d.endpoint), (IMPLEMENT, CLAUDE_CODE))  # 上限を超えたら断る
        self.assertIn("上限", d.reason)
        s = self.state(CLAUDE)
        d = router.after(s, REVIEW, "CONSULT", CODEX_EP)
        self.assertEqual((d.step, d.endpoint), (CONSULT, CLAUDE_CHAT))   # レビュー担当（Codex）の相談は Claude へ
        self.assertEqual(router.after(s, CONSULT, "ANSWERED", CLAUDE_CHAT).endpoint, CODEX_EP)
        s = self.state(CLAUDE, {CLAUDE_CODE, CODEX_EP})
        self.assertIn("用意されていない", router.after(s, IMPLEMENT, "CONSULT", CLAUDE_CODE).reason)

    def test_replan_proposal_and_limits(self):
        s = self.state(CLAUDE)
        s.plans = 1
        d = router.after(s, IMPLEMENT, "REPLAN", CLAUDE_CODE)
        self.assertEqual((d.step, d.endpoint), (PLAN, CHATGPT))
        s.plans = router.MAX_PLANS
        self.assertEqual(router.after(s, IMPLEMENT, "REPLAN", CLAUDE_CODE).step, STOP)

    def test_review_limit(self):
        s = self.state(CLAUDE)
        s.reviews = 3
        self.assertEqual(router.after(s, REVIEW, "CHANGES_REQUESTED", CODEX_EP, max_reviews=4).step, STOP)


class FakeAI:
    def __init__(self, name, replies):
        self.name, self.replies, self.received = name, list(replies), []

    def describe(self):
        return self.name

    def send(self, prompt, role, should_stop=None):
        self.received.append((role, prompt))
        return self.replies.pop(0)


class FourEndpointFlowTests(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.store = CaseStore(Path(temp.name) / "data" / "cases")
        self.case_id = self.store.create("4者", "目的の説明", "完成の目安", plan="claude-implements")["id"]
        self.root = Path(temp.name)

    def relay(self, adapters, **kw):
        return Relay(self.store, self.case_id, self.root, adapters, stamp="r", head=lambda: "base", **kw)

    def events(self, run_dir):
        return [json.loads(l) for l in (run_dir / "events.jsonl").read_text(encoding="utf-8").splitlines()]

    def test_plan_implement_consult_review(self):
        chatgpt = FakeAI("chatgpt", ["方針：小さく\nRELAY: PLANNED", "こうするとよい\nRELAY: ANSWERED"])
        claude_chat = FakeAI("claude-chat", [])
        code = FakeAI("claude-code", ["質問：AとBどちら？\nRELAY: CONSULT", "実装した\nRELAY: READY_FOR_REVIEW"])
        codex = FakeAI("codex", ["よい\nRELAY: APPROVED"])
        run_dir = self.relay({CHATGPT: chatgpt, CLAUDE_CHAT: claude_chat, CLAUDE_CODE: code, CODEX_EP: codex}).run("足す")
        # 計画は別の会社（ChatGPT）、チャットにはファイルを見ない前提と案件の目的が伝わる
        self.assertEqual(chatgpt.received[0][0], "planner")
        self.assertIn("目的の説明", chatgpt.received[0][1])
        self.assertIn("ファイルを見たり", chatgpt.received[0][1])
        self.assertIn("方針：小さく", code.received[0][1])                  # 計画が実装担当に届く
        self.assertIn("質問：AとBどちら？", chatgpt.received[1][1])          # 相談が届く
        self.assertIn("こうするとよい", code.received[1][1])                # 答えが実装担当に戻る
        self.assertIn("実装した", codex.received[0][1])
        self.assertEqual(claude_chat.received, [])
        routes = [e["text"] for e in self.events(run_dir) if e["kind"] == "route"]
        self.assertEqual(len(routes), 6)  # 計画→実装→相談→実装→レビュー→終了
        self.assertTrue(all("：" in r for r in routes))                  # 毎回、理由つきで記録
        self.assertEqual(self.store.roles(self.case_id)["plan"], "codex-implements")

    def test_last_sent_relay_id_is_remembered_across_runs(self):
        from relay import AppAdapter
        sent = []

        def app(side, title, marker):
            def call(request):
                if request["action"] == "send":
                    sent.append((side, request["verify"], request["nonce"]))
                    return {"ok": True}
                nonce = [n for s, v, n in sent if s == side][-1]
                return {"ok": True, "bounded": True, "text": f"relay-id: {nonce}\nok\nRELAY: {marker} {nonce}"}
            return AppAdapter(side, title, call=call, sleep=lambda s: None, clock=lambda: 0, stable=0,
                              app="codex" if side == "Codex" else "claude", records_factory=lambda *a: None)
        for _ in range(2):
            adapters = {CLAUDE_CODE: app("Claude Code", "実装", "READY_FOR_REVIEW"), CODEX_EP: app("Codex", "レビュー", "APPROVED")}
            self.store.set_roles(self.case_id, "claude-implements", self.store.roles(self.case_id)["revision"])
            self.relay(adapters, plan_first=False).run("x")
        codex = [(v, n) for s, v, n in sent if s == "Codex"]
        self.assertIsNone(codex[0][0])                 # 初めての実行では、確かめる relay-id がない
        self.assertEqual(codex[1][0], codex[0][1])     # 次の実行では、前の実行で Codex に送った relay-id で確かめる

    def test_rejected_consult_is_explained_to_the_same_ai(self):
        code = FakeAI("claude-code", ["相談したい\nRELAY: CONSULT", "自分で決めた\nRELAY: READY_FOR_REVIEW"])
        codex = FakeAI("codex", ["よい\nRELAY: APPROVED"])
        self.relay({CLAUDE_CODE: code, CODEX_EP: codex}).run("足す")          # チャットなし：計画も相談もできない
        self.assertIn("断られました", code.received[1][1])

    def test_reviewer_replan_reason_reaches_the_planner(self):
        chatgpt = FakeAI("chatgpt", ["計画\nRELAY: PLANNED", "計画2\nRELAY: PLANNED"])
        code = FakeAI("claude-code", ["実装\nRELAY: READY_FOR_REVIEW", "実装2\nRELAY: READY_FOR_REVIEW"])
        codex = FakeAI("codex", ["依頼の前提が違う\nRELAY: REPLAN", "よい\nRELAY: APPROVED"])
        self.relay({CHATGPT: chatgpt, CLAUDE_CODE: code, CODEX_EP: codex}).run("x")
        self.assertIn("依頼の前提が違う", chatgpt.received[1][1])          # レビュー担当のやり直しの理由も届く

    def test_final_line_marker_only(self):
        from relay import final_line_marker
        self.assertEqual(final_line_marker("本文\nRELAY: APPROVED"), "APPROVED")
        self.assertEqual(final_line_marker("本文\n`RELAY: APPROVED`\n"), "APPROVED")
        self.assertIsNone(final_line_marker("RELAY: APPROVED x\n引用の後の本文"))   # 引用の中の印は数えない
        self.assertIsNone(final_line_marker("RELAY: APPROVED です"))

    def test_no_plan_option_and_replan_stop(self):
        chatgpt = FakeAI("chatgpt", ["計画\nRELAY: PLANNED", "計画2\nRELAY: PLANNED"])
        code = FakeAI("claude-code", ["不明確\nRELAY: REPLAN", "まだ不明確\nRELAY: REPLAN"])
        with self.assertRaisesRegex(RelayStopped, "やり直し"):
            self.relay({CHATGPT: chatgpt, CLAUDE_CODE: code, CODEX_EP: FakeAI("codex", [])}).run("x")
        self.assertIn("不明確", chatgpt.received[1][1])                    # やり直しの理由が計画担当に届く
        code2 = FakeAI("claude-code", ["実装\nRELAY: READY_FOR_REVIEW"])
        chatgpt2 = FakeAI("chatgpt", [])
        self.relay({CHATGPT: chatgpt2, CLAUDE_CODE: code2, CODEX_EP: FakeAI("codex", ["よい\nRELAY: APPROVED"])},
                   plan_first=False).run("x")
        self.assertEqual(chatgpt2.received, [])


if __name__ == "__main__":
    unittest.main()
