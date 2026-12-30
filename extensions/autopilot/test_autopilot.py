"""自動運転（autopilot）のテスト。中継・時計・プロセスの生存確認は偽物に差し替える（AI は呼ばない）。"""
from datetime import datetime, timedelta
import json
import hashlib
import subprocess
import os
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
import unittest
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE.parent.parent / "hub"))

import autopilot  # noqa: E402
from autopilot import Autopilot, ClaudeToken, Refused  # noqa: E402
from case_editing import CaseEditing  # noqa: E402
from workspace_hub import CaseStore  # noqa: E402

NIGHT = datetime(2026, 12, 16, 23, 30)
DAY = datetime(2026, 12, 16, 14, 0)


class Clock:
    def __init__(self, at):
        self.at = at

    def __call__(self):
        return self.at


class FakeRelay:
    """中継の代わり。終わり方（kind）を選べ、編集権を持ったまま落ちる・RUNNING を残すこともできる。"""

    def __init__(self, test, kind="done", hold_claim=False, leave_running=False, minutes=20, write_result=True):
        self.test, self.kind, self.hold_claim, self.leave_running = test, kind, hold_claim, leave_running
        self.minutes, self.write_result, self.calls = minutes, write_result, []

    def __call__(self, cmd, env, result_file, timeout=None):
        self.calls.append((cmd, env))
        case = cmd[cmd.index("--case") + 1]
        run_id = "20261216-233000-abcd"
        folder = self.test.store.folder(case) / "relay"
        folder.mkdir(exist_ok=True)
        if self.hold_claim:
            CaseEditing(self.test.store, case).acquire(f"Claude Code relay {run_id}")
        if self.leave_running:
            (folder / "RUNNING").write_text(json.dumps({"run": run_id, "pid": 4242}), encoding="utf-8")
        self.test.clock.at += timedelta(minutes=self.minutes)
        if self.write_result:
            outcome = "done" if self.kind == "done" else ("started" if self.kind == "started" else "stopped")
            Path(result_file).write_text(json.dumps({"outcome": outcome, "kind": self.kind, "reason": f"理由 {self.kind}",
                                                     "run_id": run_id, "run_dir": str(folder / run_id)}), encoding="utf-8")
        return 4242, 0 if self.kind == "done" else 1, "出力"


def dead(pid):
    return None


