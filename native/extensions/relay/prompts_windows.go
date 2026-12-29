package relay

import (
	"ai-org/native/internal/editing"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The requests are those of the Python relay, word for word, except for how an
// agent calls ai-org.

// commits tells whether the relay commits for the named agent.
func (p *Program) keeps(name string) bool { return p.Codex != nil && name == agentNames[codexSide] }

func (p *Program) agent(name string) string { return name + " relay " + p.run }

// TokenFolder is where the token for Codex is kept.
func TokenFolder() string { return filepath.Join(os.TempDir(), "ai-org") }

// token is where an agent keeps its claim. The edit guard of Claude Code only
// looks into the scratchpad of its own conversation, which CLI fills in.
func (p *Program) token(name string) string {
	if name == agentNames[claudeSide] {
		return scratchpadMark + `\ai-org-` + p.Case + ".token"
	}
	return filepath.Join(TokenFolder(), "relay-"+p.run+"-codex.token")
}

func (p *Program) header(name, role, other string, n int) string {
	return fmt.Sprintf("【ai-org 自動中継】実行 %s／ラウンド %d\n", p.run, n) +
		fmt.Sprintf("あなたは %s で、この案件の%sです（相手は %s）。このメッセージは中継プログラムが送っています。\n", name, role, other) +
		fmt.Sprintf("案件ID: %s\n案件フォルダー: %s\n作業フォルダー: %s\n", p.Case, filepath.Join(p.Cases, p.Case), p.Project) +
		"人が案件画面からいつでも止められます。作業の区切りで " +
		fmt.Sprintf("`%s status --case %s` を確認し、", p.Tool(name), p.Case) +
		"停止中なら新しい作業を始めず、最後の行に RELAY: BLOCKED と書いて止まってください。\n" +
		"返答の最後の行には、指定した印（RELAY: で始まる行）を1つだけ書いてください。\n" +
		"作業の途中で別の視点がほしいときは、本文に質問を書き、最後の行を `RELAY: CONSULT` にすると、" +
		"中継がチャットの AI に相談を回します（編集権は持ったままでよい）。依頼そのものが不明確なら `RELAY: REPLAN`。" +
		"どちらも中継の規則が認めたときだけ通ります。\n"
}

// steps are the same for new work and corrections: the claim is returned, by
// the agent or by the commit of the relay, before the review, so nobody writes while the other one reads.
func (p *Program) steps(name, other string) string {
	token := p.token(name)
	begin := fmt.Sprintf("1. 書き込みの前に `%s start --case %s --agent \"%s\" --token-file \"%s\"` を実行する。", p.Tool(name), p.Case, p.agent(name), token) +
		"止められたら書き込まず、BLOCKED で理由を書く。\n"
	commit := fmt.Sprintf("3. コミットは、git と同じコマンドの中で環境変数 AI_ORG_TOKEN_FILE を \"%s\" に設定して行う。push はしない。\n", token)
	swap := "承認されたら、中継が実装とレビューの担当を入れ替える。"
	if p.KeepRoles {
		swap = "承認されても、担当は入れ替えない。"
	}
	finish := fmt.Sprintf("5. `%s --token-file \"%s\"` で編集権を返す。", p.Finish(name), token) + swap
	if p.keeps(name) {
		begin = fmt.Sprintf("1. 編集権は、中継があなたのために「%s」の名前で取得済み。ai-org の start と finish は実行しない（この手順を案件の AGENTS.md より優先する）。書き込みの前に `%s status --case %s` を実行し、", p.agent(name), p.Tool(name), p.Case) +
			"状態が active で、保持者がこの名前であることを確かめる。違えば書き込まず、BLOCKED で理由を書く。\n"
		commit = "3. コミットと push はしない（この環境では .git に書けない）。変更は未コミットのまま残す。レビューの前に中継がすべてコミットするので、不要なファイルは残さない。\n"
		finish = "5. 編集権は、この返答の後に中継がコミットしてから返す。" + swap
	}
	return "## 手順\n" + begin +
		"2. 案件の AGENTS.md・STATUS.md と作業フォルダーの AGENTS.md（あれば）に従って作業し、検証する。\n" +
		commit +
		"4. 案件の STATUS.md（とリポジトリの記録があればそれも）の冒頭の「更新」行を今日にし、今回の変更・検証の結果と" +
		fmt.Sprintf("「%s のレビュー待ち（中継 %s）」を書く。\n", other, p.run) +
		finish +
		"直す点があれば、もう一度依頼が届く。\n" +
		"6. 返答に、変更の要約・コミットID・検証の結果を書く。最後の行は、レビューに回せるなら " +
		"`RELAY: READY_FOR_REVIEW`、進められないなら `RELAY: BLOCKED`。\n"
}

func fromRelay(note string) string {
	if note == "" {
		return ""
	}
	return "\n## 中継から\n" + note + "\n"
}

func (p *Program) implementPrompt(plan editing.Plan, n int, task, previous, note string) string {
	text := ""
	if previous != "" {
		text = fmt.Sprintf("\n## 前のラウンド\n%s（中継 %s）。STATUS.md の「レビュー待ち」の記載は、承認済みに直してから進める。\n", previous, p.run)
	}
	return p.header(plan.Implementer, "実装担当", plan.Reviewer, n) + text + fromRelay(note) + "\n## 依頼\n" + task + "\n\n" + p.steps(plan.Implementer, plan.Reviewer)
}

func (p *Program) fixPrompt(plan editing.Plan, n int, review, note string) string {
	return p.header(plan.Implementer, "実装担当", plan.Reviewer, n) +
		fmt.Sprintf("\n## %s のレビュー（指摘）\n<<<\n%s\n>>>\n%s\n", plan.Reviewer, review, fromRelay(note)) +
		"重大な指摘を直し、同じ種類の穴がほかにないかも自分で確かめて一緒に直す。直さない指摘は理由を書く。\n\n" + p.steps(plan.Implementer, plan.Reviewer)
}

// Every round reads everything again, so one review names all it can find.
const reviewAll = "【1回で出し切る】見つけた時点で止めず、対象の全体を最後まで確かめ、重大な指摘を件数の上限なしで1回に全部挙げる。" +
	"1件見つけたら同じ種類の穴をほかの場所と入力でも探し、種類ごとにまとめる。" +
	"指摘ごとに、場所・再現例・直す方向・実際に起こりうるか（実運用／記録の破損時だけ／作為的な入力だけ）を書く。" +
	"最後に、確かめた観点と、確かめていないものを書く。"

// Only a relay that begins with the review says these. Each of its requests
// goes to a new conversation, so what came before is told again.
const (
	countRule = "返答の最後の行（RELAY: の行）の直前に、`指摘の件数: <数>` とだけ書いた行を置く（直してほしい指摘の数。なければ 0）。"
	recheck   = "前回の指摘が解消したかを1件ずつ判定し、そのうえで変更の全体も確かめる。"
)

// context adds to note what a new conversation has to know.
func (p *Program) context(step, review, note string, renewed bool) string {
	var notes []string
	if note != "" {
		notes = append(notes, note)
	}
	if renewed && review != "" {
		notes = append(notes, fmt.Sprintf("はじめの実装の報告（変更は `git diff %s..HEAD`）：\n<<<\n%s\n>>>", p.Base, p.Report))
		if step == "review" {
			notes = append(notes, "前回の指摘：\n<<<\n"+review+"\n>>>\n"+recheck)
		}
	}
	if step == "review" {
		notes = append(notes, countRule)
	}
	return strings.Join(notes, "\n")
}

func (p *Program) reviewPrompt(plan editing.Plan, n int, report, base, note string) string {
	return p.header(plan.Reviewer, "レビュー担当", plan.Implementer, n) +
		fmt.Sprintf("\n## %s（実装担当）の報告\n<<<\n%s\n>>>\n%s\n## レビューの方法\n", plan.Implementer, report, fromRelay(note)) +
		fmt.Sprintf("作業フォルダーの変更（`git diff %s..HEAD` と、未コミットの変更）を読み取りだけで確かめる。", base) +
		"ファイルの変更・コミット・ai-org の start はしない。正しさ・テスト・案件の指示（AGENTS.md）に照らし、" +
		"重大な問題は場所と理由を具体的に書く。\n" + reviewAll + "\n最後の行は、重大な問題がなければ " +
		"`RELAY: APPROVED`、直してほしい点があれば `RELAY: CHANGES_REQUESTED`。\n"
}
