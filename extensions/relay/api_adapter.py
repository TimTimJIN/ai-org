"""明示的な research --mode api 専用。キーは環境から読み、認証ヘッダー以外に入れない。"""
from dataclasses import dataclass
import json
import os
from queue import Empty, Queue
import re
from threading import Thread
import time
import urllib.error
import urllib.request

from relay import RelayStopped


KEYS = {"anthropic": ("ANTHROPIC_API_KEY",),
        "gemini": ("GEMINI_API_KEY", "JIN_STRATEGY_GEMINI_API_KEY")}
MODEL = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,127}\Z")
MAX_RESPONSE_BYTES = 2 * 1024 * 1024
API_CONTEXT = ("この接続はテキスト生成のみで、ブラウザー・検索・ファイル操作・コマンド実行の道具は提供されていません。"
               "URLを実際に開いた・外部情報を調査済みとは書かず、入力で与えられた資料と未確認事項を区別してください。")


class HttpFailure(Exception):
    def __init__(self, status):
        self.status = status


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None  # キーを別の送信先に転送しない。


def post_json(url, headers, payload, timeout):
    request = urllib.request.Request(url, data=json.dumps(payload, ensure_ascii=False).encode("utf-8"),
                                     headers={"Content-Type": "application/json", "Accept": "application/json", **headers},
                                     method="POST")
    try:
        with urllib.request.build_opener(NoRedirect()).open(request, timeout=timeout) as response:
            raw = response.read(MAX_RESPONSE_BYTES + 1)
            if len(raw) > MAX_RESPONSE_BYTES:
                raise ValueError("API response too large")
            return json.loads(raw)
    except urllib.error.HTTPError as error:
        status = error.code
        error.close()
        # レスポンス本文や例外のreprには認証情報・入力が含まれ得るため外へ出さない。
        raise HttpFailure(status) from None


@dataclass
class ApiBudget:
    max_calls: int = 8
    max_input_chars: int = 50000
    used: int = 0

    def __post_init__(self):
        if not 1 <= self.max_calls <= 20 or not 1 <= self.max_input_chars <= 1000000:
            raise RelayStopped("API呼び出し上限は1〜20、入力文字数上限は1〜1000000で指定してください。")

    def reserve(self, prompt):
        if len(prompt) > self.max_input_chars:
            raise RelayStopped("API入力が文字数上限を超えました。送信していません。")
        if self.used >= self.max_calls:
            raise RelayStopped(f"API呼び出しが上限（{self.max_calls} 回）に達しました。")
        self.used += 1  # 失敗・応答不明も1回。自動再試行しない。