class AutopilotTests(unittest.TestCase):
    def setUp(self):
        self.tmp = TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.store = CaseStore(self.root / "data" / "cases")
        self.case = self.store.create("試験", "目的", plan="claude-implements")["id"]
        self.case2 = self.store.create("試験2", "目的", plan="claude-implements")["id"]
        self.project = self.root / "repo"
        self.project.mkdir()
        self.clock = Clock(NIGHT)
        self.relay = FakeRelay(self)
        self.token = ClaudeToken(self.root / "secrets", clock=self.clock,
                                 protector=lambda folder: Path(folder).mkdir(parents=True, exist_ok=True))
        self.pilot = self.make()
        self.pilot.schedule_add(self.case, str(self.project))

    def tearDown(self):
        self.tmp.cleanup()

    @unittest.skipUnless(os.environ.get("AI_ORG_TEST_QUEUE_HOME"), "optional Go planner")
    def test_queue_real_planner_fake_relay(self):
        def git(*args):
            subprocess.run(["git", "-C", str(self.project), "-c", "user.name=test", "-c",
                            "user.email=test@example.invalid", "-c", "commit.gpgsign=false",
                            "-c", "core.hooksPath=" + str(self.project / "no-hooks"), *args],
                           check=True, stdout=subprocess.PIPE)
        git("init", "-q")
        (self.project / ".ai-org.json").write_text(json.dumps({"case": self.case}))
        git("add", ".ai-org.json")
        git("commit", "-qm", "fixture")
        p = self.pilot
        p.schedule_remove(self.case)
        self.clock.at = datetime.now()
        self.relay.minutes = 0
        p.set_limits({"windows": [{"start": s, "end": e, "mode": "unattended"}
                                  for s, e in [("00:00", "12:00"), ("12:00", "00:00")]]})
        base = "queue-" + self.case
        p.write_json(base + ".json", {"case": self.case, "project": str(self.project), "steps": [
            {"id": "first", "task": "one"}, {"id": "second", "task": "two"},
            {"id": "third", "task": "three"}]})
        digest = hashlib.sha256((p.root / (base + ".json")).read_bytes()).hexdigest()
        p.write_json(base + ".state.json", dict(digest=digest, next=0, pending=""))
        with mock.patch.object(autopilot, "HOME", Path(os.environ["AI_ORG_TEST_QUEUE_HOME"])):
            self.assertEqual(p.queued_tick(self.case, True)["action"], "would_run")
            self.assertFalse(self.relay.calls)
            reserve = p.save_pending

            def lost_response(case, plan, run):
                self.assertTrue(reserve(case, plan, run))
                return False

            with mock.patch.object(p, "save_pending", side_effect=lost_response):
                self.assertEqual(p.queued_tick(self.case)["why"], "changed")
            self.assertEqual(p.queued_tick(self.case)["why"], "interrupted")
            self.assertFalse(self.relay.calls)
            # Reset only this isolated fixture after checking that no runner started.
            p.write_json(base + ".state.json", dict(digest=digest, next=0, pending=""))

            def late_change(case, plan, run):
                self.assertTrue(reserve(case, plan, run))
                git("commit", "--allow-empty", "-qm", "changed after reservation")
                return True

            with mock.patch.object(p, "save_pending", side_effect=late_change):
                self.assertEqual(p.queued_tick(self.case)["why"], "interrupted")
            self.assertEqual(p.queued_tick(self.case)["why"], "interrupted")
            self.assertFalse(self.relay.calls)
            self.assertFalse(p.records(self.clock().date()))
            p.write_json(base + ".state.json", dict(digest=digest, next=0, pending=""))

            def conflicting_result(case, plan, run):
                self.collision = p.root / "results" / (run + ".json")
                self.collision.write_bytes(b"existing")
                return reserve(case, plan, run)

            with mock.patch.object(p, "save_pending", side_effect=conflicting_result):
                self.assertEqual(p.queued_tick(self.case)["why"], "changed")
            self.assertEqual(self.collision.read_bytes(), b"existing")
            self.assertFalse(self.relay.calls)
            self.assertTrue(p.queued_tick(self.case)["advanced"])
            self.assertIn("--task=one", self.relay.calls[0][0])
            journal = p.records(self.clock().date())
            mirror = (self.store.folder(self.case) / "autopilot.jsonl").read_text(encoding="utf-8")
            self.assertEqual([r["event"] for r in journal], ["start", "end"])
            self.assertEqual(journal, [json.loads(line) for line in mirror.splitlines()])
            p.stop()
            self.assertEqual(p.queued_tick(self.case)["why"], "stopped")
            p.resume()
            self.assertEqual(p.drain(self.case)["completed"], 2)
            self.assertIn("--task=two", self.relay.calls[1][0])
            self.assertIn("--task=three", self.relay.calls[2][0])
            self.assertEqual(p.drain(self.case)["why"], "complete")
            p.set_limits({"max_runs_per_case_per_day": 4})
            p.write_json(base + ".state.json", dict(digest=digest, next=2, pending=""))
            self.relay.write_result = False
            self.assertEqual(p.drain(self.case)["completed"], 0)
            self.assertEqual(p.queued_tick(self.case)["why"], "interrupted")
            self.assertEqual(len(self.relay.calls), 4)

    def test_collision_after_start_record(self):
        p = self.pilot
        plan = dict(step="first", digest="example", next=0)
        name = f"queue-{self.case}.state.json"
        entry = dict(case=self.case, project=str(self.project), task="example")
        append = p.append

        def reserve(case, plan, run):
            p.write_json(name, dict(digest="example", next=0, pending=run))
            return True

        def collide(record, case):
            append(record, case)
            if record["event"] == "start":
                self.collision = p.root / "results" / (record["run_id"] + ".json")
                self.collision.write_bytes(b"existing")

        with mock.patch.object(p, "end_pending", side_effect=lambda record, c: p.append(record, c) or True), mock.patch.object(
                p, "begin_pending", side_effect=lambda c, plan, run, record: p.append(record, c) or True), mock.patch.object(
                p, "save_pending", side_effect=reserve), mock.patch.object(
                p, "queue_plan", return_value=plan), mock.patch.object(
                p, "append", side_effect=collide), mock.patch.object(
                p, "clean_up") as cleanup, mock.patch.object(p, "blockers", return_value=[]):
            result = p.run(entry, "unattended", 60, p.limits(), self.clock(), [], plan)
        self.assertEqual(result["why"], "interrupted")
        self.assertEqual(self.collision.read_bytes(), b"existing")
        self.assertFalse(self.relay.calls)
        cleanup.assert_not_called()
        self.assertTrue(p.hold_path(self.case).exists())
        self.assertTrue(p.read_json(name, {})["pending"])
        self.assertEqual([r["event"] for r in p.records(self.clock().date())], ["start", "end"])

    def check_late_change(self, action):
        p = self.pilot
        plan = dict(step="first", digest="example", next=0)
        name = f"queue-{self.case}.state.json"

        def change(*args):
            if action == "stop":
                p.stop()
            if action == "hold":
                p.hold(self.case, "test", "test", "sample")
            if action == "lock":
                p.update_lock(dict(run_id="other"))
            if action == "state":
                p.write_json(name, dict(digest="example", next=0, pending="other"))
            return dict(digest="example", next=1, pending="")

        entry = dict(case=self.case, project=str(self.project), task="example")
        def reserve(case, plan, run):
            p.write_json(name, dict(digest="example", next=0, pending=run))
            return True

        with mock.patch.object(p, "end_pending", side_effect=lambda record, c: p.append(record, c) or True), mock.patch.object(
                p, "begin_pending", side_effect=lambda c, plan, run, record: p.append(record, c) or True), mock.patch.object(
                p, "save_pending", side_effect=reserve), mock.patch.object(
                p, "queue_plan", return_value=plan), mock.patch.object(
                p, "confirm_queue", side_effect=change) as confirm, mock.patch.object(p, "blockers", return_value=[]):
            result = p.run(entry, "unattended", 60, p.limits(), self.clock(), [], plan)
        confirm.assert_called_once()
        self.assertNotIn("advanced", result)
        self.assertTrue(p.read_json(name, {})["pending"])
        if action == "lock":
            self.assertEqual(p.read_lock(), dict(run_id="other"))

    def test_late_stop(self):
        self.check_late_change("stop")

    def test_late_hold(self):
        self.check_late_change("hold")

    def test_late_lock(self):
        self.check_late_change("lock")

    def test_late_state(self):
        self.check_late_change("state")

    def make(self, **kw):
        options = {"clock": self.clock, "runner": self.relay, "started": dead, "binding": lambda project: None,
                   "claude_token": self.token}
        options.update(kw)
        return Autopilot(self.store, **options)

    def lines(self, case=None):
        path = (self.store.folder(case) / "autopilot.jsonl") if case else (self.pilot.runs / "2026-12-16.jsonl")
        return [json.loads(line) for line in path.read_text(encoding="utf-8").splitlines()]

    # 時間帯・モード -------------------------------------------------------------
    def test_runs_in_window_with_unattended_relay_and_records(self):
        result = self.pilot.tick()
        self.assertEqual(result["action"], "ran")
        self.assertEqual(result["kind"], "done")
        cmd, env = self.relay.calls[0]
        self.assertEqual(cmd[cmd.index("--mode") + 1], "cli")
        self.assertIn("--unattended", cmd)
        self.assertIn("--next", cmd)
        self.assertEqual(cmd[cmd.index("--max-minutes") + 1], "60")
        self.assertTrue(env[autopilot.RUN_ENV])
        self.assertEqual([r["event"] for r in self.lines()], ["start", "end"])
        self.assertEqual(self.lines(self.case)[-1]["minutes"], 20)
        self.assertFalse(self.pilot.lock_file.exists())
        self.assertFalse(self.pilot.hold_path(self.case).exists())

    def test_outside_window_does_nothing(self):
        self.clock.at = DAY
        self.assertEqual(self.pilot.tick()["action"], "none")
        self.assertEqual(self.relay.calls, [])

    def test_watch_mode_and_task_are_passed(self):
        self.pilot.schedule_add(self.case, str(self.project), task="README を整える", mode="watch", rounds=2)
        self.pilot.tick()
        cmd = self.relay.calls[0][0]
        self.assertNotIn("--unattended", cmd)
        self.assertIn("--task=README を整える", cmd)
        self.assertEqual(cmd[cmd.index("--rounds") + 1], "2")

    def test_day_window_can_be_added(self):
        self.pilot.set_limits({"windows": [{"start": "09:00", "end": "18:00", "mode": "watch"}]})
        self.clock.at = DAY
        self.pilot.tick()
        self.assertNotIn("--unattended", self.relay.calls[0][0])

    # 止める・保留 ----------------------------------------------------------------
    def test_failures_hold_the_case_until_the_user_releases_it(self):
        self.pilot.set_limits({"max_runs_per_day": 48, "max_runs_per_case_per_day": 48, "max_minutes_per_day": 1440})
        for kind in ("usage_limit", "auth", "user_stop", "blocked", "error", "started"):
            with self.subTest(kind=kind):
                self.relay.kind = kind
                result = self.pilot.tick()
                self.assertTrue(result["hold"])
                self.assertEqual(result["kind"], "crash" if kind == "started" else kind)
                # 翌日も動かさない
                self.clock.at += timedelta(days=1)
                calls = len(self.relay.calls)
                self.assertEqual(self.pilot.tick()["action"], "none")
                self.assertEqual(len(self.relay.calls), calls)
                self.pilot.release_hold(self.case, "確認した")
                self.clock.at = NIGHT

    def test_time_limit_continues_next_slot(self):
        self.relay.kind = "time_limit"
        self.assertFalse(self.pilot.tick()["hold"])
        self.assertEqual(self.pilot.tick()["action"], "ran")

    def test_global_stop_blocks_and_reaches_running_relay(self):
        self.pilot.take_lock({"pid": 1, "started": 7, "case": self.case})
        pilot = self.make(started=lambda pid: 7)
        self.assertEqual(pilot.stop(), [self.case])
        self.assertTrue((self.store.folder(self.case) / "relay" / "STOP").exists())
        self.pilot.lock_file.unlink()
        self.assertEqual(self.pilot.tick()["action"], "none")
        self.assertEqual(self.pilot.resume(), [self.case])
        self.assertFalse((self.store.folder(self.case) / "relay" / "STOP").exists())

    def test_unfinished_version_switch_blocks_a_start(self):
        base = Path(self.pilot.root) / "releases"
        (base / "v1.0.0").mkdir(parents=True)
        pending = base / "release-pending.json"
        pending.write_text("{}", encoding="utf-8")
        with mock.patch.object(autopilot, "HOME", base / "v1.0.0"):
            result = self.pilot.tick()
            self.assertEqual(result["action"], "none")
            self.assertIn("切り替え", result["why"])
            self.assertFalse(self.pilot.lock_file.exists())
            self.assertEqual(self.relay.calls, [])
            pending.unlink()
            history = base / "release-history.jsonl"
            def record(result):
                return json.dumps(dict(At="2026-12-30T00:00:00Z", From="v1.0.0", To="v1.0.1",
                                       Revision="1"*40, Result=result, Changes="")) + "\n"
            for content in ("{", record("begin"), record("begin")+record("manual-intervention")+record("routine-deferred")):
                history.write_text(content, encoding="utf-8")
                self.assertEqual(self.pilot.tick()["action"], "none")
                self.pilot.stop()
                with self.assertRaises(autopilot.Refused):
                    self.pilot.resume()
                self.assertTrue(self.pilot.stop_file.exists())
                self.pilot.stop_file.unlink()
            history.write_text(content+record("recovered"), encoding="utf-8")
            self.assertEqual(self.pilot.tick()["action"], "ran")

    def test_case_pause_stop_file_and_claim_block(self):
        relay_stop = self.store.folder(self.case) / "relay" / "STOP"
        relay_stop.parent.mkdir()
        relay_stop.write_text("x", encoding="utf-8")
        self.assertIn("停止ファイル", self.pilot.tick()["skipped"][0]["reasons"][0])
        relay_stop.unlink()
        token = CaseEditing(self.store, self.case).acquire("Claude Code 対話")
        self.assertEqual(self.pilot.tick()["action"], "none")
        CaseEditing(self.store, self.case).release(token)
        CaseEditing(self.store, self.case).request_pause()
        self.assertIn("一時停止", " ".join(self.pilot.tick()["skipped"][0]["reasons"]))
        self.assertEqual(self.relay.calls, [])

    def test_binding_mismatch_blocks(self):
        pilot = self.make(binding=lambda project: self.case2)
        self.assertIn("別の案件", " ".join(pilot.tick()["skipped"][0]["reasons"]))

    # 後片付け --------------------------------------------------------------------
    def test_leftover_claim_and_running_of_this_run_are_cleaned(self):
        self.relay.kind, self.relay.hold_claim, self.relay.leave_running = "error", True, True
        result = self.pilot.tick()
        self.assertIsNone(CaseEditing(self.store, self.case).current())
        self.assertFalse((self.store.folder(self.case) / "relay" / "RUNNING").exists())
        self.assertEqual(len(result["notes"]), 2)
        self.assertTrue(result["hold"])

    def test_other_claims_are_not_touched(self):
        def runner(cmd, env, result_file, timeout=None):
            CaseEditing(self.store, self.case).acquire("Claude Code 対話 1234")
            Path(result_file).write_text(json.dumps({"outcome": "done", "kind": "done", "run_id": "r1"}), encoding="utf-8")
            return 1, 0, ""
        self.make(runner=runner).tick()
        self.assertEqual(CaseEditing(self.store, self.case).current()["agent"], "Claude Code 対話 1234")

    def test_stale_lock_is_recovered_and_case_held(self):
        result_file = self.pilot.root / "results" / "x.json"
        result_file.parent.mkdir(parents=True)
        result_file.write_text(json.dumps({"outcome": "started", "run_id": "r9"}), encoding="utf-8")
        CaseEditing(self.store, self.case).acquire("Codex relay r9")
        self.pilot.take_lock({"pid": 99, "started": 1, "run_id": "a1", "case": self.case, "day": "2026-12-16",
                              "result_file": str(result_file)})
        result = self.pilot.tick()
        self.assertEqual(result["action"], "recovered")
        self.assertIsNone(CaseEditing(self.store, self.case).current())
        self.assertTrue(self.pilot.hold_path(self.case).exists())
        self.assertFalse(self.pilot.lock_file.exists())
        self.assertEqual(self.relay.calls, [])

    def test_stale_lock_waits_while_its_relay_is_alive(self):
        running = self.store.folder(self.case) / "relay" / "RUNNING"
        running.parent.mkdir()
        running.write_text(json.dumps({"run": "r9", "pid": 555}), encoding="utf-8")
        self.pilot.take_lock({"pid": 99, "started": 1, "case": self.case})
        pilot = self.make(started=lambda pid: 5 if pid == 555 else None)
        self.assertIn("中継がまだ動いている", pilot.tick()["why"])
        self.assertTrue(pilot.lock_file.exists())

    def test_live_lock_or_unknown_process_is_left_alone(self):
        self.pilot.take_lock({"pid": 1, "started": 7})
        for started in (lambda pid: 7, lambda pid: "unknown"):
            self.assertEqual(self.make(started=started).tick()["why"], "前の実行が動いている")
        # pid が使い回された（開始時刻が違う）ときは古いロック
        self.assertEqual(self.make(started=lambda pid: 8).tick()["action"], "recovered")

    # 上限 ------------------------------------------------------------------------
    def test_daily_caps_count_by_start_day(self):
        self.pilot.set_limits({"max_runs_per_day": 2, "max_runs_per_case_per_day": 5})
        self.relay.minutes = 1
        self.assertEqual(self.pilot.tick()["action"], "ran")
        self.assertEqual(self.pilot.tick()["action"], "ran")
        self.assertIn("今日の上限", self.pilot.tick()["why"])
        # 日付が変わったら、その日の回数で数え直す（夜をまたぐ実行は開始日に数える）
        self.clock.at = datetime(2026, 12, 17, 0, 30)
        self.assertEqual(self.pilot.tick()["action"], "ran")

    def test_minutes_cap_shortens_last_run(self):
        self.pilot.set_limits({"max_minutes_per_day": 70})
        self.pilot.tick()
        self.pilot.tick()
        cmd = self.relay.calls[1][0]
        self.assertEqual(cmd[cmd.index("--max-minutes") + 1], "50")

    def test_run_without_end_counts_full_minutes(self):
        self.pilot.append({"event": "start", "day": "2026-12-16", "run_id": "x", "case": self.case})
        runs, minutes, per_case = self.pilot.usage(NIGHT, self.pilot.limits())
        self.assertEqual((runs, minutes, per_case[self.case]), (1, 60, 1))

    def test_per_case_cap_moves_to_next_case(self):
        project2 = self.root / "repo2"
        project2.mkdir()
        self.pilot.schedule_add(self.case2, str(project2))
        self.pilot.set_limits({"max_runs_per_case_per_day": 1})
        self.pilot.tick()
        self.pilot.tick()
        cases = [call[0][call[0].index("--case") + 1] for call in self.relay.calls]
        self.assertEqual(cases, [self.case, self.case2])

    # 設定の検査と、実行の中からの変更の拒否 ---------------------------------------------
    def test_broken_settings_fail_closed(self):
        (self.pilot.root / "limits.json").write_text('{"run_minutes": 9999}', encoding="utf-8")
        with self.assertRaises(Refused):
            self.pilot.tick()
        (self.pilot.root / "limits.json").write_text("{", encoding="utf-8")
        with self.assertRaises(Refused):
            self.pilot.tick()
        self.assertEqual(self.relay.calls, [])

    def test_bad_limit_change_is_not_saved(self):
        with self.assertRaises(Refused):
            self.pilot.set_limits({"max_runs_per_day": -1})
        self.assertEqual(self.pilot.limits()["max_runs_per_day"], 6)

    def test_changes_are_refused_inside_a_run(self):
        self.pilot.hold(self.case, "error", "x", "r")
        with mock.patch.object(os, "environ", {**os.environ, autopilot.RUN_ENV: "r"}):
            for call in (lambda: self.pilot.release_hold(self.case), lambda: self.pilot.set_limits({"run_minutes": 10}),
                         lambda: self.pilot.schedule_add(self.case, str(self.project)), self.pilot.resume,
                         lambda: self.pilot.schedule_remove(self.case)):
                with self.assertRaises(Refused):
                    call()
            self.pilot.stop()  # 止めることはできる
        self.assertTrue(self.pilot.stop_file.exists())

    def test_dry_run_does_not_run(self):
        result = self.pilot.tick(dry_run=True)
        self.assertEqual((result["action"], result["mode"]), ("would_run", "unattended"))
        self.assertEqual(self.relay.calls, [])

    def test_status_lists_holds_and_blockers(self):
        self.pilot.hold(self.case, "auth", "ログインが切れた", "r")
        status = self.pilot.status()
        self.assertEqual(status["holds"][0]["kind"], "auth")
        self.assertIn("保留中", status["schedule"][0]["blockers"][0])
        self.assertEqual(status["today"]["max_runs"], 6)

    def test_overnight_window_edges(self):
        limits = self.pilot.limits()
        for hour, minute, inside in ((22, 59, False), (23, 0, True), (3, 0, True), (6, 59, True), (7, 0, False)):
            at = datetime(2026, 12, 17, hour, minute)
            self.assertEqual(self.pilot.active_window(at, limits) is not None, inside, (hour, minute))

    # レビューで見つかった境目 ------------------------------------------------------
    def test_cleanup_failure_still_holds(self):
        self.relay.kind = "usage_limit"
        with mock.patch.object(Autopilot, "clean_up", side_effect=ValueError("処理中")):
            result = self.pilot.tick()
        self.assertTrue(result["hold"])
        self.assertTrue(self.pilot.hold_path(self.case).exists())
        self.relay.kind = "done"
        self.pilot.release_hold(self.case)
        with mock.patch.object(Autopilot, "clean_up", side_effect=OSError("x")):
            result = self.pilot.tick()
        self.assertEqual((result["kind"], result["hold"]), ("cleanup_failed", True))

    def test_runner_timeout_or_launch_failure_holds(self):
        import subprocess
        for error, kind in ((subprocess.TimeoutExpired("x", 1), "timeout"), (OSError("no python"), "crash")):
            def runner(cmd, env, result_file, timeout=None, error=error):
                raise error
            result = self.make(runner=runner).tick()
            self.assertEqual((result["kind"], result["hold"]), (kind, True))
            self.assertFalse(self.pilot.lock_file.exists())
            self.pilot.release_hold(self.case)

    def test_stop_during_tick_start_is_seen_after_lock(self):
        real_take = Autopilot.take_lock

        def take(pilot, info):
            pilot.stop()  # ロックを取る直前に止められた
            real_take(pilot, info)
        with mock.patch.object(Autopilot, "take_lock", take):
            result = self.pilot.tick()
        self.assertIn("停止中", result["why"])
        self.assertEqual(self.relay.calls, [])
        self.assertFalse(self.pilot.lock_file.exists())

    def test_stop_reaches_relay_whose_tick_died(self):
        running = self.store.folder(self.case) / "relay" / "RUNNING"
        running.parent.mkdir()
        running.write_text(json.dumps({"run": "r", "pid": 5}), encoding="utf-8")
        self.pilot.take_lock({"pid": 1, "started": 7, "case": self.case})
        self.assertEqual(self.pilot.stop(), [self.case])
        self.assertTrue((running.parent / "STOP").exists())

    def test_half_written_lock_counts_as_alive_for_a_minute(self):
        self.pilot.root.mkdir(parents=True, exist_ok=True)
        self.pilot.lock_file.write_text("", encoding="utf-8")
        self.clock.at = datetime.now()
        self.pilot.set_limits({"windows": [{"start": "00:00", "end": "23:59", "mode": "unattended"}]})
        if self.clock.at.hour == 23 and self.clock.at.minute == 59:
            self.skipTest("時間帯の境目")
        self.assertEqual(self.pilot.tick()["why"], "前の実行が動いている")
        self.clock.at += timedelta(minutes=5)
        self.assertEqual(self.pilot.tick()["action"], "recovered")

    def test_reused_relay_pid_is_not_alive(self):
        info = {"pid": 5, "at": "2026-12-16T14:00:00+00:00"}
        created = int((datetime.fromisoformat(info["at"]).timestamp() + 11644473600) * 10_000_000)
        if sys.platform == "win32":
            self.assertTrue(autopilot.relay_alive(info, lambda pid: created))
            self.assertFalse(autopilot.relay_alive(info, lambda pid: created + 3600 * 10_000_000))
        self.assertFalse(autopilot.relay_alive(info, dead))

    def test_task_command_is_ascii_and_quoted(self):
        text, cmd = autopilot.task_command(self.pilot)
        self.assertFalse((self.pilot.root / "tick.cmd").exists())  # 表示だけでは書かない
        autopilot.task_command(self.pilot, write=True)
        script = (self.pilot.root / "tick.cmd").read_bytes().decode("ascii")
        self.assertEqual(script, text)
        self.assertIn("tick --log", script)
        self.assertNotIn("chcp", script)
        line = __import__("subprocess").list2cmdline(cmd)
        self.assertIn('"ai-org autopilot"', line)

    def test_broken_hold_file_can_be_released(self):
        self.pilot.holds.mkdir(parents=True)
        self.pilot.hold_path(self.case).write_text("{", encoding="utf-8")
        self.pilot.release_hold(self.case)
        self.assertFalse(self.pilot.hold_path(self.case).exists())

    # Claude の長期トークン ------------------------------------------------------------
    TOKEN = "sk-ant-oat01-" + "a" * 90

    def test_token_is_passed_only_to_the_relay_and_never_shown(self):
        self.pilot.tick()
        self.assertNotIn("CLAUDE_CODE_OAUTH_TOKEN", self.relay.calls[0][1])
        status = self.token.save(" " + self.TOKEN + "\n")
        self.assertEqual((status["saved"], status["days_left"]), (True, 365))
        self.assertNotIn(self.TOKEN, json.dumps(status))
        self.pilot.tick()
        self.assertEqual(self.relay.calls[1][1]["CLAUDE_CODE_OAUTH_TOKEN"], self.TOKEN)
        self.assertNotIn(self.TOKEN, json.dumps(self.pilot.status(), default=str))
        self.assertNotIn(self.TOKEN, (self.pilot.runs / "2026-12-16.jsonl").read_text(encoding="utf-8"))
        self.assertNotIn(self.TOKEN, " ".join(self.relay.calls[1][0]))

    def test_token_format_expiry_clear_and_inside_run(self):
        for bad in ("", "sk-ant-api03-" + "a" * 90, "sk-ant-oat01-short", "sk-ant-oat01-" + "a" * 40, self.TOKEN + " x"):
            with self.assertRaises(Refused):
                self.token.save(bad)
        self.token.save(self.TOKEN)
        self.clock.at += timedelta(days=340)
        self.assertTrue(self.token.status()["warning"])
        with mock.patch.object(os, "environ", {**os.environ, autopilot.RUN_ENV: "r"}):
            with self.assertRaises(Refused):
                self.token.save(self.TOKEN)
            with self.assertRaises(Refused):
                self.token.clear()
        self.token.clear()
        self.assertEqual(self.token.status(), {"saved": False, "error": ""})
        self.assertIsNone(self.token.load())
        with self.assertRaises(Refused):
            self.token.clear()

    def test_broken_token_file_is_not_used(self):
        self.token.folder.mkdir(parents=True)
        self.token.path.write_text("{", encoding="utf-8")
        self.assertIsNone(self.token.load())
        self.assertIs(self.token.status()["saved"], False)
        self.assertIn("読めません", self.token.status()["error"])
        self.pilot.tick()
        self.assertNotIn("CLAUDE_CODE_OAUTH_TOKEN", self.relay.calls[0][1])

    @unittest.skipUnless(sys.platform == "win32", "Windows の ACL")
    def test_protect_limits_folder_to_owner(self):
        import subprocess
        folder = self.root / "protected"
        folder.mkdir()
        # 前からあるフォルダーに付いた他の利用者の権限も消える
        subprocess.run(["icacls", str(folder), "/grant", "*S-1-1-0:(OI)(CI)R"], check=True, capture_output=True)
        autopilot.protect(folder)
        acl = subprocess.run(["icacls", str(folder)], capture_output=True, encoding="oem", errors="replace").stdout
        self.assertNotIn("Everyone", acl)
        self.assertNotIn("BUILTIN\\Users", acl)
        self.assertNotIn("(I)", acl)  # 継承を外した
        (folder / "x").write_text("ok", encoding="utf-8")
        self.assertEqual((folder / "x").read_text(encoding="utf-8"), "ok")


    def test_crlf_is_stripped_and_protect_failure_is_refused(self):
        import subprocess
        self.assertEqual(self.token.save(self.TOKEN + "\r\n")["saved"], True)
        self.assertEqual(self.token.load(), self.TOKEN)
        broken = ClaudeToken(self.root / "s2", protector=mock.Mock(side_effect=subprocess.CalledProcessError(1, "icacls")))
        with self.assertRaises(Refused):
            broken.save(self.TOKEN)
        self.assertFalse(broken.path.exists())

    def test_live_check_restores_environment(self):
        class Relay:
            CLAUDE, CODEX = "claude", "codex"

            class CliAdapter:
                def __init__(self, side, *a, **k):
                    self.side = side

                def send(self, prompt, role):
                    seen.append(os.environ.get("CLAUDE_CODE_OAUTH_TOKEN"))
                    return "OK"
        for before in (None, "old"):
            seen = []
            env = {} if before is None else {"CLAUDE_CODE_OAUTH_TOKEN": before}
            with mock.patch.object(os, "environ", {**os.environ, **env}):
                if before is None:
                    os.environ.pop("CLAUDE_CODE_OAUTH_TOKEN", None)
                autopilot.live_check(lambda *a: None, Relay, self.TOKEN)
                self.assertEqual(seen, [self.TOKEN] * 4)  # 応答と読み取りを Claude・Codex で各1回
                self.assertEqual(os.environ.get("CLAUDE_CODE_OAUTH_TOKEN"), before)

    def test_live_check_reads_random_value_in_temp_folder(self):
        # P1-44：応答は通るが道具（読み取り）だけ失敗する壊れ方を、読み取り専用の役割で見分ける。
        class Relay:
            CLAUDE, CODEX = "claude", "codex"
            RelayStopped = RuntimeError

            class CliAdapter:
                def __init__(self, side, project, writable, **k):
                    self.side, self.project = side, project
                    kwargs.append(k)

                def send(self, prompt, role):
                    roles.append(role)
                    if "probe.txt" not in prompt:
                        return "OK"
                    if self.side == "codex":
                        raise RuntimeError("registered Core launch requires an installed app")
                    return Path(self.project, "probe.txt").read_text(encoding="ascii")
        checks, roles, kwargs = [], [], []
        autopilot.live_check(lambda name, ok, detail="": checks.append((name, ok)), Relay)
        self.assertEqual(checks, [("claude の応答（無人モード）", True), ("claude の読み取り（無人モード）", True),
                                  ("codex の応答（無人モード）", True), ("codex の読み取り（無人モード）", False)])
        self.assertEqual(set(roles), {"reviewer"})
        self.assertTrue(all(k.get("unattended") for k in kwargs))


