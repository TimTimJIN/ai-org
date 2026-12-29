"""中継の行き先を決める規則（ルール）。AI の提案は、この規則が認めたときだけ通す。

行き先は4つ：
  claude-chat  Claude アプリのチャット（ファイルを触れない。計画・相談）
  claude-code  Claude アプリの Claude Code（実装・コードレビュー）
  chatgpt      ChatGPT アプリのチャット（ファイルを触れない。計画・相談）
  codex        ChatGPT アプリの Codex（実装・コードレビュー）

1つの依頼（ラウンド）の流れ：
  計画（チャットの AI）→ 実装（担当予定の実装担当）→ コードレビュー（もう一方）→ 承認で終わり。
  指摘があれば実装に戻る。
AI の提案（返答の印）：
  RELAY: CONSULT   実装・レビューの途中で、チャットの AI に相談したい（相談の文は返答の本文）
  RELAY: REPLAN    依頼や計画が不明確なので、計画をやり直したい
規則は、上限・行き先の有無を見て、提案を通すか断るかを決め、理由を残す。
ここは画面も AI も呼ばない。決めるだけ（テストしやすくするため）。
"""
from dataclasses import dataclass, field

from case_guide import CLAUDE, CODEX

CLAUDE_CHAT, CLAUDE_CODE, CHATGPT, CODEX_EP = "claude-chat", "claude-code", "chatgpt", "codex"
ENDPOINTS = {
    # 名前: (表示名, 会社, 種類)
    CLAUDE_CHAT: ("Claude（チャット）", "Anthropic", "chat"),
    CLAUDE_CODE: ("Claude Code", "Anthropic", "code"),
    CHATGPT: ("ChatGPT（チャット）", "OpenAI", "chat"),
    CODEX_EP: ("Codex", "OpenAI", "code"),
}
# 担当予定（ROLES.json）の担当名と、行き先の対応。
CODE_ENDPOINT = {CLAUDE: CLAUDE_CODE, CODEX: CODEX_EP}

PLAN, IMPLEMENT, REVIEW, CONSULT, DONE, STOP = "plan", "implement", "review", "consult", "done", "stop"
STEP_LABEL = {PLAN: "計画", IMPLEMENT: "実装", REVIEW: "コードレビュー", CONSULT: "相談", DONE: "承認・ラウンド終了", STOP: "停止"}
MAX_CONSULTS, MAX_PLANS = 2, 2


def label(endpoint):
    return ENDPOINTS[endpoint][0]


@dataclass
class Decision:
    step: str
    endpoint: str = None
    reason: str = ""
    back_to: str = None  # 相談の答えを返す先（相談したステップ）

    def describe(self):
        where = f"{label(self.endpoint)}で" if self.endpoint else ""
        return f"次は{where}「{STEP_LABEL[self.step]}」：{self.reason}"


@dataclass
class RoundState:
    implementer: str                 # 担当予定の実装担当（CLAUDE / CODEX）
    reviewer: str
    available: set = field(default_factory=set)   # 使える行き先
    plan_first: bool = True
    plans: int = 0
    consults: int = 0
    reviews: int = 0
    asked_by: tuple = None   # 相談した（ステップ, 行き先）。答えをそこへ返す
    keep_roles: bool = False  # 承認されても担当予定を入れ替えない


def other_vendor_chat(state, vendor):
    """別の会社のチャットを優先（別の視点）。なければ同じ会社のチャット。どちらもなければ None。"""
    chats = [ep for ep, (_, v, kind) in ENDPOINTS.items() if kind == "chat" and ep in state.available]
    chats.sort(key=lambda ep: ENDPOINTS[ep][1] == vendor)  # 別の会社が先
    return chats[0] if chats else None


def first_step(state):
    impl = CODE_ENDPOINT[state.implementer]
    if impl not in state.available or CODE_ENDPOINT[state.reviewer] not in state.available:
        return Decision(STOP, reason="担当予定の実装担当・レビュー担当の行き先が用意されていません。")
    if state.plan_first:
        chat = other_vendor_chat(state, ENDPOINTS[impl][1])
        if chat:
            return Decision(PLAN, chat, f"実装担当が {label(impl)} なので、別の視点として{label(chat)}に先に計画を頼む。")
        return Decision(IMPLEMENT, impl, "チャットの AI が用意されていないので、計画を省いて実装から始める。")
    return Decision(IMPLEMENT, impl, "計画を省く設定なので、実装から始める。")


