package progress

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func span(d time.Duration) string {
	m := int(max(0, d) / time.Minute)
	if m < 60 {
		return fmt.Sprintf("%d分", m)
	}
	if m < 48*60 {
		return fmt.Sprintf("%d時間%d分", m/60, m%60)
	}
	return fmt.Sprintf("%d日", m/60/24)
}

func amount(n float64) string {
	switch {
	case n >= 1e8:
		return fmt.Sprintf("%.1f億", n/1e8)
	case n >= 1e6:
		return fmt.Sprintf("%.0f万", n/1e4)
	case n >= 1e4:
		return fmt.Sprintf("%.1f万", n/1e4)
	}
	return fmt.Sprintf("%.0f", n)
}

func agentName(s string) string {
	switch s {
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	}
	return s
}

func (s Sum) text() string {
	return fmt.Sprintf("換算 %s（呼出し%d回、読込み %s、書込み %s、入力 %s、出力 %s）", amount(s.Weighted), s.Calls, amount(float64(s.CacheRead)), amount(float64(s.CacheWrite)), amount(float64(s.Input)), amount(float64(s.Output)))
}

func (r Report) caseName(id string) string {
	if id == "" {
		return "案件不明"
	}
	if t := r.Titles[id]; t != "" {
		return short(t, 45)
	}
	return "名前を確認できない案件"
}

func (w Work) name() string {
	if w.Item == "" || !w.Listed && !numbered.MatchString(w.Item) {
		return short(w.Title, 60)
	}
	return short(w.Item+" "+w.Title, 60)
}

// Text is the same for the command and the screen. all shows every entry.
func (r Report) Text(all bool) string {
	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	limit := func(n, few int) int {
		if all {
			return n
		}
		return min(n, few)
	}
	rest := func(n, shown int) {
		if n > shown {
			p("・ほか%d件（ai-org progress --all で全件）", n-shown)
		}
	}
	p("全体の進捗　%s 時点", r.Now.In(time.Local).Format("1/2 15:04"))
	if r.View.Stopped {
		p("【停止中】自動運転の全体、または親案件が停止・保留になっています。再開してよいときは、AIに再開を頼んでください。")
	}
	p("\n■ 実行中（%d件）", len(r.View.Working))
	for _, w := range r.View.Working {
		p("・%s", w.name())
		stage := r.Stages[w.Case]
		if stage == "" {
			stage = "不明"
		}
		p("  担当 %s　段階 %s", short(w.Agent, 40), stage)
		start, last := "開始は不明", "最後の連絡は不明"
		if !w.Start.IsZero() {
			start = fmt.Sprintf("%s 開始（%s経過）", w.Start.In(time.Local).Format("1/2 15:04"), span(r.Now.Sub(w.Start)))
		}
		if !w.Last.IsZero() {
			last = fmt.Sprintf("最後の連絡 %s前", span(r.Now.Sub(w.Last)))
		}
		p("  %s　%s", start, last)
		if !w.Listed {
			p("  AIが残した作業開始の記録から表示しています。途中で止まると、作業していなくても残ることがあります。")
		}
		if w.Late {
			p("  【要確認】30分以上、連絡を確認できません。止まっている可能性があります。")
		}
	}
	if len(r.View.Working) == 0 {
		p("なし")
	}
	section := func(title string, rows []Row, few int, note bool) {
		p("\n■ %s（%d件）", title, len(rows))
		n := limit(len(rows), few)
		for _, row := range rows[:n] {
			name := row.Item + " " + row.Title
			if row.Item == row.Case { // Not in the order list.
				name = row.Title
			}
			p("・%s", short(name, 60))
			if note && row.Next != "" {
				width := 90
				if all {
					width = 300
				}
				p("  %s", short(row.Next, width))
			}
		}
		if len(rows) == 0 {
			p("なし")
		}
		rest(len(rows), n)
	}
	section("あなたの操作・判断待ち", r.View.User, 10, true)
	section("保留", r.View.Held, 10, true)
	section("自動運転に発注済み", r.View.Ordered, 5, false)
	section("次に進むもの", r.View.Ready, 5, all)
	section("ほかの完了待ち", r.View.Waiting, 5, all)
	p("\n■ 最近終わった作業")
	for _, d := range r.View.Recent {
		p("・%s %s", d.End.In(time.Local).Format("1/2 15:04"), short(d.Summary, 100))
	}
	if len(r.View.Recent) == 0 {
		p("なし")
	}
	p("\n■ Phaseごとの完了（番号の付いた案件の記録から。開発完了を含み、中止と Phase 5 への移管を除く）")
	for _, x := range r.Phases {
		p("・%s　%d/%d件", x.Name, x.Done, x.Total)
	}
	if len(r.Phases) == 0 {
		p("なし")
	}
	p("\n■ 利用枠（最後の記録）")
	for _, q := range r.Quotas {
		if !q.Known {
			p("・%s　不明（使える記録がありません）", q.Agent)
			continue
		}
		p("・%s %s　使用 %d%%　%s の記録、%s にリセット", q.Agent, q.Window, q.Percent, q.Read.In(time.Local).Format("1/2 15:04"), q.Reset.In(time.Local).Format("1/2 15:04"))
	}
	r.tokens(p, limit, rest)
	if len(r.Missing) > 0 {
		p("\n※ 読めなかった記録：%s", strings.Join(r.Missing, "、"))
	}
	return b.String()
}

