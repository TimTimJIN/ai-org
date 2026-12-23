package main

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"
)

//go:embed dashboard.html
var layout string

type entry struct{ Name, State, Tone string }
type overview struct {
	Date, Watch, Tone, Rate, Wait, Work, Rest, Version, Next            string
	Accepted, Total, Missing, Ahead, Behind, Local, Older, Failed, Open int
	Rows                                                                []entry
}

var names = map[string]string{
	"P1-73": "実績計測", "P1-74": "次の作業への移行", "P1-75": "稼働監視と通知", "P1-76": "中断後の再開", "P1-77": "完了判定と受入", "P1-78": "作業分割と優先順", "P1-79": "差分テスト", "P1-80": "試験の並列化と再利用", "P1-81": "利用量と費用", "P1-82": "チャット間の引継ぎ", "P1-83": "レビューの集約", "P1-84": "Notionとの同期", "P1-85": "進捗画面", "P1-86": "公開と使用版の管理", "P1-87": "自動推進の形式検証", "P1-88": "障害復旧試験", "P1-89": "12時間・24時間の連続試験", "P1-90": "日報と予実分析", "P1-91": "品質と保守性", "P1-92": "Python依存の撤廃",
}
var stages = map[string]string{"criteria": "条件確認中", "implement": "実装待ち", "test": "試験待ち", "review": "レビュー待ち", "release_pending": "反映待ち", "acceptance_pending": "受入待ち", "accepted": "受入済み", "blocked": "保留", "testing": "試験中", "inspect_test": "試験結果を確認", "retry_wait": "再試行待ち", "measuring": "計測中", "unverified_commit": "変更履歴を確認"}

func summarize(r report) overview {
	m := r.Runs
	mins := func(v float64) string { return fmt.Sprintf("%.1f 分", v/60) }
	o := overview{Date: r.AsOf.Format("2006年1月2日 15:04:05 MST"), Watch: "監視を確認", Tone: "alert", Rate: "未計測", Wait: mins(m.IdleSeconds), Work: mins(m.WorkSeconds), Rest: mins(m.SuspendedSeconds), Failed: m.Failed, Open: m.Open, Version: r.Release.InstalledTag, Ahead: r.Release.Tracking.Ahead, Behind: r.Release.Tracking.Behind, Local: r.Release.Installed.Ahead, Older: r.Release.Installed.Behind, Next: "次の工程は未確定"}
	switch r.Monitor {
	case "healthy":
		o.Watch = "監視正常"
		o.Tone = "ok"
	case "testing":
		o.Watch = "試験中"
		o.Tone = "info"
	case "paused":
		o.Watch = "監視停止中"
	case "stale_or_clock_error":
		o.Watch = "監視記録の遅れ・時刻を確認"
	}
	if m.Utilization != nil {
		o.Rate = fmt.Sprintf("%.1f%%", 100*(*m.Utilization))
	}
	var ids []string
	for id := range r.Evidence {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		a := r.Evidence[id]
		name := names[id]
		if name == "" {
			name = "その他の案件"
		}
		state := stages[a.Stage]
		tone := "info"
		switch {
		case len(a.Missing) > 0:
			o.Missing++
			state = "記録を確認"
			tone = "alert"
		case state == "":
			state = "状態を確認"
			tone = "alert"
		case r.Handoff.Deferred[id] == "dependency":
			state = "先行案件待ち"
			tone = "wait"
		case a.Stage == "accepted":
			o.Accepted++
			tone = "ok"
		case a.Stage == "blocked" || a.Stage == "inspect_test" || a.Stage == "unverified_commit":
			tone = "alert"
		case strings.HasSuffix(a.Stage, "pending") || a.Stage == "review" || a.Stage == "retry_wait":
			tone = "wait"
		}
		o.Rows = append(o.Rows, entry{name, state, tone})
	}
	o.Total = len(o.Rows)
	if r.Handoff.State == "ready" && len(r.Handoff.Steps) > 0 {
		s := r.Handoff.Steps[0]
		if name := names[s.ID]; name != "" && len(s.Actions) > 0 {
			action := map[string]string{"gemini": "Geminiの確認", "claude": "Claude Codeの確認", "tests": "試験", "criteria": "条件確認", "implement": "実装"}[s.Actions[0]]
			if action == "" {
				action = "記録の確認"
			}
			o.Next = name + " ・ " + action
		}
	}
	if r.Handoff.State == "accepted" && o.Total > 0 && o.Total == o.Accepted {
		o.Next = "全件受入済み"
	}
	if r.Handoff.State == "reconcile" {
		o.Next = "中断した処理の結果を確認"
	}
	if r.Handoff.State == "blocked" {
		o.Next = "保留中のため新規着手なし"
	}
	if o.Tone == "alert" {
		o.Next = "新規着手前に監視状態を確認"
	}
	return o
}
func dashboard(w io.Writer, r report) error {
	t, err := template.New("overview").Parse(layout)
	if err != nil {
		return err
	}
	return t.Execute(w, summarize(r))
}
