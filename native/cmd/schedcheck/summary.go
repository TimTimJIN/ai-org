package main

import (
	"ai-org/native/extensions/schedcheck"
	"fmt"
	"time"
)

type dailyRow struct {
	schedcheck.DayTotal
	Task       int                `json:"schedule_number"`
	Wait       int                `json:"wait"`
	Hold       int                `json:"hold"`
	Overlaps   int                `json:"overlaps"`
	Failed     *int               `json:"failed"`
	Gaps       int                `json:"gaps,omitempty"`
	Unreadable int                `json:"unreadable"`
	Items      []itemCount        `json:"items"`
	Tokens     *schedcheck.Tokens `json:"tokens"`
	Weighted   *float64           `json:"weighted"`
}
type itemCount struct {
	ID       string `json:"item_key"`
	Runs     int    `json:"runs"`
	Overlaps int    `json:"overlaps"`
	Failed   *int   `json:"failed"`
}

func emptyRow(k dayKey, i int) *dailyRow {
	r := &dailyRow{Task: i + 1}
	r.Agent = "Claude Code"
	if k.task == schedcheck.CodexTask {
		r.Agent = "Codex"
		r.Task = 1
	}
	r.Day = k.day
	return r
}

func summaries(names []string, runs []schedcheck.Session, log []schedcheck.Logged, lost map[dayKey]int, bad map[string]int) map[dayKey]*dailyRow {
	rows := map[dayKey]*dailyRow{}
	byTask := map[string][]schedcheck.Session{}
	missing := map[dayKey]bool{}
	// The log does not identify a schedule. Do not attribute a shared item twice.
	owners := map[dayKey]string{}
	logged := map[dayKey]int{}
	for _, l := range log {
		if l.Summary != "" {
			logged[dayKey{date(l.Start), l.Item}]++
		}
	}
	for _, s := range runs {
		byTask[s.Task] = append(byTask[s.Task], s)
		if s.Tokens == (schedcheck.Tokens{}) {
			missing[dayKey{date(s.At), s.Task}] = true
		}
		if s.Task != schedcheck.CodexTask && s.Item != "" {
			k := dayKey{date(s.At), s.Item}
			if owners[k] != "" && owners[k] != s.Task {
				owners[k] = "?"
			} else {
				owners[k] = s.Task
			}
		}
	}
	for i, name := range names {
		get := func(day string) *dailyRow {
			k := dayKey{day, name}
			if rows[k] == nil {
				rows[k] = emptyRow(k, i)
			}
			return rows[k]
		}
		d := schedcheck.Summarize(byTask[name], log, time.Local)
		for _, t := range d.Days {
			r := get(t.Day)
			r.DayTotal = t
			at, _ := time.ParseInLocation(time.DateOnly, t.Day, time.Local)
			if rows[dayKey{date(at.AddDate(0, 0, -1)), name}] == nil {
				r.Changed = t.Work > 0
			}
			k := dayKey{t.Day, name}
			if !missing[k] && lost[k] == 0 {
				r.Tokens = &t.Tokens
				r.Weighted = &t.Weighted
			} else {
				r.PerWork = nil
			}
			if name != schedcheck.CodexTask && bad[t.Day] == 0 {
				r.Failed = new(int)
			}
		}
		for _, g := range d.Outcomes {
			r := get(g.Day)
			switch g.Name {
			case schedcheck.Wait:
				r.Wait = g.Runs
			case schedcheck.Hold:
				r.Hold = g.Runs
			}
		}
		for _, g := range d.Items {
			r := get(g.Day)
			r.Overlaps += g.Overlaps
			k := dayKey{g.Day, g.Name}
			var failed *int
			if bad[g.Day] == 0 && owners[k] == name && logged[k] == g.Runs {
				failed = &g.Failed
				if r.Failed != nil {
					*r.Failed += g.Failed
				}
			} else {
				r.Failed = nil
			}
			r.Items = append(r.Items, itemCount{g.Name, g.Runs, g.Overlaps, failed})
		}
		for k, n := range lost {
			if k.task == name && n > 0 {
				get(k.day).Unreadable = n
			}
		}
	}
	return rows
}

func (r dailyRow) line() string {
	rate, failed, tokens := "不明", "不明", "不明"
	if r.WaitLeast != nil {
		rate = fmt.Sprintf("%.1f〜%.1f%%", 100**r.WaitLeast, 100**r.WaitMost)
	}
	if r.Failed != nil {
		failed = fmt.Sprint(*r.Failed)
	}
	if t := r.Tokens; t != nil {
		tokens = fmt.Sprintf("%d/%d/%d/%d 換算%.1f", t.CacheRead, t.CacheWrite, t.Input, t.Output, *r.Weighted)
	}
	runs := fmt.Sprint(r.Runs)
	if r.Gaps > 0 {
		runs = "確認分" + runs
	}
	return fmt.Sprintf("- %s #%d %s回 作業%d 待機%d 停止%d 不明%d 待機率%s 案件%d 重複%d 失敗%s 読取不能%d 読/作/入/出 %s", r.Agent, r.Task, runs, r.Work, r.Wait, r.Hold, r.Unknown, rate, len(r.Items), r.Overlaps, failed, r.Unreadable, tokens)
}
