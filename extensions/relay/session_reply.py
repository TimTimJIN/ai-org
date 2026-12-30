"""コードの AI が残す JSONL を読み取る。記録への書き込みやアプリ操作は行わない。"""
import json
from pathlib import Path
import re


def content_text(content):
    if isinstance(content, str):
        return content
    if not isinstance(content, list):
        return ""
    return "\n".join(item.get("text", "") for item in content if isinstance(item, dict)
                     and item.get("type") in {"text", "input_text", "output_text"}
                     and isinstance(item.get("text"), str))


def matches_request(text, nonce):
    """貼り付けの包み・短い前置きと行末のバックスラッシュを許し、両端付近の ID を照合する。

    利用者メッセージだけに使う。本文中央だけの引用や1個だけの ID では選ばない。
    先頭／末尾からそれぞれ1024文字以内に、独立した ID 行が必要。
    """
    pattern = re.compile(r"^[ \t]*relay-id:[ \t]*" + re.escape(nonce) + r"[ \t]*\\?[ \t]*\r?$", re.MULTILINE)
    found = list(pattern.finditer(text))
    return (len(found) >= 2 and found[0].start() <= 1024
            and len(text) - found[-1].end() <= 1024)


class SessionReply:
    """送信後に更新された記録だけを走査し、今回の利用者の文の後にある完了返答を返す。

    追記分だけを読む。途中の JSON 行は次回へ残し、サブエージェント・ツール出力は数えない。
    同じ依頼が複数の記録に見つかれば、会話を一意に決められないため停止する。
    """

    def __init__(self, app, nonce, sent_at, root=None):
        self.app, self.nonce, self.sent_at = app, nonce, sent_at
        self.root = Path(root) if root is not None else Path.home() / (
            ".claude/projects" if app == "claude" else ".codex/sessions")
        self.states = {}
        self.path = None
        self.preferred = None
        self.progress = 0

    def consume(self, state, event):
        if not isinstance(event, dict) or event.get("isSidechain") or event.get("parent_tool_use_id"):
            return
        kind, payload = event.get("type"), event.get("payload", {})
        if self.app == "codex" and kind == "session_meta" and isinstance(payload, dict):
            source = payload.get("source")
            if source == "subagent" or (isinstance(source, dict) and "subagent" in source):
                state["sidechain"] = True
        if state.get("sidechain"):
            return
        role, text, complete = None, "", False
        if self.app == "claude" and kind in {"user", "assistant"}:
            message = event.get("message", {})
            if not isinstance(message, dict):
                return
            role, text = kind, content_text(message.get("content"))
            complete = role == "assistant" and message.get("stop_reason") == "end_turn"
        elif self.app == "codex" and isinstance(payload, dict):
            if kind == "response_item" and payload.get("type") == "message":
                role, text = payload.get("role"), content_text(payload.get("content"))
                if role == "assistant":
                    # 現行 Codex は phase を記録する。phase のない旧形式だけ channel を使う。
                    if "phase" in payload:
                        if payload["phase"] != "final_answer":
                            return
                    elif payload.get("channel") not in {None, "final"}:
                        return
            elif kind == "event_msg" and payload.get("type") == "task_complete":
                if state["active"] and state["parts"]:
                    state["done"] = True
                return
        if role == "user" and text:
            # 自動挿入だけを除く。通知の後ろに依頼が続く場合は利用者の発言。
            body = text.strip()
            if self.app == "claude" and (event.get("isMeta") is True or event.get("isCompactSummary") is True):
                return
            tag = "task-notification" if self.app == "claude" else "environment_context"
            if body.startswith(f"<{tag}>") and body.endswith(f"</{tag}>") and body.count(f"</{tag}>") == 1:
                return
            matches = matches_request(text, self.nonce)
            state["active"] = matches
            state["parts"], state["done"] = [], False
            if matches:
                state["matched"] = True
        elif role == "assistant" and state["active"]:
            if text:
                state["parts"] = [text]  # 途中の返答にある印を、後の完了と組み合わせない。
                state["done"] = False
            if complete and text:
                state["done"] = True

    def poll(self):
        try:
            if self.path:
                paths = [self.path]
            elif self.preferred:
                paths, self.preferred = [self.preferred], None
            else:
                paths = list(self.root.rglob("*.jsonl"))
        except OSError:
            return None
        matched = []
        for path in paths:
            try:
                stat = path.stat()
                if stat.st_mtime < self.sent_at:
                    continue
                state = self.states.setdefault(path, {"offset": 0, "active": False, "matched": False,
                                                      "parts": [], "done": False})
                if stat.st_size < state["offset"]:
                    # ローテーションで文の前後関係を失った記録は使わない。
                    continue
                with path.open("rb") as stream:
                    stream.seek(state["offset"])
                    while True:
                        position = stream.tell()
                        line = stream.readline()
                        if not line or not line.endswith(b"\n"):
                            state["offset"] = position
                            break
                        state["offset"] = stream.tell()
                        try:
                            event = json.loads(line)
                        except (ValueError, UnicodeError):
                            continue
                        self.consume(state, event)
                if state["matched"]:
                    matched.append(path)
            except OSError:
                continue
        if len(matched) > 1:
            raise ValueError("同じ relay-id の利用者の文が複数の記録にあります。送信先を確認してください。")
        if matched:
            self.path = matched[0]
            state = self.states[self.path]
            # 照合した会話の改行済みの追記だけを進みとする（道具・途中経過を含む）。
            if state["active"]:
                self.progress = state["offset"]
            if state["active"] and state["done"]:
                return "\n".join(state["parts"])
        return None
