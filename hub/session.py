"""作業の開始・状態確認・停止報告・終了を1つずつのコマンドにまとめる（中核。開発固有の処理は入れない）。

基盤の手順：work-state → claim → confirm-direction → 作業 → STATUS 更新 → release。
本人確認はトークンファイルで行う。トークンファイルは会話（セッション）ごとに別の場所に置き、作業中だけ保持する。
判定はすべて、案件の記録を読めないときや想定外のときに「止める」側に倒す。
"""
from datetime import date
from hashlib import sha256
import os
from pathlib import Path
import re
import secrets
import tempfile
import uuid

from case_editing import CaseEditing
from workspace_hub import CaseStore

STATUS_UPDATED = re.compile(r"^更新[：:]\s*(\d{4}-\d{2}-\d{2})")


def default_token_dir():
    return Path(os.environ.get("AI_ORG_TOKEN_DIR") or Path(tempfile.gettempdir()) / "ai-org")


def create_private(path, flags):
    """Exclusive create with no inherited read access, including before the first write."""
    if os.name != "nt":
        return os.open(path, flags, 0o600)
    import ctypes as ct
    from ctypes import wintypes as w
    import msvcrt

    class Attributes(ct.Structure):
        _fields_ = [("size", w.DWORD), ("descriptor", w.LPVOID), ("inherit", w.BOOL)]

    kernel = ct.WinDLL("kernel32", use_last_error=True)
    adv = ct.WinDLL("advapi32", use_last_error=True)
    process = w.HANDLE(-1)
    handle = w.HANDLE()
    if not adv.OpenProcessToken(process, 8, ct.byref(handle)):  # TOKEN_QUERY
        raise ct.WinError(ct.get_last_error())
    try:
        user = ct.create_string_buffer(256)  # TOKEN_USER header and SID (at most 68 bytes)
        length = w.DWORD()
        if not adv.GetTokenInformation(handle, 1, user, len(user), ct.byref(length)):
            raise ct.WinError(ct.get_last_error())
        sid = w.LPWSTR()
        if not adv.ConvertSidToStringSidW(w.LPVOID.from_buffer(user), ct.byref(sid)):
            raise ct.WinError(ct.get_last_error())
        try:
            spec = f"D:P(A;;FA;;;SY)(A;;FA;;;{sid.value})"
        finally:
            kernel.LocalFree(sid)
    finally:
        kernel.CloseHandle(handle)
    sd = w.LPVOID()
    if not adv.ConvertStringSecurityDescriptorToSecurityDescriptorW(spec, 1, ct.byref(sd), None):
        raise ct.WinError(ct.get_last_error())
    try:
        sa = Attributes(ct.sizeof(Attributes), sd, False)
        kernel.CreateFileW.restype = w.HANDLE
        raw = kernel.CreateFileW(path, w.DWORD(0x40000000), 0, ct.byref(sa), 1, 0x80, None)
        if raw == w.HANDLE(-1).value:
            raise ct.WinError(ct.get_last_error())
        try:
            return msvcrt.open_osfhandle(raw, os.O_WRONLY | os.O_BINARY)
        except OSError:
            kernel.CloseHandle(w.HANDLE(raw))
            raise
    finally:
        kernel.LocalFree(sd)


def read_token(token_file):
    path = Path(token_file)
    try:
        token = path.read_text(encoding="utf-8").strip()
    except (OSError, UnicodeError):
        return None
    return token or None


def token_matches(owner, token_file):
    if owner is None or not token_file:
        return False
    token = read_token(token_file)
    if token is None:
        return False
    return secrets.compare_digest(owner["proof"], sha256(token.encode()).hexdigest())