def first_review(state):
    """実装済みのコミットがあるとき：実装を飛ばして、レビューから始める。"""
    impl, rev = CODE_ENDPOINT[state.implementer], CODE_ENDPOINT[state.reviewer]
    if impl not in state.available or rev not in state.available:
        return Decision(STOP, reason="担当予定の実装担当・レビュー担当の行き先が用意されていません。")
    return Decision(REVIEW, rev, f"実装済みの変更を渡されたので、担当予定のレビュー担当 {label(rev)} から始める。")


def after(state, step, marker, endpoint=None, max_reviews=4):
    """step（endpoint が担当）の返答の印 marker を受けて、次を決める。"""
    impl, rev = CODE_ENDPOINT[state.implementer], CODE_ENDPOINT[state.reviewer]
    if marker == "BLOCKED":
        return Decision(STOP, reason=f"{label(endpoint)}が「進められない」（RELAY: BLOCKED）と返した。人の判断を待つ。")
    if step == PLAN:
        if marker != "PLANNED":
            return Decision(STOP, reason=f"計画の返答の印が想定外（{marker}）。")
        state.plans += 1
        return Decision(IMPLEMENT, impl, f"計画ができたので、担当予定の実装担当 {label(impl)} に渡す。")
    if step in (IMPLEMENT, REVIEW) and marker == "CONSULT":
        if state.consults >= MAX_CONSULTS:
            return Decision(step, endpoint, f"相談の上限（{MAX_CONSULTS} 回）に達したので断り、自分の判断で進めてもらう。")
        chat = other_vendor_chat(state, ENDPOINTS[endpoint][1])
        if not chat:
            return Decision(step, endpoint, "相談先のチャットの AI が用意されていないので断り、自分の判断で進めてもらう。")
        state.consults += 1
        state.asked_by = (step, endpoint)
        return Decision(CONSULT, chat, f"{label(endpoint)}の相談の提案を認め、別の視点として{label(chat)}に聞く。", back_to=step)
    if step == CONSULT:
        if marker != "ANSWERED" or not state.asked_by:
            return Decision(STOP, reason=f"相談の返答の印が想定外（{marker}）。")
        back, asker = state.asked_by
        state.asked_by = None
        return Decision(back, asker, f"{label(endpoint)}の答えを、相談した{label(asker)}に返して続けてもらう。")
    if step in (IMPLEMENT, REVIEW) and marker == "REPLAN":
        chat = other_vendor_chat(state, ENDPOINTS[impl][1])
        if state.plans >= MAX_PLANS or not chat:
            why = f"計画のやり直しの上限（{MAX_PLANS} 回）" if chat else "チャットの AI が用意されていない"
            return Decision(STOP, reason=f"{label(endpoint)}が計画のやり直しを提案したが、{why}ので、人の判断を待つ。")
        return Decision(PLAN, chat, f"{label(endpoint)}の計画のやり直しの提案を認め、{label(chat)}に計画を頼み直す。")
    if step == IMPLEMENT:
        if marker != "READY_FOR_REVIEW":
            return Decision(STOP, reason=f"実装の返答の印が想定外（{marker}）。")
        return Decision(REVIEW, rev, f"実装が終わったので、担当予定のレビュー担当 {label(rev)} が確かめる。")
    if step == REVIEW:
        state.reviews += 1
        if marker == "APPROVED":
            turn = "担当は入れ替えずに" if state.keep_roles else "担当を入れ替えて"
            return Decision(DONE, reason=f"{label(rev)}が承認した。{turn}ラウンドを終える。")
        if marker == "CHANGES_REQUESTED":
            if state.reviews >= max_reviews:
                return Decision(STOP, reason=f"レビューの往復が上限（{max_reviews} 回）に達した。人の判断を待つ。")
            return Decision(IMPLEMENT, impl, f"{label(rev)}が直してほしい点を挙げたので、{label(impl)}に戻す。")
        return Decision(STOP, reason=f"レビューの返答の印が想定外（{marker}）。")
    raise ValueError(f"未対応のステップ：{step}")
