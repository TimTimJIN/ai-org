"""ai-org の自動運転（autopilot）拡張：人がいない時間も、決めた予定で案件の作業を relay（cli）で進める。

人が止められることが前提。止まったら勝手に再開しない。
  - 全体の停止：python autopilot.py stop（動いている中継にも数秒で届く）。再開は resume。
  - 案件の保留：中継が正常に終わらなかったら（停止・利用上限・認証切れ・異常）、その案件を保留にする。
    保留は利用者が release-hold で解くまで、翌日以降も動かさない。時間の上限で止まったときだけ、次の予定で続ける。
  - 案件画面の「一時停止を要求」、relay.py stop も今までどおり効く。

2つのモード（予定の項目ごとに選ぶ。auto は時間帯の既定）：
  watch       見守り。利用者の普段の設定のまま中継する。
  unattended  無人。relay の --unattended（MCP・ウェブ・利用者の Codex 設定・トークンを渡さない。事故防止）。

ファイル（データフォルダーの autopilot\\）：
  limits.json  時間帯・上限（利用者が決める）   schedule.json  予定（案件・作業フォルダー・依頼・モード）
  holds\\<案件>.json  保留   runs\\<日付>.jsonl  実行の記録（案件フォルダーの autopilot.jsonl にも残す）
  LOCK  実行中の印（pid とプロセスの開始時刻）   STOP  全体の停止

コマンド：
  python autopilot.py tick [--dry-run]   予定の時間なら1件を最後まで進める（タスクスケジューラーが15分ごとに呼ぶ）
  python autopilot.py status             状態（停止・保留・今日の回数・予定・直近の実行）
  python autopilot.py stop | resume      全体の停止と再開（再開しても保留はそのまま）
  python autopilot.py release-hold --case <案件ID> [--note <理由>]
  python autopilot.py schedule list | add --case <ID> --project <フォルダー> [--task <依頼>] [--mode auto|watch|unattended] [--rounds N]
                               | remove --case <ID>
  python autopilot.py limits show | set [--window 23:00-07:00:unattended ...] [--max-runs-per-day N] ...
  python autopilot.py doctor             無人実行の前提を確かめる（AI は呼ばない）
  python autopilot.py task-command       タスクスケジューラーに登録するコマンドを表示する（登録は利用者の確認後）
  python autopilot.py claude-token set | status | clear
                                         Claude の長期トークン（claude setup-token で作る）を保存・確認・削除する。
                                         保存したトークンは、自動運転が中継を動かすときだけ Claude に渡す
自動運転の実行の中（環境変数 AI_ORG_AUTOPILOT_RUN がある）からは、保留の解除・予定・上限・再開を変えられない。
"""
import argparse
import ctypes
import hashlib
from datetime import datetime, timedelta
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
HOME = HERE.parent.parent
RELAY = HOME / "extensions" / "relay" / "relay.py"
for folder in (HOME / "hub", HOME / "extensions" / "dev"):
    sys.path.insert(0, str(folder))

RUN_ENV = "AI_ORG_AUTOPILOT_RUN"
OPERATOR = "ai-org autopilot"
CASE_ID = re.compile(r"case-[0-9a-f]{32}")
WINDOW = re.compile(r"([01]\d|2[0-3]):([0-5]\d)")
MODES = ("watch", "unattended")
# 続けてよい終わり方。これ以外（停止・利用上限・認証切れ・BLOCKED・異常）は案件を保留にする。
CONTINUE_KINDS = {"done", "time_limit"}
DEFAULT_LIMITS = {
    "windows": [{"start": "23:00", "end": "07:00", "mode": "unattended"}],
    "max_runs_per_day": 6,
    "max_minutes_per_day": 360,
    "max_runs_per_case_per_day": 3,
    "run_minutes": 60,
    "turn_minutes": 30,
    "max_reviews": 3,
}
LIMIT_RANGES = {"max_runs_per_day": (0, 48), "max_minutes_per_day": (0, 1440), "max_runs_per_case_per_day": (0, 48),
                "run_minutes": (5, 240), "turn_minutes": (5, 120), "max_reviews": (1, 10)}


class Refused(Exception):
    """利用者の判断が要る・前提が崩れているので進めない。"""


# Claude の長期トークン ------------------------------------------------------------
# claude setup-token（初回だけ利用者がブラウザーで同意）で作る、定額プランの長期トークン（約1年）。
# データフォルダー（同期されうる）ではなく、本人と SYSTEM だけが読めるフォルダーに置く。
SECRET_DIR = Path.home() / ".ai-org" / "secrets"
# 実際のトークンは sk-ant-oat01- に続いて 90 文字ほど。折り返しで切れた写しを受け付けないよう、短すぎるものは断る。
TOKEN_FORMAT = re.compile(r"sk-ant-oat[0-9A-Za-z_-]{60,400}")
TOKEN_DAYS, TOKEN_WARN_DAYS = 365, 30


def protect(directory):
    """フォルダーを本人と SYSTEM だけが使えるようにする（中のファイルを書く前に）。"""
    directory = Path(directory)
    directory.mkdir(parents=True, exist_ok=True)
    if os.name == "nt":
        import csv

        user = subprocess.check_output(["whoami", "/user", "/fo", "csv", "/nh"], text=True).strip()
        sid = next(csv.reader([user]))[1]
        # 前からあるフォルダーに付いた明示の権限（他の利用者など）を先に消してから、本人と SYSTEM だけにする。
        subprocess.run(["icacls", str(directory), "/reset"], check=True, capture_output=True)
        subprocess.run(["icacls", str(directory), "/inheritance:r", "/grant:r",
                        f"*{sid}:(OI)(CI)F", "*S-1-5-18:(OI)(CI)F"], check=True, capture_output=True)
    else:
        directory.chmod(0o700)