class Session:
    def __init__(self, case_id, store=None):
        self.store = store or CaseStore()
        self.case_id = case_id
        self.editing = CaseEditing(self.store, case_id)

    # 状態 ---------------------------------------------------------------
    def view(self, token_file=None):
        control = self.editing.control_view()
        owner = self.editing.current()
        return {
            "case": self.case_id,
            "state": control["state"],
            "phase": control["phase"],
            "request_id": control.get("request_id"),
            "direction": control.get("direction", ""),
            "needs_direction_confirmation": control["needs_direction_confirmation"],
            "owner": owner["agent"] if owner else None,
            "owner_since": owner["since"] if owner else None,
            "mine": token_matches(owner, token_file),
            "token_file": str(token_file) if token_file else None,
        }

    def block_reason(self, token_file):
        """書き込んでよければ None、だめなら理由を返す。記録が壊れていても理由を返す（止める）。"""
        try:
            control = self.editing.control_view()
            owner = self.editing.current()
        except (OSError, ValueError) as error:
            return f"案件の記録を読み取れません：{error}"
        if control["state"] != "active":
            return "案件が停止中です。案件画面で再開されるまで書き込みません。"
        if owner is None:
            return "誰も編集権を持っていません。ai-org start で編集権を取得してください。"
        if not token_file:
            return f"この会話のトークンファイルが指定されていません（現在の保持者：{owner['agent']}）。"
        if not token_matches(owner, token_file):
            return (f"この会話は編集権を持っていません（現在の保持者：{owner['agent']}）。"
                    "異常終了した会話の編集権は、基盤の recover 手順で復旧してください。")
        if control["needs_direction_confirmation"]:
            return "再開後の方針確認（confirm-direction）が未記録です。ai-org start を実行してください。"
        return None

    # 開始 ---------------------------------------------------------------
    def start(self, agent, token_file=None, *, existing_token_file=None):
        control = self.editing.control_view()
        if control["state"] != "active":
            raise ValueError(f"案件が停止中です（phase={control['phase']}、停止要求ID={control.get('request_id')}）。"
                             "新しい作業を始めず、途中成果物と未完了事項を利用者に示してください。")
        owner = self.editing.current()
        if owner is not None and not token_file:
            token_file = existing_token_file
        if owner is not None and not token_matches(owner, token_file):
            raise ValueError(f"編集権は {owner['agent']} が持っています。前の担当（異常終了した会話を含む）の"
                             "編集権を勝手に解除せず、基盤の recover 手順に従ってください。")
        claimed = False
        if owner is None:
            if not token_file:
                token_file = default_token_dir() / f"{self.case_id}-{uuid.uuid4().hex}.token"
            token_file = Path(token_file)

            def save_token(token):
                # Exclusive creation under the case gate. A different case can
                # race for the same path, so checking existence is insufficient.
                try:
                    token_file.parent.mkdir(parents=True, exist_ok=True)
                    stream = open(token_file, "x", encoding="utf-8",
                                  opener=create_private)
                except FileExistsError as error:
                    raise ValueError("保存先が既に存在します。上書きせず中止しました。"
                                     "--token-file を省くか、案件ごとに新しいパスを指定してください。") from error
                except OSError as error:
                    raise ValueError(f"トークンファイルを作成できません：{error}") from error
                try:
                    with stream:
                        stream.write(token)
                        stream.flush()
                        os.fsync(stream.fileno())
                    if read_token(token_file) != token:
                        raise OSError("トークンの保存を確認できません。")
                except OSError as error:
                    token_file.unlink(missing_ok=True)
                    raise ValueError(f"トークンを保存できず、編集権を取得しませんでした：{error}") from error

            # Keep a verified credential if owner publication has an uncertain outcome.
            self.editing.acquire(agent, save_token=save_token)
            claimed = True
        confirmed = False
        # 再開されたことのある案件では、今の編集権で方針の確認を記録する（記録済みなら何もしない）。
        if "resumed_at" in control:
            self.editing.confirm_direction(read_token(token_file), control["request_id"])
            confirmed = True
        try:
            turn = self.store.turn_note(self.case_id, agent)
        except (OSError, ValueError) as error:
            turn = f"担当予定を読み取れません：{error}"
        return {"claimed": claimed, "confirmed": confirmed, "token_file": str(token_file),
                "direction": control.get("direction", ""), "turn": turn}

    # 停止報告 -----------------------------------------------------------
    def pause_ack(self, token_file):
        control = self.editing.control_view()
        if control["phase"] != "pending":
            raise ValueError(f"報告が必要な停止要求はありません（phase={control['phase']}）。")
        token = read_token(token_file)
        if token is None:
            raise ValueError("トークンファイルを読めません。")
        self.editing.acknowledge_pause(token, control["request_id"])

    # 終了 ---------------------------------------------------------------
    def status_is_current(self, today=None):
        """案件の STATUS.md の冒頭10行にある「更新」行が今日か。"""
        today = (today or date.today()).isoformat()
        path = self.store.folder(self.case_id) / "STATUS.md"
        try:
            lines = path.read_text(encoding="utf-8").splitlines()[:10]
        except OSError:
            return False
        return any((m := STATUS_UPDATED.match(line)) and m.group(1) == today for line in lines)

    def finish(self, token_file, status_unchanged=False, today=None, turn_done=False):
        token = read_token(token_file)
        if token is None or not token_matches(self.editing.current(), token_file):
            raise ValueError("この会話は編集権を持っていません。")
        notes = []
        if not self.status_is_current(today):
            if not status_unchanged:
                raise ValueError("案件の STATUS.md 冒頭の「更新」行が今日ではありません。記録を更新してから終えてください。"
                                 "状態が変わらない作業なら --status-unchanged を付けてください。")
            notes.append("案件の STATUS.md を更新していません（--status-unchanged）。")
        note = self.editing.release(token, complete_turn=turn_done)
        if note:
            notes.append(note)
        elif not turn_done:
            try:
                alternate = self.store.roles(self.case_id)["alternate"]
            except (OSError, ValueError):
                alternate = False
            if alternate:
                notes.append("交互：番は保ちました（作業の途中）。実装とレビューを終えたときは --turn-done を付けて終えると、"
                             "実装とレビューが入れ替わります。")
        try:
            Path(token_file).unlink()
        except OSError as error:
            notes.append(f"トークンファイルを消せませんでした：{error}")
        return notes