class ProcessTests(unittest.TestCase):
    def test_run_relay_collects_output_without_a_pipe(self):
        with TemporaryDirectory() as tmp:
            result = Path(tmp) / "r.json"
            pid, code, output = autopilot.run_relay([sys.executable, "-c", "print('出力'); raise SystemExit(3)"],
                                                    {**os.environ, "PYTHONUTF8": "1"}, result)
            self.assertEqual(code, 3)
            self.assertIn("出力", output)
            self.assertEqual(list(Path(tmp).iterdir()), [])

    def test_run_relay_timeout_kills_and_cleans_up(self):
        import subprocess
        with TemporaryDirectory() as tmp:
            with self.assertRaises(subprocess.TimeoutExpired):
                autopilot.run_relay([sys.executable, "-c", "import time; time.sleep(30)"], dict(os.environ),
                                    Path(tmp) / "r.json", timeout=1)
            self.assertEqual(list(Path(tmp).iterdir()), [])

    def test_own_process_is_alive_and_missing_pid_is_dead(self):
        started = autopilot.process_started(os.getpid())
        self.assertNotIn(started, (None, "unknown"))
        self.assertTrue(autopilot.lock_alive({"pid": os.getpid(), "started": started}))
        self.assertFalse(autopilot.lock_alive({"pid": os.getpid(), "started": started + 1}))
        self.assertIsNone(autopilot.process_started(2 ** 22 + 3))


if __name__ == "__main__":
    unittest.main()
