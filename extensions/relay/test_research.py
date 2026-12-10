"""Git なしの一時案件で研究用中継の承認境界を検証する。実アプリは呼ばない。"""
from pathlib import Path
import sys
import shutil
import subprocess
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "hub"))
from workspace_hub import CaseStore
from session import Session
from research import ResearchRelay
from relay import CHATGPT, CLAUDE_CHAT, AppAdapter, RelayStopped, main
from test_relay import Clock


class Chat:
    def __init__(self, replies, hook=None):
        self.replies, self.hook, self.received = iter(replies), hook, []

    def send(self, prompt, role, should_stop=None):
        self.received.append(prompt)
        if self.hook:
            self.hook()
        body, marker = next(self.replies)
        nonce = prompt.splitlines()[0].split(": ", 1)[1]
        return f"RESEARCH_BEGIN {nonce}\n{body}\nRELAY: {marker} {nonce}"


class ResearchTests(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.store = CaseStore(self.root / "cases")
        self.case_id = self.store.create("調査", "目的")["id"]
        self.session = Session(self.case_id, self.store)
        self.token = self.root / "session.token"
        self.session.start("Codex research test", self.token)
        self.case = self.store.folder(self.case_id)

    def relay(self, author=None, reviewer=None, **options):
        return ResearchRelay(self.store, self.case_id, {
            CHATGPT: author or Chat([("初稿", "READY_FOR_REVIEW")]),
            CLAUDE_CHAT: reviewer or Chat([("承認", "APPROVED")])}, self.token,
            stamp="test-run", **options)

    def assert_no_final(self):
        self.assertFalse(list((self.case / "outputs").glob("research-*.md")))

    def test_revision_is_reviewed_and_only_approved_text_is_saved(self):
        roles = (self.case / "ROLES.json").read_bytes()
        author = Chat([("初稿", "READY_FOR_REVIEW"),
                       ("修正稿 https://example.com 2026-12-10 未確認事項なし", "READY_FOR_REVIEW")])
        reviewer = Chat([("確認日を追加", "CHANGES_REQUESTED"), ("承認", "APPROVED")])
        with patch("subprocess.run", side_effect=AssertionError("Git等の外部コマンドは禁止")):
            target = self.relay(author, reviewer).run("比較")
        self.assertEqual(target.read_text(encoding="utf-8"), "修正稿 https://example.com 2026-12-10 未確認事項なし\n")
        self.assertIn("確認日を追加", author.received[1])
        self.assertIn("修正稿", reviewer.received[1])
        self.assertEqual(roles, (self.case / "ROLES.json").read_bytes())
        self.assertTrue(self.session.view(self.token)["mine"])
        self.assertFalse((self.case / "relay" / "RUNNING").exists())
        with self.assertRaises(FileExistsError):
            self.relay().run("再実行")
        self.assertIn("修正稿", target.read_text(encoding="utf-8"))

    def test_limits_and_bad_markers_keep_drafts_without_final(self):
        for marker in ("CHANGES_REQUESTED", "BLOCKED", "PLANNED"):
            with self.subTest(marker=marker):
                relay = self.relay(reviewer=Chat([("要確認", marker)]), max_reviews=1)
                relay.run_id = marker.replace("_", "-")
                relay.run_dir = relay.relay_dir / relay.run_id
                with self.assertRaises(RelayStopped):
                    relay.run("比較")
                self.assertTrue((relay.run_dir / "draft-1.md").exists())
                self.assertIn('"kind": "stop"', (relay.run_dir / "events.jsonl").read_text(encoding="utf-8"))
                self.assert_no_final()

    def test_pause_after_approval_prevents_publication(self):
        relay = self.relay(reviewer=Chat([("承認", "APPROVED")], self.session.editing.request_pause))
        with self.assertRaises(RelayStopped):
            relay.run("比較")
        self.assert_no_final()
        self.assertFalse((relay.relay_dir / "RUNNING").exists())

    def test_no_claim_or_existing_lock_prevents_send(self):
        relay = self.relay()
        self.token.write_text("wrong", encoding="utf-8")
        with self.assertRaises(RelayStopped):
            relay.run("比較")
        self.assertFalse(relay.relay_dir.exists())

    def test_current_nonce_and_final_line_are_required(self):
        for text in ("稿\nRELAY: READY_FOR_REVIEW", "稿\nRELAY: READY_FOR_REVIEW stale"):
            relay = self.relay()
            relay.adapters[CHATGPT].send = lambda *args, **kwargs: text
            with self.assertRaises(RelayStopped):
                relay.run("比較")
            self.assert_no_final()

    def test_truncated_reply_without_beginning_cannot_be_approved(self):
        relay = self.relay()
        def truncated(prompt, *args, **kwargs):
            nonce = prompt.splitlines()[0].split(": ", 1)[1]
            return f"途中からの稿\nRELAY: READY_FOR_REVIEW {nonce}"
        relay.adapters[CHATGPT].send = truncated
        with self.assertRaises(RelayStopped):
            relay.run("比較")
        self.assert_no_final()

    def test_content_before_begin_marker_is_not_silently_dropped(self):
        relay = self.relay()
        original = relay.adapters[CHATGPT].send
        relay.adapters[CHATGPT].send = lambda *args, **kwargs: "捨ててはいけない本文\n" + original(*args, **kwargs)
        with self.assertRaises(RelayStopped):
            relay.run("比較")
        self.assert_no_final()

    def test_write_failure_and_existing_output_never_leave_partial_final(self):
        target = self.root / "final.md"
        with patch("research.os.fsync", side_effect=OSError("disk full")):
            with self.assertRaises(OSError):
                ResearchRelay.save_new(target, "全文")
        self.assertFalse(target.exists())
        self.assertFalse(list(self.root.glob("*.pending")))
        target.write_text("既存稿", encoding="utf-8")
        with self.assertRaises(FileExistsError):
            ResearchRelay.save_new(target, "別の稿")
        self.assertEqual(target.read_text(encoding="utf-8"), "既存稿")

    def test_streaming_marker_requires_explicit_completion_and_keeps_trailing_text(self):
        clock = Clock()
        screens = []
        def call(req):
            if req['action'] == 'send':
                return {'ok': True}
            screens.append(clock.value)
            nonce = 'test-nonce'
            body = f'RESEARCH_BEGIN {nonce}\n稿\nRELAY: READY_FOR_REVIEW {nonce}'
            # 安定時間を過ぎても、生成中は完了扱いしない。
            return {'text': body + ('\n印の後に本文' if clock.value >= 8 else ''),
                    'response_complete': clock.value >= 8}
        def sleep(seconds):
            clock.value += seconds
        adapter = AppAdapter('ChatGPT', '調査', kind='chat', call=call, sleep=sleep, clock=clock,
                             require_complete=True, stable=2)
        reply = adapter.send('relay-id: test-nonce', 'author')
        self.assertGreaterEqual(clock.value, 10)
        self.assertTrue(reply.endswith('印の後に本文'))

    def test_stale_completion_never_accepts_current_reply(self):
        clock = Clock()
        def sleep(seconds):
            clock.value += seconds
        def call(req):
            return {'text': 'RESEARCH_BEGIN nonce\n稿\nRELAY: READY_FOR_REVIEW nonce',
                    'response_complete': True}
        adapter = AppAdapter('ChatGPT', '調査', kind='chat', call=call, sleep=sleep, clock=clock,
                             require_complete=True, stable=2, idle_timeout=6)
        with self.assertRaisesRegex(RelayStopped, '未完了→完了'):
            adapter.send('relay-id: nonce', 'author')

    def test_reply_envelope_rejects_extra_content_and_duplicate_begin_but_allows_speaker(self):
        for variant in ('tail', 'duplicate', 'speaker'):
            relay = self.relay()
            relay.run_id = variant
            relay.run_dir = relay.relay_dir / variant
            original = relay.adapters[CHATGPT].send
            def reply(*args, **kwargs):
                text = original(*args, **kwargs)
                if variant == 'tail':
                    return text + '\n印の後に本文'
                if variant == 'duplicate':
                    return text.splitlines()[0] + '\n' + text
                return 'ChatGPT\n' + text
            relay.adapters[CHATGPT].send = reply
            if variant == 'speaker':
                self.assertTrue(relay.run('比較').is_file())
            else:
                with self.assertRaises(RelayStopped):
                    relay.run('比較')
                self.assert_no_final()

    def test_existing_run_lock_is_not_removed_and_deadline_stops(self):
        relay = self.relay()
        relay.relay_dir.mkdir()
        lock = relay.relay_dir / "RUNNING"
        lock.write_text("other-run", encoding="utf-8")
        with self.assertRaises(RelayStopped):
            relay.run("比較")
        self.assertEqual(lock.read_text(encoding="utf-8"), "other-run")
        lock.unlink()
        relay.clock = lambda: relay.started + relay.max_minutes * 60 + 1
        with self.assertRaises(RelayStopped):
            relay.run("比較")
        self.assert_no_final()

    def test_lock_metadata_failure_cleans_own_lock_and_preserves_original_error(self):
        relay = self.relay()
        with patch('research.json.dump', side_effect=OSError('metadata write failed')):
            with self.assertRaisesRegex(OSError, 'metadata write failed'):
                relay.run('比較')
        self.assertFalse((relay.relay_dir / 'RUNNING').exists())
        self.assert_no_final()

    def test_endpoint_mismatch_cannot_publish_or_retry(self):
        relay = self.relay()
        with patch.object(relay.adapters[CHATGPT], "send", side_effect=RelayStopped("宛先が不一致")) as send:
            with self.assertRaises(RelayStopped):
                relay.run("比較")
        self.assertEqual(send.call_count, 1)
        self.assert_no_final()
        self.assertFalse((relay.relay_dir / "RUNNING").exists())

    def test_cli_rejects_unsupported_connection(self):
        with self.assertRaises(SystemExit) as error:
            main(["research", "--case", self.case_id, "--token-file", str(self.token),
                  "--task", "比較", "--chatgpt-title", "調査", "--claude-chat-title", "レビュー", "--mode", "cli"])
        self.assertEqual(error.exception.code, 2)

    @unittest.skipUnless(shutil.which('powershell.exe'), 'Windows PowerShell is required')
    def test_completion_only_accepts_status_notifications_with_fake_objects(self):
        # 判定式のみ。UIA/Win32/本体スクリプト/実アプリは呼ばない。
        source = Path(__file__).with_name('uia_relay.ps1').read_text(encoding='utf-8-sig')
        begin = source.index('        $completeNames =')
        block = source[begin:source.index('        Restore-UserWindow', begin)]
        harness = r'''
Add-Type 'public static class FakeCT { public static string Text="text"; public static string StatusBar="status"; public static string Button="button"; }'
$CT=[FakeCT]
function Find-All($root,$kind) { return @($root.Children | Where-Object { $_.Kind -eq $kind }) }
$complete=[pscustomobject]@{Kind='text';Current=[pscustomobject]@{Name='Claude が応答を完了しました'}}
$status=[pscustomobject]@{Kind='status';Children=@($complete)}
$stop=[pscustomobject]@{Kind='button';Current=[pscustomobject]@{Name='応答を停止'}}
foreach($mode in @('quote','status','stopping','disabled')) {
  $req=[pscustomobject]@{completion_check=($mode -ne 'disabled')}
  $doc=[pscustomobject]@{Children=$(if($mode -eq 'quote'){@($complete)}else{@($status)})}
  $window=[pscustomobject]@{Children=$(if($mode -eq 'stopping'){@($stop)}else{@()})}
  __BLOCK__
  if($responseComplete -ne ($mode -eq 'status')) {throw "wrong completion: $mode"}
}
'''.replace('__BLOCK__', block)
        path = self.root / 'fake-completion.ps1'
        path.write_text(harness, encoding='utf-8-sig')
        result = subprocess.run(['powershell.exe', '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(path)],
                                capture_output=True, text=True, encoding='utf-8', errors='replace')
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