func (r Report) tokens(p func(string, ...any), limit func(int, int) int, rest func(int, int)) {
	p("\n■ トークン（直近%d日）", tokenDays)
	p("換算は比較用の推定値（読込み×0.1＋書込み×2＋入力＋出力×5）で、公式の利用枠の計算ではありません。")
	if len(r.Tokens.Days) == 0 {
		p("記録なし")
		return
	}
	p("\n日ごと")
	before := map[string]float64{}
	yesterday := map[string]string{}
	today := r.Now.In(time.Local).Format("2006-01-02")
	var days []string
	for _, d := range r.Tokens.Days {
		label := strings.ReplaceAll(strings.TrimPrefix(d.Day[5:], "0"), "-0", "/")
		label = strings.ReplaceAll(label, "-", "/")
		line := fmt.Sprintf("・%s %s　%s", label, agentName(d.Agent), d.Sum.text())
		t, _ := time.Parse("2006-01-02", d.Day)
		if d.Day == today {
			line += "　今日は途中"
		} else if yesterday[d.Agent] == t.AddDate(0, 0, -1).Format("2006-01-02") && before[d.Agent] > 0 {
			line += fmt.Sprintf("　前日比 %+.0f%%", (d.Sum.Weighted/before[d.Agent]-1)*100)
		}
		before[d.Agent], yesterday[d.Agent] = d.Sum.Weighted, d.Day
		if d.Sessions == 0 {
			line += "\n  この日に始めた会話はなし"
		} else {
			line += fmt.Sprintf("\n  始めた会話%d回、開始時の固定費 平均 %s", d.Sessions, amount(d.FirstAverage))
		}
		if d.Unused > 0 {
			line += fmt.Sprintf("、成果のなかった回（推定）%d回・換算 %s", d.Unused, amount(d.UnusedSum.Weighted))
		}
		days = append(days, line)
	}
	slices.Reverse(days)
	n := limit(len(days), 6)
	p("%s", strings.Join(days[:n], "\n"))
	rest(len(days), n)
	p("\n案件ごと（作業フォルダーと実行ログの時刻から対応づけた推定）")
	n = limit(len(r.Tokens.Cases), 6)
	for _, c := range r.Tokens.Cases[:n] {
		p("・%s　会話%d回\n  %s", r.caseName(c.Case), c.Sessions, c.Sum.text())
	}
	rest(len(r.Tokens.Cases), n)
	p("\n会話ごと（新しい順）")
	list := slices.Clone(r.Tokens.Sessions)
	slices.Reverse(list)
	n = limit(len(list), 6)
	for _, s := range list[:n] {
		p("・%s %s　%s\n  %s、開始時 %s", s.Start.In(time.Local).Format("1/2 15:04"), agentName(s.Agent), r.caseName(s.Case), s.Sum.text(), amount(float64(s.First)))
	}
	rest(len(list), n)
}
