"""コードの AI が残す JSONL を読み取る。記録への書き込みやアプリ操作は行わない。"""
import json
from pathlib import Path
import re


# 終わりの印：行頭の「RELAY: <印> <relay-id>」。relay-id は、どの依頼への返答かを示す（古い返答と取り違えない）。
MARKER = re.compile(r"^[ \t>*`]*RELAY:[ \t]*([A-Z_]+)(?:[ \t]+`?([0-9A-Za-z-]+))?", re.MULTILINE)
MARK_TAIL = " \t\u3000\u00a0*_`~\\|\"'」』）)]】.。"  # 印の後に付いていてよい飾り
READY, BLOCKED, APPROVED, CHANGES = "READY_FOR_REVIEW", "BLOCKED", "APPROVED", "CHANGES_REQUESTED"
PLANNED, ANSWERED, ASK, REPLAN = "PLANNED", "ANSWERED", "CONSULT", "REPLAN"
KNOWN = {READY, BLOCKED, APPROVED, CHANGES, PLANNED, ANSWERED, ASK, REPLAN}


def reply_lines(text):
    return (text or "").replace("\r\n", "\n").replace("\r", "\n").split("\n")


def own_marker(text, nonce, *, require_id=False):
    """中継の印。返答の最後の空でない行だけを見て、前の行には戻らない。

    前の行の印は引用や例のことがあるので、最後の行が正規の印でなければ None（中継は止まる）。
    別の依頼の relay-id や、印の後に飾りのほかの文字が続く行も受け取らない。Go 版の ownMark と同じ規則。"""
    last = next((line for line in reversed(reply_lines(text)) if line.strip()), "")
    match = MARKER.match(last)
    if match is None or match.group(1) not in KNOWN or match.group(2) not in (None, nonce) or last[match.end():].strip(MARK_TAIL):
        return None
    if require_id and match.group(2) is None:
        return None
    return match.group(1)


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


_AGENTS = re.compile(r"# AGENTS\.md instructions(?: for [^\r\n]+)?\r?\n\s*<INSTRUCTIONS>")
_RELAY = re.compile(r'<relay from="[^"]+" session="[^"]+" current-time="[^"]+">')


def automatic_user(app, event, text, turn):
    """Consume complete blocks from the front. Never search past unrecognised text."""
    if app == "claude":
        origin = event.get("origin")
        source = origin.get("kind") if isinstance(origin, dict) else None
        if source == "human":
            return False
        if event.get("isMeta") is True or event.get("isCompactSummary") is True:
            return True
        if origin is not None and source != "task-notification":
            return False
        tags = ("task-notification", "system-reminder", "side-sessions-event")
        header, close = (_RELAY if source else None), "</relay>"
    else:
        tags = ("environment_context",)
        if turn:
            tags += ("send_user_message_question_reply",)
        header, close = _AGENTS, "</INSTRUCTIONS>"
    body = text.strip()
    while body:
        match = header and header.match(body)
        if match:
            start, end = match.end(), close
        else:
            tag = next((t for t in tags if body.startswith(f"<{t}>")), None)
            if not tag:
                return False
            start, end = len(tag) + 2, f"</{tag}>"
        pos = body.find(end, start)
        if pos < 0:
            return False
        body = body[pos + len(end):].lstrip()
    return bool(text.strip())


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

    def complete(self, state):
        state["done"] = True
        text = state["parts"][-1]
        if own_marker(text, self.nonce, require_id=True):
            state["confirmed"] = text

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
        if self.app == "claude" and kind == "attachment":
            attachment = event.get("attachment")
            if isinstance(attachment, dict) and attachment.get("type") == "queued_command":
                origin = attachment.get("origin")
                if isinstance(origin, dict) and origin.get("kind") == "human":
                    state.update(active=False, confirmed=None, parts=[], done=False)
            return
        if self.app == "claude" and kind in {"user", "assistant"}:
            message = event.get("message", {})
            if not isinstance(message, dict):
                return
            role, text = kind, content_text(message.get("content"))
            complete = role == "assistant" and message.get("stop_reason") == "end_turn"
        elif self.app == "codex" and isinstance(payload, dict):
            turn = payload.get("turn_id")
            event_type = payload.get("type") if kind == "event_msg" else None
            # A background command may report its original turn long after it ended.
            if kind == "turn_context" or event_type == "task_started":
                if isinstance(turn, str) and turn:
                    if state.get("turn") not in (None, turn):
                        state.update(active=False, parts=[], done=False)
                    state["turn"] = turn
                return
            if event_type in ("turn_aborted", "task_complete"):
                if isinstance(turn, str) and turn and state.get("turn") not in (None, turn):
                    return
                if event_type == "turn_aborted":
                    if state["active"]:
                        state["confirmed"] = None
                    state.update(active=False, parts=[], done=False, turn=None)
                elif state["active"] and state["parts"]:
                    self.complete(state)
                return
            if kind == "response_item" and payload.get("type") == "message":
                role, text = payload.get("role"), content_text(payload.get("content"))
                if role == "assistant":
                    # 現行 Codex は phase を記録する。phase のない旧形式だけ channel を使う。
                    if "phase" in payload:
                        if payload["phase"] != "final_answer":
                            return
                    elif payload.get("channel") not in {None, "final"}:
                        return
        if role == "user" and text:
            if automatic_user(self.app, event, text, state.get("turn")):
                # A continuation needs its own final message and completion.
                state.update(parts=[], done=False)
                return
            matches = matches_request(text, self.nonce)
            state["confirmed"] = None
            state["active"] = matches
            state["parts"], state["done"] = [], False
            if matches:
                state["matched"] = True
        elif role == "assistant" and state["active"]:
            if text:
                state["parts"] = [text]  # 途中の返答にある印を、後の完了と組み合わせない。
                state["done"] = False
            if complete and text:
                self.complete(state)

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
            if state.get("confirmed"):
                return state["confirmed"]
            if state["active"] and state["done"]:
                return "\n".join(state["parts"])
        return None