class ClaudeToken:
    def __init__(self, folder=SECRET_DIR, clock=datetime.now, protector=protect):
        self.folder, self.clock, self.protector = Path(folder), clock, protector
        self.path = self.folder / "claude-oauth.json"

    def save(self, token):
        refuse_inside_run()
        token = (token or "").strip()
        if not TOKEN_FORMAT.fullmatch(token):
            raise Refused("Claude の長期トークンの形ではありません（claude setup-token が表示した sk-ant-oat… を貼り付けてください）。")
        try:
            self.protector(self.folder)
        except subprocess.SubprocessError as error:
            raise Refused(f"保存先のフォルダーの権限を絞れませんでした（{type(error).__name__}）。保存していません。") from None
        temp = self.folder / f"claude-oauth.{secrets.token_hex(4)}.tmp"
        try:
            temp.write_text(json.dumps({"token": token, "saved_at": now_text(self.clock())}), encoding="utf-8")
            os.replace(temp, self.path)
        finally:
            temp.unlink(missing_ok=True)
        return self.status()

    def read(self):
        try:
            data = json.loads(self.path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            return None
        if not isinstance(data, dict) or not TOKEN_FORMAT.fullmatch(str(data.get("token", ""))):
            return None
        return data

    def load(self):
        data = self.read()
        return data["token"] if data else None

    def status(self):
        """保存の有無と残り日数（値は返さない）。"""
        data = self.read()
        if not data:
            return {"saved": False, "error": "読めません（保存し直してください）" if self.path.exists() else ""}
        try:
            saved = datetime.fromisoformat(data["saved_at"])
            left = TOKEN_DAYS - (self.clock() - saved).days
        except (KeyError, TypeError, ValueError):
            saved, left = None, None
        return {"saved": True, "error": "", "saved_at": data.get("saved_at"), "days_left": left,
                "warning": "期限が近い（claude setup-token で作り直し、set で保存）" if left is not None and left <= TOKEN_WARN_DAYS else ""}

    def clear(self):
        refuse_inside_run()
        if not self.path.exists():
            raise Refused("保存されたトークンはありません。")
        self.path.unlink()


def now_text(at):
    return at.isoformat(timespec="seconds")


# プロセスの生存確認 ------------------------------------------------------------
def process_started(pid):
    """プロセスの開始時刻（比較用の整数）。生きていなければ None。分からなければ "unknown"。"""
    if sys.platform == "win32":
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        handle = kernel.OpenProcess(0x1000, False, int(pid))  # PROCESS_QUERY_LIMITED_INFORMATION
        if not handle:
            return None if ctypes.get_last_error() == 87 else "unknown"  # 87: そのような pid はない
        try:
            code = ctypes.c_ulong()
            if kernel.GetExitCodeProcess(handle, ctypes.byref(code)) and code.value != 259:  # STILL_ACTIVE
                return None
            times = [ctypes.c_ulonglong() for _ in range(4)]
            if not kernel.GetProcessTimes(handle, *[ctypes.byref(t) for t in times]):
                return "unknown"
            return times[0].value
        finally:
            kernel.CloseHandle(handle)
    try:
        os.kill(int(pid), 0)
    except ProcessLookupError:
        return None
    except OSError:
        return "unknown"
    try:
        return int(Path(f"/proc/{int(pid)}/stat").read_text().rsplit(")", 1)[1].split()[19])
    except (OSError, IndexError, ValueError):
        return "unknown"


def lock_alive(info, started=process_started):
    """ロックを書いたプロセスがまだ動いているか。分からないときは動いているとみなす（安全側）。"""
    if info.get("young"):
        return True
    current = started(info.get("pid", -1))
    if current is None:
        return False
    if current == "unknown" or info.get("started") in (None, "unknown"):
        return True
    return current == info["started"]


def relay_alive(info, started=process_started):
    """中継の RUNNING（pid と開始の時刻 at）のプロセスが動いているか。pid が使い回されていれば動いていない。"""
    current = started(info.get("pid", -1))
    if current is None:
        return False
    if current == "unknown" or sys.platform != "win32":
        return True
    try:
        at = datetime.fromisoformat(info["at"]).timestamp()
    except (KeyError, TypeError, ValueError):
        return True
    created = current / 10_000_000 - 11644473600  # FILETIME（1601年から100ナノ秒）→ UNIX 秒
    return created <= at + 5


def keep_awake(on):
    """実行中はスリープしない（Windows）。終わったら元に戻す。"""
    if sys.platform == "win32":
        flags = 0x80000000 | (0x00000001 if on else 0)  # ES_CONTINUOUS | ES_SYSTEM_REQUIRED
        ctypes.windll.kernel32.SetThreadExecutionState(flags)


def run_relay(cmd, env, result_file, timeout=None):
    """中継を最後まで実行する（終わり方は、中継が書く結果ファイルで受け取る）。
    出力はパイプではなくファイルに書く：AI が起動した孫のプロセスがパイプを掴んだまま残っても、待ち続けないように。"""
    log = Path(result_file).with_suffix(".log")
    try:
        with log.open("w", encoding="utf-8", errors="replace") as stream:
            proc = subprocess.Popen(cmd, env=env, stdin=subprocess.DEVNULL, stdout=stream, stderr=subprocess.STDOUT)
            try:
                proc.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                # 中継が自分の上限で止まらなかった：AI のプロセスごと終わらせる（呼び出し側が保留にする）。
                if sys.platform == "win32":
                    subprocess.run(["taskkill", "/T", "/F", "/PID", str(proc.pid)], capture_output=True)
                proc.kill()
                proc.wait()
                raise
    except subprocess.TimeoutExpired:
        log.unlink(missing_ok=True)  # ファイルを閉じてから消す（Windows は開いたままでは消せない）
        raise
    try:
        output = log.read_text(encoding="utf-8", errors="replace")
    finally:
        log.unlink(missing_ok=True)
    return proc.pid, proc.returncode, output


# 本体 ---------------------------------------------------------------------------
class Autopilot:
    def __init__(self, store, root=None, clock=datetime.now, runner=run_relay, started=process_started,
                 binding=None, claude_token=None):
        self.store = store
        self.claude_token = claude_token or ClaudeToken()
        self.root = Path(root or store.root.parent / "autopilot")
        self.clock, self.runner, self.started = clock, runner, started
        self.binding = binding or default_binding
        self.lock_file, self.stop_file = self.root / "LOCK", self.root / "STOP"
        self.holds, self.runs = self.root / "holds", self.root / "runs"

    # 設定 ----------------------------------------------------------------
    def read_json(self, name, default):
        path = self.root / name
        if not path.is_file():
            return json.loads(json.dumps(default))
        try:
            return json.loads(path.read_text(encoding="utf-8-sig"))
        except ValueError as error:
            raise Refused(f"{path} を読めません（{error}）。直すまで動かしません。") from error

    def write_json(self, name, data):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        temp = path.with_name(path.name + f".{secrets.token_hex(4)}.tmp")
        with temp.open("x", encoding="utf-8") as out:
            json.dump(data, out, ensure_ascii=False, indent=1)
            out.flush()
            os.fsync(out.fileno())
        os.replace(temp, path)

    def limits(self):
        return validate_limits(self.read_json("limits.json", DEFAULT_LIMITS))

    def schedule(self):
        data = self.read_json("schedule.json", {"entries": []})
        entries = data.get("entries") if isinstance(data, dict) else None
        if not isinstance(entries, list):
            raise Refused("schedule.json の形が不正です。")
        seen = set()
        for entry in entries:
            if (not isinstance(entry, dict) or not CASE_ID.fullmatch(str(entry.get("case", "")))
                    or entry["case"] in seen or not isinstance(entry.get("project"), str)
                    or not (entry.get("task") is None or (isinstance(entry["task"], str) and 0 < len(entry["task"]) <= 4000))
                    or entry.get("mode", "auto") not in (*MODES, "auto")
                    or not isinstance(entry.get("rounds", 1), int) or not 1 <= entry.get("rounds", 1) <= 5
                    or not isinstance(entry.get("enabled", True), bool)):
                raise Refused("schedule.json の項目が不正です（case・project・task・mode・rounds・enabled）。")
            seen.add(entry["case"])
        return entries

    def active_window(self, at, limits):
        minute = at.hour * 60 + at.minute
        for window in limits["windows"]:
            start, end = (int(window[k][:2]) * 60 + int(window[k][3:]) for k in ("start", "end"))
            inside = start <= minute < end if start < end else (minute >= start or minute < end)
            if inside:
                return window
        return None

    # 記録 ----------------------------------------------------------------
    def records(self, day):
        path = self.runs / f"{day.isoformat()}.jsonl"
        try:
            lines = path.read_text(encoding="utf-8").splitlines()
        except FileNotFoundError:
            return []
        out = []
        for line in lines:
            try:
                out.append(json.loads(line))
            except ValueError:
                continue
        return out

    def append(self, record, case=None):
        self.runs.mkdir(parents=True, exist_ok=True)
        line = json.dumps(record, ensure_ascii=False) + "\n"
        with (self.runs / f"{record['day']}.jsonl").open("a", encoding="utf-8") as stream:
            stream.write(line)
        if case:
            with (self.store.folder(case) / "autopilot.jsonl").open("a", encoding="utf-8") as stream:
                stream.write(line)

    def usage(self, at, limits):
        """今日（開始日で数える）の実行回数と分。終わりの記録がない実行は、上限いっぱい動いたとみなす。"""
        records = self.records(at.date())
        ended = {r["run_id"]: r for r in records if r.get("event") == "end"}
        runs, minutes, per_case = 0, 0, {}
        for record in records:
            if record.get("event") != "start":
                continue
            runs += 1
            per_case[record["case"]] = per_case.get(record["case"], 0) + 1
            end = ended.get(record["run_id"])
            minutes += end["minutes"] if end else limits["run_minutes"]
        return runs, minutes, per_case

    # 保留・停止 -------------------------------------------------------------
    def hold_path(self, case):
        if not CASE_ID.fullmatch(case):
            raise Refused("案件IDが不正です。")
        return self.holds / f"{case}.json"

    def hold(self, case, kind, reason, run_id):
        self.write_json(f"holds/{self.hold_path(case).name}",
                        {"case": case, "kind": kind, "reason": str(reason)[:2000], "run_id": run_id,
                         "at": now_text(self.clock())})

    def release_hold(self, case, note=""):
        refuse_inside_run()
        path = self.hold_path(case)
        if not path.is_file():
            raise Refused("この案件は保留になっていません。")
        try:
            info = json.loads(path.read_text(encoding="utf-8"))
        except ValueError:
            info = {"case": case, "reason": "保留の記録を読めませんでした"}
        path.unlink()
        at = self.clock()
        self.append({"event": "release_hold", "day": at.date().isoformat(), "at": now_text(at), "case": case,
                     "previous": info, "note": note[:2000]}, case)

    def stop(self):
        # 先に全体の STOP を置く（始まりかけの tick は、ロックを取った後にもう一度 STOP を確かめる）。
        self.root.mkdir(parents=True, exist_ok=True)
        self.stop_file.write_text(json.dumps({"at": now_text(self.clock()), "relay_stops": []}), encoding="utf-8")
        info = self.read_lock()
        cases = []
        case = (info or {}).get("case")
        if case and CASE_ID.fullmatch(str(case)):
            relay_dir = self.store.folder(case) / "relay"
            # tick が動いているとき、または tick だけ落ちて中継が残っているとき。
            if (lock_alive(info, self.started) or (relay_dir / "RUNNING").exists()) and not (relay_dir / "STOP").exists():
                relay_dir.mkdir(parents=True, exist_ok=True)
                (relay_dir / "STOP").write_text(now_text(self.clock()), encoding="utf-8")
                cases.append(case)
        self.stop_file.write_text(json.dumps({"at": now_text(self.clock()), "relay_stops": cases}), encoding="utf-8")
        return cases

    def resume(self):
        refuse_inside_run()
        if release_blocked(HOME.parent, resume=True):
            raise Refused("使用版の切り替えと履歴を確認してください。")
        if not self.stop_file.exists():
            raise Refused("全体の停止はかかっていません。")
        try:
            placed = json.loads(self.stop_file.read_text(encoding="utf-8")).get("relay_stops", [])
        except ValueError:
            placed = []
        for case in placed:
            if CASE_ID.fullmatch(str(case)):
                (self.store.folder(case) / "relay" / "STOP").unlink(missing_ok=True)
        self.stop_file.unlink()
        return placed

    # ロック ------------------------------------------------------------------
    def read_lock(self):
        try:
            return json.loads(self.lock_file.read_text(encoding="utf-8"))
        except FileNotFoundError:
            return None
        except ValueError:
            # 書きかけ（別の tick が作った直後）かもしれない：1分は動いているとみなす。
            try:
                young = self.clock().timestamp() - self.lock_file.stat().st_mtime < 60
            except OSError:
                young = True
            return {"pid": -1, "started": None, "broken": True, "young": young}

    def take_lock(self, info):
        self.root.mkdir(parents=True, exist_ok=True)
        with self.lock_file.open("x", encoding="utf-8") as stream:
            stream.write(json.dumps(info))

    def update_lock(self, info):
        self.lock_file.write_text(json.dumps(info), encoding="utf-8")

    # 後片付け ------------------------------------------------------------------
    def clean_up(self, case, relay_run_id, relay_pid):
        """落ちた・止められた中継の残りを片付ける：その中継の RUNNING と、その実行の担当名が持つ編集権だけ。"""
        notes = []
        running = self.store.folder(case) / "relay" / "RUNNING"
        try:
            info = json.loads(running.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            info = None
        if info and ((relay_run_id and info.get("run") == relay_run_id) or info.get("pid") == relay_pid) \
                and not relay_alive(info, self.started):
            running.unlink(missing_ok=True)
            notes.append(f"中継の実行中の印（RUNNING、{info.get('run')}）を消しました。")
        from case_editing import CaseEditing

        editing = CaseEditing(self.store, case)
        owner = editing.current()
        if owner and relay_run_id and owner["agent"].endswith(f" relay {relay_run_id}"):
            editing.recover(owner["claim_id"], OPERATOR,
                            f"自動運転の中継 {relay_run_id} が終わった後も、{owner['agent']} の編集権が残っていたため返却。")
            notes.append(f"{owner['agent']} の編集権を返却しました（作業途中の変更は作業フォルダーに残っています）。")
        return notes

    def recover_stale(self, info):
        """前の tick が落ちた（電源断など）。その実行の残りを片付け、案件を保留にする。"""
        case, run_id = info.get("case"), self.relay_run_from_lock(info)
        notes = ["前の自動運転の実行が終わりの記録なしで止まっていました。"]
        if case and CASE_ID.fullmatch(case):
            running = self.store.folder(case) / "relay" / "RUNNING"
            try:
                relay_info = json.loads(running.read_text(encoding="utf-8"))
            except (OSError, ValueError):
                relay_info = None
            if relay_info and relay_alive(relay_info, self.started):
                # tick だけが落ち、中継はまだ動いている：中継が終わるまで待つ（編集権には触らない）。
                return None
            self.hold(case, "crash", " ".join(notes), info.get("run_id"))
            try:
                notes += self.clean_up(case, run_id, None)
            except (OSError, ValueError) as error:
                notes.append(f"後片付けに失敗しました（{error}）。")
                self.hold(case, "cleanup_failed", " ".join(notes), info.get("run_id"))
        at = self.clock()
        self.append({"event": "end", "day": info.get("day") or at.date().isoformat(), "at": now_text(at),
                     "run_id": info.get("run_id"), "case": case, "kind": "crash", "minutes": 0,
                     "notes": notes, "hold": bool(case)}, case if case and CASE_ID.fullmatch(case) else None)
        self.lock_file.unlink(missing_ok=True)
        return notes

    def relay_run_from_lock(self, info):
        try:
            return json.loads(Path(info.get("result_file", "")).read_text(encoding="utf-8")).get("run_id")
        except (OSError, ValueError, TypeError):
            return None

    # 選ぶ ----------------------------------------------------------------------
    def blockers(self, entry, per_case, limits):
        """この項目を今動かせない理由（なければ空）。"""
        from case_editing import CaseEditing

        case = entry["case"]
        if not entry.get("enabled", True):
            return ["無効"]
        try:
            self.store.read(case)
        except (OSError, ValueError) as error:
            return [f"案件を読めません（{error}）"]
        reasons = []
        if self.hold_path(case).is_file():
            reasons.append("保留中（release-hold で解く）")
        relay_dir = self.store.folder(case) / "relay"
        if (relay_dir / "STOP").exists():
            reasons.append("中継の停止ファイルあり（relay.py clear-stop）")
        if (relay_dir / "RUNNING").exists():
            reasons.append("別の中継が動いている（relay\\RUNNING）")
        if per_case.get(case, 0) >= limits["max_runs_per_case_per_day"]:
            reasons.append("この案件の今日の回数の上限")
        editing = CaseEditing(self.store, case)
        try:
            control = editing.control_view()
        except ValueError as error:
            control = {"state": "broken"}
            reasons.append(str(error))
        if control["state"] != "active":
            reasons.append("案件画面で一時停止中")
        owner = editing.current()
        if owner:
            reasons.append(f"編集権を {owner['agent']} が持っている")
        project = Path(entry["project"])
        if not project.is_dir():
            reasons.append("作業フォルダーがない")
        else:
            try:
                bound = self.binding(project)
            except (OSError, ValueError) as error:
                bound = None
                reasons.append(f"作業フォルダーの結び付けを確かめられない（{error}）")
            if bound and bound.lower() != case.lower():
                reasons.append(f"作業フォルダーは別の案件（{bound}）に結び付いている")
        return reasons

    def pick(self, entries, per_case, limits):
        skipped = []
        # 今日の回数が少ない案件から（同じなら予定の順）。
        order = sorted(range(len(entries)), key=lambda i: (per_case.get(entries[i]["case"], 0), i))
        for index in order:
            entry = entries[index]
            reasons = self.blockers(entry, per_case, limits)
            if not reasons:
                return entry, skipped
            skipped.append({"case": entry["case"], "reasons": reasons})
        return None, skipped

    # tick ----------------------------------------------------------------------
    def queue_plan(self, case, owner=""):
        """Read-only Go planner; never fall back to a free-form next task."""
        if not CASE_ID.fullmatch(case):
            raise Refused("案件IDが不正です。")
        cmd = [str(HOME / "native" / "ai-org.exe"), "autopilot", "queue-plan", case]
        if owner:
            cmd.append(owner)
        try:
            result = subprocess.run(cmd, check=True, capture_output=True, timeout=120,
                                    env={**os.environ, "AI_ORG_DATA": str(self.store.root.parent)})
        except subprocess.SubprocessError as error:
            raise Refused("Goの実行条件を確認できません。") from error
        return json.loads(result.stdout)

    def save_pending(self, case, plan, run):
        return self.pending_command("queue-pending", case, plan, run)

    def begin_pending(self, case, plan, run, record):
        if not self.pending_command("queue-begin", case, plan, run):
            return False
        rows = self.records(datetime.fromisoformat(record["at"]).date())
        return bool(rows) and rows[-1] == record

    def end_pending(self, record, case):
        cmd = [str(HOME / "native" / "ai-org.exe"), "autopilot", "queue-end", case, record["run_id"]]
        try:
            result = subprocess.run(cmd, check=True, input=json.dumps(record, ensure_ascii=False).encode("utf-8"),
                                    capture_output=True, timeout=120,
                                    env={**os.environ, "AI_ORG_DATA": str(self.store.root.parent)})
            return json.loads(result.stdout) is True
        except (OSError, ValueError, subprocess.SubprocessError):
            return False

    def pending_command(self, command, case, plan, run):
        cmd = [str(HOME / "native" / "ai-org.exe"), "autopilot", command, case, run, json.dumps(plan)]
        try:
            result = subprocess.run(cmd, check=True, capture_output=True, timeout=120,
                                    env={**os.environ, "AI_ORG_DATA": str(self.store.root.parent)})
            return json.loads(result.stdout) == dict(digest=plan["digest"], next=plan["next"], pending=run)
        except (OSError, ValueError, subprocess.SubprocessError):
            return False

    def confirm_queue(self, case, plan, run, relay, code, *, save=False):
        """The host holds LOCK across the read-only check and native commit."""
        if not isinstance(relay, str) or not relay or code != 0:
            return None
        cmd = [str(HOME / "native" / "ai-org.exe"), "autopilot", "queue-save" if save else "queue-confirm", case,
               run, relay, plan["step"], plan["digest"], str(plan["next"]), str(code)]
        try:
            result = subprocess.run(cmd, check=True, capture_output=True, timeout=120,
                                    env={**os.environ, "AI_ORG_DATA": str(self.store.root.parent)})
            position = json.loads(result.stdout)
        except (OSError, ValueError, subprocess.SubprocessError):
            return None
        if position == dict(digest=plan["digest"], next=plan["next"] + 1, pending=""):
            return position
        return None

    def queued_tick(self, case, dry_run=False):
        plan = self.queue_plan(case)
        if plan["state"] != "ready":
            return {"action": "none", "why": plan["state"], "case": case}
        raw = (self.root / f"queue-{case}.json").read_bytes()
        if hashlib.sha256(raw).hexdigest() != plan["digest"]:
            raise Refused("選択中に作業一覧が変更されました。")
        data = json.loads(raw)
        step = data["steps"][plan["next"]]
        if data["case"] != case or step["id"] != plan["step"] or not plan["git"]:
            raise Refused("作業一覧と選択結果が一致しません。")
        entry = dict(case=case, project=data["project"], task=step["task"], rounds=1, mode="unattended")
        return self.tick(dry_run, queued=(entry, plan))

    def pulse(self, case, status):
        self.write_json(f"queue-{case}.pulse.json", {"at": int(self.clock().timestamp()), "status": status})

    def drain(self, case):
        """Continue only after explicit success. A fresh tick rechecks all limits per step."""
        if not CASE_ID.fullmatch(case):
            raise Refused("案件IDが不正です。")
        completed = 0
        for _ in range(49):  # at most 48 starts per day, plus a final limits check
            if self.stop_file.exists():
                return dict(action="none", why="stopped", completed=completed)
            info = self.read_lock()
            if info is not None:
                if (info.get("case") == case and not lock_alive(info, self.started)
                        and self.read_lock() == info and not self.stop_file.exists()
                        and self.recover_stale(info) is not None):
                    self.pulse(case, "held")
                    return dict(action="recovered", why="held", completed=completed)
                return dict(action="none", why="locked", completed=completed)
            try:
                self.pulse(case, "starting")
                result = self.queued_tick(case)
            except (OSError, ValueError, Refused):
                self.pulse(case, "error")
                raise
            if not result.get("advanced"):
                why = result.get("why", "interrupted")
                if why not in ("outside", "limit", "locked", "complete", "stopped", "git_changed",
                               "held", "interrupted", "changed", "blocked"):
                    why = "blocked"
                self.pulse(case, why)
                return dict(action="queue", why=why, completed=completed)
            completed += 1
            self.pulse(case, "idle")
        return dict(action="queue", why="batch_limit", completed=completed)

    def tick(self, dry_run=False, queued=None):
        if self.stop_file.exists():
            return {"action": "none", "why": "全体の停止中（autopilot resume で再開）"}
        limits, entries = self.limits(), self.schedule()
        if queued:
            entries = [queued[0]]
        at = self.clock()
        window = self.active_window(at, limits)
        if window is None:
            return {"action": "none", "why": "予定の時間帯の外"}
        info = self.read_lock()
        if info is not None:
            if lock_alive(info, self.started):
                return {"action": "none", "why": "前の実行が動いている"}
            if dry_run:
                return {"action": "none", "why": "前の実行の残り（LOCK）がある。tick で片付けて案件を保留にする"}
            notes = self.recover_stale(info)
            if notes is None:
                return {"action": "none", "why": "前の実行の中継がまだ動いている（tick は止まっている）"}
            return {"action": "recovered", "notes": notes}
        runs, minutes, per_case = self.usage(at, limits)
        if runs >= limits["max_runs_per_day"] or minutes >= limits["max_minutes_per_day"]:
            return {"action": "none", "why": f"今日の上限（{runs} 回・{minutes} 分）"}
        entry, skipped = self.pick(entries, per_case, limits)
        if entry is None:
            return {"action": "none", "why": "動かせる予定がない", "skipped": skipped}
        mode = window["mode"] if entry.get("mode", "auto") == "auto" else entry["mode"]
        run_minutes = min(limits["run_minutes"], limits["max_minutes_per_day"] - minutes)
        if dry_run:
            return {"action": "would_run", "case": entry["case"], "mode": mode, "minutes": run_minutes, "skipped": skipped}
        if queued:
            return self.run(entry, mode, run_minutes, limits, at, skipped, queued[1])
        return self.run(entry, mode, run_minutes, limits, at, skipped)

    def run(self, entry, mode, run_minutes, limits, at, skipped, plan=None):
        case = entry["case"]
        run_id = at.strftime("%Y%m%d-%H%M%S") + "-" + secrets.token_hex(2)
        result_file = self.root / "results" / f"{run_id}.json"
        result_file.parent.mkdir(parents=True, exist_ok=True)
        lock = {"pid": os.getpid(), "started": self.started(os.getpid()), "run_id": run_id, "case": case,
                "day": at.date().isoformat(), "at": now_text(at), "result_file": str(result_file)}
        try:
            self.take_lock(lock)
        except FileExistsError:
            return {"action": "none", "why": "別の tick が始まった"}
        if self.stop_file.exists():  # ロックを取る間に全体の停止がかかった
            if not plan or self.read_lock() == lock:
                self.lock_file.unlink(missing_ok=True)
            return {"action": "none", "why": "全体の停止中（autopilot resume で再開）"}
        # release.lock は予定の入口が自分で持つので、ここでは切り替え途中の記録だけを見る。
        if release_blocked(HOME.parent):
            if not plan or self.read_lock() == lock:
                self.lock_file.unlink(missing_ok=True)
            return {"action": "none", "why": "使用版の切り替え中、または途中で止まった記録がある"}
        reserved = not plan
        try:
            extra = {}
            if plan:
                # Selection can race another tick. Compare again under the shared LOCK.
                latest = self.queue_plan(case, run_id)
                now = self.clock()
                if (latest != plan or self.stop_file.exists() or now.date() != at.date()
                        or self.limits() != limits or self.active_window(now, limits) != self.active_window(at, limits)
                        or self.blockers(entry, {}, limits)):
                    return {"action": "none", "why": "changed", "case": case}
                state_file = f"queue-{case}.state.json"
                self.pulse(case, "running")
                if (not self.save_pending(case, plan, run_id) or self.read_lock() != lock
                        or self.read_json(state_file, {}) != dict(digest=plan["digest"], next=plan["next"], pending=run_id)
                        or self.stop_file.exists() or self.blockers(entry, {}, limits)):
                    return {"action": "none", "why": "changed", "case": case}
                extra = {"step": plan["step"]}
            start_record = {"event": "start", **extra, "day": lock["day"], "at": lock["at"],
                            "run_id": run_id, "case": case, "project": entry["project"], "mode": mode,
                            "minutes_cap": run_minutes, "skipped": skipped}
            if not plan:
                self.append(start_record, case)
            cmd = [sys.executable, str(RELAY), "run", "--case", case, "--project", entry["project"], "--mode", "cli",
                   "--rounds", str(entry.get("rounds", 1)), "--max-reviews", str(limits["max_reviews"]),
                   "--max-minutes", str(run_minutes), "--turn-minutes", str(min(limits["turn_minutes"], run_minutes)),
                   "--result-file", str(result_file)]
            cmd += [f"--task={entry['task']}"] if entry.get("task") else ["--next"]
            if mode == "unattended":
                cmd.append("--unattended")
            env = {**os.environ, RUN_ENV: run_id, "PYTHONUTF8": "1"}
            token = self.claude_token.load()
            if token:  # 保存した長期トークンは、この中継にだけ渡す（記録には残さない）
                env["CLAUDE_CODE_OAUTH_TOKEN"] = token
            if plan:
                if (self.read_lock() != lock
                        or self.limits() != limits or self.stop_file.exists() or self.blockers(entry, {}, limits)
                        or result_file.exists()):
                    return {"action": "none", "why": "changed", "case": case}
                if not self.begin_pending(case, plan, run_id, start_record):
                    return {"action": "none", "why": "interrupted", "case": case}
            keep_awake(True)
            pid, code, output, failure = None, None, "", None
            try:
                if plan and (self.stop_file.exists() or (self.store.folder(case) / "relay" / "STOP").exists()):
                    failure = ("user_stop", "起動直前に停止を確認しました。")
                elif plan and (self.read_lock() != lock or self.hold_path(case).exists()
                               or os.path.lexists(result_file)
                               or self.read_json(state_file, {}) != dict(digest=plan["digest"], next=plan["next"], pending=run_id)):
                    failure = ("interrupted", "開始記録後に所有・保留・未決位置または結果ファイルが変わりました。")
                else:
                    reserved = True
                    pid, code, output = self.runner(cmd, env, result_file, timeout=(run_minutes + 15) * 60)
            except subprocess.TimeoutExpired:
                failure = ("timeout", f"中継が上限（{run_minutes} 分＋15分）を過ぎても終わらないので止めました。")
            except OSError as error:
                failure = ("crash", f"中継を起動できませんでした：{error}")
            finally:
                keep_awake(False)
            if not reserved:
                # No runner started. Never consume a foreign result or clean another run.
                kind, reason = failure
                if self.read_lock() != lock:
                    return {"action": "none", "why": "interrupted", "case": case}
                if not self.hold_path(case).exists():
                    self.hold(case, kind, reason, run_id)
                if not self.end_pending({"event": "end", "day": lock["day"], "at": now_text(self.clock()), "run_id": run_id,
                             "case": case, "mode": mode, "exit_code": None, "kind": kind, "reason": reason,
                             "minutes": 0, "relay_run_id": None, "hold": True, **extra}, case):
                    return {"action": "none", "why": "interrupted", "case": case}
                return {"action": "none", "why": kind, "case": case}
            try:
                result = json.loads(result_file.read_text(encoding="utf-8"))
            except (OSError, ValueError):
                result = None
            relay_run_id = (result or {}).get("run_id")
            kind = (result or {}).get("kind") or ("done" if code == 0 else "crash")
            if (result or {}).get("outcome") == "started":
                kind = "crash"
            reason = (result or {}).get("reason") or (output or "")[-1500:]
            if failure:
                kind, reason = failure
            held = kind not in CONTINUE_KINDS
            if held:  # 後片付けより先に保留にする（片付けで失敗しても、勝手に再開しない）
                self.hold(case, kind, reason, run_id)
            try:
                notes = self.clean_up(case, relay_run_id, pid)
            except (OSError, ValueError) as error:
                notes = [f"後片付けに失敗しました（{error}）。"]
                held, kind = True, "cleanup_failed" if kind in CONTINUE_KINDS else kind
                self.hold(case, "cleanup_failed", f"{reason}\n{notes[0]}", run_id)
            end = self.clock()
            record = {"event": "end", "day": lock["day"], "at": now_text(end), "run_id": run_id, "case": case,
                      "mode": mode, "exit_code": code, "kind": kind, "reason": reason[:2000],
                      "minutes": max(0, round((end - at).total_seconds() / 60)), "relay_run_id": relay_run_id,
                      "relay_run_dir": (result or {}).get("run_dir"), "notes": notes, "hold": held}
            record.update(extra)
            if not plan:
                self.append(record, case)
            elif not self.end_pending(record, case):
                reserved = False  # Preserve the result for manual reconciliation.
                return {"action": "ran", "why": "interrupted", **record}
            if plan and not held and kind == "done" and (result or {}).get("kind") == "done" and result.get("outcome") == "done":
                position = self.confirm_queue(case, plan, run_id, relay_run_id, code)
                if (position and self.read_lock() == lock and not self.hold_path(case).exists()
                        and self.read_json(state_file, {}) == dict(digest=plan["digest"], next=plan["next"], pending=run_id)
                        and not self.stop_file.exists()
                        and not (self.store.folder(case) / "relay" / "STOP").exists()):
                    if self.confirm_queue(case, plan, run_id, relay_run_id, code, save=True) == position:
                        record["advanced"] = True
            return {"action": "ran", **record}
        finally:
            if not plan or self.read_lock() == lock:
                self.lock_file.unlink(missing_ok=True)
                if reserved:
                    result_file.unlink(missing_ok=True)

    # 状態 ----------------------------------------------------------------------
    def status(self):
        at = self.clock()
        out = {"now": now_text(at), "stopped": self.stop_file.exists()}
        try:
            limits, entries = self.limits(), self.schedule()
        except Refused as error:
            return {**out, "error": str(error)}
        info = self.read_lock()
        out["running"] = info if info and lock_alive(info, self.started) else None
        if info and not out["running"]:
            out["stale_lock"] = info
        window = self.active_window(at, limits)
        out["window"] = window
        runs, minutes, per_case = self.usage(at, limits)
        out["today"] = {"runs": runs, "minutes": minutes, "max_runs": limits["max_runs_per_day"],
                        "max_minutes": limits["max_minutes_per_day"]}
        out["holds"] = []
        if self.holds.is_dir():
            for path in sorted(self.holds.glob("case-*.json")):
                try:
                    out["holds"].append(json.loads(path.read_text(encoding="utf-8")))
                except ValueError:
                    out["holds"].append({"case": path.stem, "reason": "保留の記録を読めません"})
        out["claude_token"] = self.claude_token.status()
        out["schedule"] = [{**entry, "blockers": self.blockers(entry, per_case, limits)} for entry in entries]
        recent = []
        for back in range(0, 3):
            recent += [r for r in self.records(at.date() - timedelta(days=back)) if r.get("event") == "end"]
        out["recent"] = sorted(recent, key=lambda r: r.get("at", ""))[-5:]
        return out

    # 予定・上限の変更（利用者の指示で） ----------------------------------------
    def schedule_add(self, case, project, task=None, mode="auto", rounds=1):
        refuse_inside_run()
        self.store.read(case)
        project = Path(project).resolve()
        if not project.is_dir():
            raise Refused(f"作業フォルダーがありません：{project}")
        entries = [e for e in self.schedule() if e["case"] != case]
        entry = {"case": case, "project": str(project), "task": task or None, "mode": mode, "rounds": rounds,
                 "enabled": True}
        entries.append(entry)
        self.write_json("schedule.json", {"entries": entries})
        self.schedule()
        return entry

    def schedule_remove(self, case):
        refuse_inside_run()
        entries = self.schedule()
        kept = [e for e in entries if e["case"] != case]
        if len(kept) == len(entries):
            raise Refused("この案件は予定にありません。")
        self.write_json("schedule.json", {"entries": kept})

    def set_limits(self, changes):
        refuse_inside_run()
        merged = validate_limits({**self.limits(), **changes})
        self.write_json("limits.json", merged)
        return merged


def validate_limits(data):
    if not isinstance(data, dict):
        raise Refused("limits.json の形が不正です。")
    merged = {**DEFAULT_LIMITS, **data}
    for key, (low, high) in LIMIT_RANGES.items():
        value = merged[key]
        if not isinstance(value, int) or isinstance(value, bool) or not low <= value <= high:
            raise Refused(f"limits.json の {key} は {low}〜{high} の整数にしてください。")
    windows = merged["windows"]
    if not isinstance(windows, list) or len(windows) > 12:
        raise Refused("limits.json の windows が不正です。")
    for window in windows:
        if (not isinstance(window, dict) or window.get("mode") not in MODES
                or not all(isinstance(window.get(k), str) and WINDOW.fullmatch(window[k]) for k in ("start", "end"))
                or window["start"] == window["end"]):
            raise Refused("limits.json の windows は {start: \"HH:MM\", end: \"HH:MM\", mode: watch|unattended} の並びにしてください。")
    return merged


def release_blocked(base, *, resume=False):
    """Mirror native/internal/releasejournal. Scheduled tick owns release.lock."""
    def unique(pairs):
        if len(dict(pairs)) != len(pairs):
            raise ValueError("duplicate release field")
        return dict(pairs)

    def present(path):
        try:
            path.lstat()
        except FileNotFoundError:
            return False
        return True

    try:
        if present(base / "release-pending.json") or resume and present(base / "release.lock"):
            return True
        history = base / "release-history.jsonl"
        if not present(history):
            return False
        if history.is_symlink() or not history.is_file() or not history.stat().st_size:
            return True
        active = None
        manual = False
        with history.open(encoding="utf-8", newline="") as stream:
            for line in stream:
                row = json.loads(line, object_pairs_hook=unique)
                if (not line.endswith("\n") or not isinstance(row, dict)
                        or set(row) != {"At", "From", "To", "Revision", "Result", "Changes"}
                        or not all(isinstance(v, str) for v in row.values())
                        or not datetime.fromisoformat(row["At"]).tzinfo
                        or not re.fullmatch("[0-9a-f]{40}", row["Revision"])
                        or row["From"] == row["To"]
                        or not all(re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?", row[k])
                                   for k in ("From", "To"))):
                    return True
                key = row["From"], row["To"], row["Revision"]
                result = row["Result"]
                if result in ("prepared", "preparation-failed", "activation-failed",
                              "routine-preparation-failed", "routine-tests-failed", "routine-deferred"):
                    continue
                if result == "begin" and active is None:
                    active = key
                elif active != key or manual and result != "recovered":
                    return True
                elif result == "manual-intervention":
                    manual = True
                elif result in ("activated", "restored", "recovered"):
                    active, manual = None, False
                else:
                    return True
        return active is not None
    except (OSError, ValueError, RecursionError):
        return True


def refuse_inside_run():
    if os.environ.get(RUN_ENV):
        raise Refused("自動運転の実行の中からは、保留の解除・予定・上限・再開を変えられません（利用者が行います）。")


def default_binding(project):
    """作業フォルダーが結び付いている案件（なければ None）。"""
    import dev

    top = dev.git(project, "rev-parse", "--show-toplevel")
    if top.returncode != 0:
        return None
    bound = dev.binding_for(Path(top.stdout.strip()))
    return bound["case"] if bound else None


def parse_window(text):
    match = re.fullmatch(r"(\d\d:\d\d)-(\d\d:\d\d):(watch|unattended)", text)
    if not match:
        raise argparse.ArgumentTypeError("HH:MM-HH:MM:watch|unattended の形で指定してください（例 23:00-07:00:unattended）。")
    return {"start": match[1], "end": match[2], "mode": match[3]}


# 点検・登録 --------------------------------------------------------------------
def doctor(pilot, live=False):
    sys.path.insert(0, str(HOME / "extensions" / "relay"))
    import relay

    checks = []

    def add(name, ok, detail=""):
        checks.append({"check": name, "ok": ok, "detail": detail})
    for side in (relay.CLAUDE, relay.CODEX):
        try:
            exe = relay.find_exe(side)
            version = subprocess.run([str(exe), "--version"], capture_output=True, text=True, timeout=60)
            add(f"{side} の CLI", version.returncode == 0, (version.stdout or version.stderr).strip()[:120])
        except (relay.RelayStopped, OSError, subprocess.SubprocessError) as error:
            add(f"{side} の CLI", False, str(error))
    token = pilot.claude_token.status()
    # 保存していないときは失敗にしない（auth login でログインしていれば動く。夜に期限が切れることがあるだけ）。
    add("Claude の長期トークン", (token["saved"] or not token.get("error")) and not token.get("warning"),
        token.get("error") or token.get("warning") or (f"残り約 {token['days_left']} 日" if token["saved"]
                                                        else "未保存（auth login のログインを使う。期限切れを避けるには claude setup-token で作り、claude-token set で保存）"))
    if live:
        live_check(add, relay, pilot.claude_token.load())
    try:
        status = pilot.status()
        add("設定（limits・schedule）", "error" not in status, status.get("error", ""))
        add("前の実行の残り（LOCK）", "stale_lock" not in status, "次の tick で片付けて案件を保留にします" if "stale_lock" in status else "")
        add("全体の停止", not status["stopped"], "停止中" if status["stopped"] else "")
        for entry in status.get("schedule", []):
            add(f"予定 {entry['case']}", not entry["blockers"], "、".join(entry["blockers"]))
        add("保留", not status.get("holds"), "、".join(h["case"] for h in status.get("holds", [])))
    except Refused as error:
        add("設定", False, str(error))
    if sys.platform == "win32":
        # Windows の標準コマンドは OEM の文字コード（日本語なら cp932）で出力する。
        task = subprocess.run(["schtasks", "/Query", "/TN", TASK_NAME], capture_output=True, encoding="oem", errors="replace")
        add("タスクスケジューラーの登録", task.returncode == 0, "" if task.returncode == 0 else "未登録（task-command）")
        lid = subprocess.run(["powercfg", "/qh", "SCHEME_CURRENT", "SUB_BUTTONS", "LIDACTION"],
                             capture_output=True, encoding="oem", errors="replace")
        ac = re.search(r"\bAC\b[^\n]*?0x([0-9a-f]{8})", lid.stdout, re.IGNORECASE)
        add("電源接続時にふたを閉じても動く", bool(ac) and int(ac[1], 16) == 0,
            "" if ac else "確かめられませんでした")
    return checks


def live_check(add, relay, saved_token=None):
    """実際に短く呼んで、ログイン（定額プラン）と無人モードの指定が通るかを確かめる（利用枠をわずかに使う）。
    自動運転と同じく、保存した長期トークンがあれば Claude に渡す（この確認の間だけ）。"""
    previous = os.environ.get("CLAUDE_CODE_OAUTH_TOKEN")
    if saved_token:
        os.environ["CLAUDE_CODE_OAUTH_TOKEN"] = saved_token
    try:
        with tempfile.TemporaryDirectory() as folder:
            subprocess.run(["git", "-C", folder, "init", "-q"], capture_output=True)
            # ログインだけでなく、読み取り専用の役割で道具（コマンド実行・ファイル読み取り）が動くかも確かめる。
            # 応答だけ通り、道具の実行だけが失敗する壊れ方がある（P1-44）。値は毎回ランダムにする。
            secret = secrets.token_hex(8)
            Path(folder, "probe.txt").write_text(secret, encoding="ascii")
            for side in (relay.CLAUDE, relay.CODEX):
                adapter = relay.CliAdapter(side, folder, [folder], timeout=300, unattended=True)
                try:
                    reply = adapter.send("Connectivity check. Do not use any tools. Reply with exactly: OK", "reviewer")
                    add(f"{side} の応答（無人モード）", "OK" in reply, reply.strip()[:80])
                except (relay.RelayStopped, OSError, subprocess.SubprocessError) as error:
                    hint = ("（claude setup-token で作り直し、claude-token set で保存）"
                            if relay.classify(error) == "auth" and side == relay.CLAUDE else "")
                    add(f"{side} の応答（無人モード）", False, str(error)[:300] + hint)
                    continue
                try:
                    reply = adapter.send("Tool check. Read the file probe.txt in the current folder (read only, change "
                                         "nothing) and reply with only its contents.", "reviewer")
                    add(f"{side} の読み取り（無人モード）", secret in reply,
                        "" if secret in reply else "一時フォルダーのファイルを読めませんでした：" + reply.strip()[:120])
                except (relay.RelayStopped, OSError, subprocess.SubprocessError) as error:
                    add(f"{side} の読み取り（無人モード）", False, str(error)[:300])
    finally:
        if saved_token:
            if previous is None:
                os.environ.pop("CLAUDE_CODE_OAUTH_TOKEN", None)
            else:
                os.environ["CLAUDE_CODE_OAUTH_TOKEN"] = previous


TASK_NAME = "ai-org autopilot"


def task_command(pilot, write=False):
    """タスクスケジューラーの登録コマンド。利用者がログオン中だけ・15分ごと。tick.cmd が作業フォルダーと文字コードを決める。"""
    script = pilot.root / "tick.cmd"
    # 日本語を含むパス（データフォルダー）は書かない：記録の場所は Python が決める（tick --log）。
    lines = ["@echo off", "set PYTHONUTF8=1", f'cd /d "{HOME}"', f'"{sys.executable}" "{HERE / "autopilot.py"}" tick --log']
    text = "\r\n".join(lines) + "\r\n"
    if not text.isascii():
        raise Refused(f"使う版または Python の場所に ASCII 以外の文字があります（{HOME}）。tick.cmd を作れません。")
    if write:  # 登録のときだけ書く（表示だけで、登録済みのタスクが呼ぶ tick.cmd を書き換えない）
        pilot.root.mkdir(parents=True, exist_ok=True)
        script.write_text(text, encoding="ascii", newline="")
    return text, ["schtasks", "/Create", "/TN", TASK_NAME, "/SC", "MINUTE", "/MO", "15", "/IT", "/F", "/TR", f'"{script}"']


def main(argv=None):
    for stream in (sys.stdout, sys.stderr):
        if stream is not None:
            stream.reconfigure(encoding="utf-8")
    parser = argparse.ArgumentParser(description="ai-org の自動運転（人がいない時間の作業。人はいつでも止められる）")
    sub = parser.add_subparsers(dest="command", required=True)
    tick = sub.add_parser("tick")
    tick.add_argument("--dry-run", action="store_true")
    tick.add_argument("--queue", metavar="CASE", help="承認済みの作業一覧を順番に実行（Go判定が必須）")
    tick.add_argument("--log", action="store_true", help="結果をデータフォルダーの autopilot\\tick.log に追記する（タスク用）")
    for name in ("status", "stop", "resume"):
        sub.add_parser(name)
    sub.add_parser("doctor").add_argument("--live", action="store_true",
                                          help="Claude・Codex を実際に短く呼んでログインを確かめる（利用枠をわずかに使う）")
    token = sub.add_parser("claude-token", help="Claude の長期トークン（claude setup-token で作る）")
    token.add_argument("action", choices=("set", "status", "clear"))
    sub.add_parser("task-command").add_argument("--install", action="store_true",
                                                help="登録する（利用者の確認を得てから）")
    release = sub.add_parser("release-hold")
    release.add_argument("--case", required=True)
    release.add_argument("--note", default="")
    schedule = sub.add_parser("schedule").add_subparsers(dest="action", required=True)
    schedule.add_parser("list")
    add = schedule.add_parser("add")
    add.add_argument("--case", required=True)
    add.add_argument("--project", required=True)
    add.add_argument("--task", help="省くと案件の STATUS.md の「次の作業」から進める")
    add.add_argument("--mode", choices=("auto", *MODES), default="auto")
    add.add_argument("--rounds", type=int, default=1, choices=range(1, 6))
    schedule.add_parser("remove").add_argument("--case", required=True)
    limits = sub.add_parser("limits").add_subparsers(dest="action", required=True)
    limits.add_parser("show")
    change = limits.add_parser("set")
    change.add_argument("--window", action="append", type=parse_window, help="HH:MM-HH:MM:watch|unattended（並べて複数）")
    for key in LIMIT_RANGES:
        change.add_argument("--" + key.replace("_", "-"), type=int, dest=key)
    args = parser.parse_args(argv)
    from workspace_hub import CaseStore

    pilot = Autopilot(CaseStore())
    try:
        if args.command == "tick":
            try:
                if args.queue:
                    refuse_inside_run()
                    result = pilot.queued_tick(args.queue, True) if args.dry_run else pilot.drain(args.queue)
                else:
                    result = pilot.tick(dry_run=args.dry_run)
            except (Refused, ValueError, OSError) as error:
                result = {"action": "error", "why": str(error)}
            if args.log:
                pilot.root.mkdir(parents=True, exist_ok=True)
                with (pilot.root / "tick.log").open("a", encoding="utf-8") as stream:
                    stream.write(json.dumps({"at": now_text(datetime.now()), **result}, ensure_ascii=False, default=str) + "\n")
            if result.get("action") == "error":
                raise Refused(result["why"])
        elif args.command == "status":
            result = pilot.status()
        elif args.command == "stop":
            result = {"stopped": True, "relay_stops": pilot.stop(),
                      "note": "動いている中継は数秒で止まり、その案件は保留になります。再開は resume と release-hold。"}
        elif args.command == "resume":
            result = {"resumed": True, "relay_stops_cleared": pilot.resume(),
                      "note": "保留中の案件は release-hold で解くまで動きません。"}
        elif args.command == "claude-token":
            if args.action == "set":
                import getpass

                # 画面に出さずに受け取る（貼り付けて Enter）。値は記録・表示しない。
                prompt = "claude setup-token が表示したトークンを貼り付けて Enter："
                if sys.stdin.isatty():
                    value = getpass.getpass(prompt)
                else:  # Git Bash などでは画面に出る。パイプでも受け取れる
                    print(prompt + "（この端末では入力が画面に出ます）", file=sys.stderr)
                    value = sys.stdin.readline()
                result = {**pilot.claude_token.save(value),
                          "next": "doctor --live で、このトークンで Claude が応答するか確かめてください。"}
            elif args.action == "clear":
                pilot.claude_token.clear()
                result = {"cleared": True}
            else:
                result = pilot.claude_token.status()
        elif args.command == "release-hold":
            pilot.release_hold(args.case, args.note)
            result = {"released": args.case}
        elif args.command == "schedule":
            if args.action == "list":
                result = pilot.schedule()
            elif args.action == "add":
                result = pilot.schedule_add(args.case, args.project, args.task, args.mode, args.rounds)
            else:
                pilot.schedule_remove(args.case)
                result = {"removed": args.case}
        elif args.command == "limits":
            if args.action == "show":
                result = pilot.limits()
            else:
                changes = {key: getattr(args, key) for key in LIMIT_RANGES if getattr(args, key) is not None}
                if args.window:
                    changes["windows"] = args.window
                if not changes:
                    raise Refused("変える値を指定してください。")
                result = pilot.set_limits(changes)
        elif args.command == "doctor":
            result = doctor(pilot, live=args.live)
            print(json.dumps(result, ensure_ascii=False, indent=1))
            return 0 if all(item["ok"] for item in result) else 1
        else:
            installed = HOME.resolve().is_relative_to(Path(os.environ.get("LOCALAPPDATA", "")).resolve() / "ai-org")
            text, cmd = task_command(pilot)
            result = {"command": subprocess.list2cmdline(cmd), "script": str(pilot.root / "tick.cmd"), "script_text": text,
                      "uses_installed_version": installed,
                      "note": "利用者の確認を得てから --install で登録します（ログオン中だけ・15分ごと・同時実行しない・電源接続時だけ）。"}
            if args.install:
                if not installed:
                    raise Refused("開発中のコードからは登録しません。使う版（%LOCALAPPDATA%\\ai-org\\<版>）の autopilot.py で実行してください。")
                refuse_inside_run()
                task_command(pilot, write=True)
                done = subprocess.run(cmd, capture_output=True, text=True, errors="replace")
                if done.returncode != 0:
                    raise Refused(f"登録できませんでした：{(done.stderr or done.stdout).strip()}")
                result["installed"] = True
        print(json.dumps(result, ensure_ascii=False, indent=1, default=str))
        return 0
    except (Refused, ValueError, OSError) as error:
        print(f"[ai-org autopilot] 中止：{error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