class ApiAdapter:
    def __init__(self, provider, model, budget, *, key_env=None, max_output_tokens=4096,
                 timeout=90, env=None, transport=post_json):
        if provider not in KEYS or not isinstance(model, str) or not MODEL.fullmatch(model):
            raise RelayStopped("APIのプロバイダーとモデル名を正しく指定してください。")
        key_env = key_env or KEYS[provider][0]
        if key_env not in KEYS[provider]:
            raise RelayStopped(f"{provider} のキー環境変数名が対応一覧にありません。")
        if not 1 <= max_output_tokens <= 8192 or timeout <= 0:
            raise RelayStopped("API出力上限は1〜8192トークン、待ち時間は正の値を指定してください。")
        self.provider, self.model, self.budget = provider, model, budget
        self.key_env, self.max_output_tokens, self.timeout = key_env, max_output_tokens, timeout
        self.env, self.transport = os.environ if env is None else env, transport
        self.last_usage = {}
        self.last_status = "not_sent"
        self.last_finish_reason = None

    def describe(self):
        return f"{self.provider}（API：{self.model}）"

    def check(self):
        if not self.env.get(self.key_env, "").strip():
            raise RelayStopped(f"{self.key_env} が未設定です。APIキーの値は引数に渡さず、環境変数に設定してください。")

    def request(self, prompt):
        self.check()
        key = self.env[self.key_env].strip()
        if self.provider == "anthropic":
            return ("https://api.anthropic.com/v1/messages",
                    {"x-api-key": key, "anthropic-version": "2023-06-01"},
                    {"model": self.model, "max_tokens": self.max_output_tokens, "system": API_CONTEXT,
                     "messages": [{"role": "user", "content": prompt}]})
        return (f"https://generativelanguage.googleapis.com/v1beta/models/{self.model}:generateContent",
                {"x-goog-api-key": key},
                {"contents": [{"role": "user", "parts": [{"text": prompt}]}],
                 "systemInstruction": {"parts": [{"text": API_CONTEXT}]},
                 "generationConfig": {"maxOutputTokens": self.max_output_tokens, "candidateCount": 1}})

    def parse(self, data):
        if self.provider == "anthropic":
            reason = data.get("stop_reason")
            self.last_finish_reason = reason if reason in ("end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn", "refusal", "model_context_window_exceeded") else "other"
            raw_usage = data.get("usage", {})
            self.last_usage = {key: raw_usage[key] for key in ("input_tokens", "output_tokens")
                               if type(raw_usage.get(key)) is int and raw_usage[key] >= 0}
            if data.get("stop_reason") != "end_turn":
                raise ValueError("incomplete or tool response")
            parts = data["content"]
            if any(part.get("type") not in ("text", "thinking", "redacted_thinking") for part in parts):
                raise ValueError("tool response unsupported")
            text = "\n".join(part["text"] for part in parts if part.get("type") == "text")
        else:
            raw_usage = data.get("usageMetadata", {})
            self.last_usage = {name: raw_usage[key] for name, key in (("input_tokens", "promptTokenCount"),
                               ("output_tokens", "candidatesTokenCount"), ("thinking_tokens", "thoughtsTokenCount"))
                               if type(raw_usage.get(key)) is int and raw_usage[key] >= 0}
            candidates = data["candidates"]
            if data.get("promptFeedback", {}).get("blockReason") or len(candidates) != 1:
                raise ValueError("blocked or ambiguous response")
            candidate = candidates[0]
            reason = candidate.get("finishReason")
            self.last_finish_reason = reason if reason in ("STOP", "MAX_TOKENS", "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "MALFORMED_FUNCTION_CALL", "OTHER") else "other"
            if candidate.get("finishReason") != "STOP":
                raise ValueError("incomplete response")
            parts = candidate["content"]["parts"]
            if any("text" not in part for part in parts):
                raise ValueError("non-text response unsupported")
            text = "\n".join(part["text"] for part in parts if not part.get("thought"))
        if not text.strip():
            raise ValueError("empty response")
        return text

    def send(self, prompt, role, should_stop=None):
        self.last_usage = {}
        self.last_status = "not_sent"
        self.last_finish_reason = None
        if should_stop:
            should_stop()
        url, headers, payload = self.request(prompt)
        result = Queue(maxsize=1)

        def work():
            try:
                result.put((True, self.transport(url, headers, payload, self.timeout)))
            except HttpFailure as error:
                result.put((False, f"HTTP {error.status}"))
            except Exception:
                result.put((False, "通信または応答の処理に失敗"))

        # 待機中も停止を確認する。止めた後の応答は捨て、ワーカーはファイルを書かない。
        # 既に送った要求をプロバイダー側で取り消せる保証はない。
        deadline = time.monotonic() + self.timeout
        if should_stop:
            should_stop()
        self.budget.reserve(API_CONTEXT + "\n" + prompt)
        self.last_status = "sent"
        Thread(target=work, daemon=True).start()
        while True:
            if should_stop:
                should_stop(waiting=True)
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                self.last_status = "timeout"
                raise RelayStopped(f"{self.provider} APIが時間内に返答しませんでした。自動再送はしません。")
            try:
                ok, data = result.get(timeout=min(0.2, remaining))
                break
            except Empty:
                continue
        if should_stop:
            should_stop(waiting=True)
        if not ok:
            self.last_status = "error"
            raise RelayStopped(f"{self.provider} API：{data}。自動再送はしません。")
        try:
            text = self.parse(data)
            self.last_status = "complete"
            return text
        except (ValueError, KeyError, TypeError, AttributeError):
            self.last_status = "incomplete"
            raise RelayStopped(f"{self.provider} APIの完全なテキスト応答を確認できません。上限・形式・安全フィルターを確認してください。") from None
