package main

import (
	"ai-org/native/extensions/schedcheck"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type journal struct {
	UnreadableRows int         `json:"unreadable_ledger_rows,omitempty"`
	Unmatched      int         `json:"unmatched_ledger_rows,omitempty"`
	FirstPrevious  []int       `json:"first_previous,omitempty"`
	ScanDay        string      `json:"scan_day,omitempty"`
	ClaudeGaps     int         `json:"claude_gaps,omitempty"`
	CodexGaps      int         `json:"codex_gaps,omitempty"`
	LogIssues      issues      `json:"log_issues,omitempty"`
	LedgerIssues   issues      `json:"ledger_issues,omitempty"`
	Start          string      `json:"start,omitempty"`
	BadLedger      int         `json:"bad_ledger,omitempty"`
	Log            *prefixMark `json:"log,omitempty"`
	Ledger         *prefixMark `json:"ledger,omitempty"`
	Dated          int         `json:"dated_bad_log,omitempty"`
	Unknown        int         `json:"undated_log,omitempty"`

	Source string                 `json:"source"`
	Cache  map[string]observation `json:"cache"`
	Days   []digest               `json:"days"`
}
type digest struct {
	Date         string     `json:"date"`
	Rows         []dailyRow `json:"rows"`
	LegacyBadLog int        `json:"unreadable_log_all_dates"` // Keep old journal checksums readable.
	BadLog       int        `json:"unreadable_log,omitempty"`
	Changed      bool       `json:"changed"`
	Markdown     string     `json:"markdown"`
	Revision     string     `json:"revision"`
	Posted       string     `json:"posted_revision,omitempty"`
	Corrected    bool       `json:"corrected_after_post"`
}

func fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func dailyCommand(args []string, out io.Writer, now time.Time) error {
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("out", "", "dedicated local directory")
	var o options
	o.now = now
	var period bool
	var config, start, day, revision string
	if cmd == "daily" {
		fs.BoolVar(&period, "new-period", false, "freeze all previous days")
		fs.StringVar(&config, "config", "", "turn settings")
		fs.StringVar(&start, "from", "", "first day")
		fs.StringVar(&o.claude, "claude", "", "Claude projects")
		fs.StringVar(&o.codex, "codex", "", "Codex home")
		fs.StringVar(&o.codexTask, "codex-task", "", "automation")
	} else if cmd != "pending" && cmd != "corrections" {
		fs.StringVar(&day, "date", "", "date")
		if cmd == "posted" || cmd == "corrected" {
			fs.StringVar(&revision, "revision", "", "pending revision")
		}
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *dir == "" || fs.NArg() != 0 {
		return errors.New("specify -out and named arguments")
	}
	if cmd == "daily" {
		if err := os.MkdirAll(*dir, 0700); err != nil {
			return err
		}
	}
	lock, err := lockDaily(filepath.Join(*dir, "daily.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	path := filepath.Join(*dir, "daily.json")
	var j journal
	raw, err := os.ReadFile(path)
	if err == nil {
		var envelope struct {
			Journal  journal `json:"journal"`
			Checksum string  `json:"checksum"`
		}
		if json.Unmarshal(raw, &envelope) != nil || envelope.Checksum != fingerprint(envelope.Journal) {
			return errors.New("invalid daily journal")
		}
		j = envelope.Journal
	} else if cmd != "daily" || !os.IsNotExist(err) {
		return err
	}
	if cmd == "daily" {
		if len(j.Days) > 0 && j.Days[len(j.Days)-1].Date >= date(now) {
			return errors.New("clock moved backwards")
		}
		from, e := time.ParseInLocation(time.DateOnly, start, time.Local)
		if e != nil || from.Year() < 1970 || from.After(now) || o.claude == "" && o.codex == "" || (o.codex == "") != (o.codexTask == "") || o.codex != "" && !uuid.MatchString(o.codexTask) {
			return errors.New("invalid daily range or sources")
		}
		c, e := schedcheck.ReadConfig(config)
		if e != nil {
			return e
		}
		for _, root := range []*string{&o.claude, &o.codex} {
			if *root != "" {
				*root, e = filepath.Abs(*root)
				if e != nil {
					return e
				}
			}
		}
		source := fingerprint([]any{"v2", start, c.Folder(), tasks(c), o.claude, o.codex, o.codexTask})
		if period {
			if len(j.Days) > 0 && j.Days[len(j.Days)-1].Date != date(from.AddDate(0, 0, -1)) {
				return errors.New("new period must start immediately after the last saved day")
			}
			j = journal{Days: j.Days}
		} else if j.Source != "" && j.Source != source {
			return errors.New("settings changed: use -new-period with -from immediately after the last saved day")
		}
		j.Source = source
		j.Start = start
		count, e := j.refresh(c, o, from)
		if e != nil {
			return e
		}
		if e = saveJournal(path, j, os.Rename); e != nil {
			return e
		}
		_, e = fmt.Fprintf(out, "集計 %d日、再読込 %dファイル、ログ不正行 日付あり %d・日付不明 %d、台帳不正行 %d、会話不一致の台帳行 %d、会話読取不能の台帳行 %d", len(j.Days), count, j.Dated, j.Unknown, j.BadLedger, j.Unmatched, j.UnreadableRows)
		if e == nil {
			_, e = fmt.Fprintf(out, "、読めなかった範囲 Claude %d・Codex %d", j.ClaudeGaps, j.CodexGaps)
		}
		for _, h := range []struct {
			name string
			m    *prefixMark
		}{{"ログ", j.Log}, {"台帳", j.Ledger}} {
			if e == nil && h.m != nil && h.m.Replaced != "" {
				_, e = fmt.Fprintf(out, "、%s差替 %s（固定末日 %s）", h.name, h.m.Replaced, h.m.Frozen)
			}
		}
		if e == nil {
			_, e = fmt.Fprintln(out)
		}
		return e
	}
	if cmd == "pending" || cmd == "corrections" {
		j.warnings(os.Stderr, now)
	}
	if cmd == "pending" || cmd == "corrections" || cmd == "markdown" {
		if e := j.fresh(now); e != nil {
			return e
		}
	}
	for i := range j.Days {
		d := &j.Days[i]
		if cmd == "pending" || cmd == "corrections" {
			if (cmd == "pending" && d.Changed && d.Posted == "") || (cmd == "corrections" && d.Corrected) {
				if _, err = fmt.Fprintf(out, "%s %s\n%s\n", d.Date, d.Revision, d.Markdown); err != nil {
					return err
				}
			}
			continue
		}
		if d.Date != day {
			continue
		}
		if cmd == "markdown" {
			_, err = fmt.Fprintln(out, d.Markdown)
			return err
		}
		if revision != d.Revision || !(cmd == "posted" && d.Changed && d.Posted == "" || cmd == "corrected" && d.Corrected) {
			return errors.New("not pending or stale revision")
		}
		d.Corrected = false
		d.Posted = revision
		return saveJournal(path, j, os.Rename)
	}
	if cmd == "pending" || cmd == "corrections" {
		return nil
	}
	return errors.New("date not found")
}

func (j journal) fresh(now time.Time) error {
	today := date(now)
	if j.Start > today {
		return errors.New("時計逆行")
	}
	last := "未保存"
	if len(j.Days) > 0 {
		last = j.Days[len(j.Days)-1].Date
		if last >= today {
			return fmt.Errorf("時計逆行、最終集計日 %s", last)
		}
	}
	if j.Start == today {
		return nil
	}
	expected := now.AddDate(0, 0, -1)
	if now.Hour() == 0 && now.Minute() < 20 {
		expected = expected.AddDate(0, 0, -1)
	}
	if last == "未保存" && j.Start == "" {
		return errors.New("最終集計日 未保存、開始日不明")
	}
	if date(expected) < j.Start {
		return nil
	}
	parse := func(x string) time.Time { v, _ := time.Parse(time.DateOnly, x); return v }
	base := parse(last)
	if last == "未保存" {
		base = parse(j.Start).AddDate(0, 0, -1)
	}
	if lag := int(parse(date(expected)).Sub(base).Hours() / 24); lag > 0 {
		return fmt.Errorf("最終集計日 %s、%d日遅れ", last, lag)
	}
	return nil
}

// All days, the cache and receipts share one commit point.
func saveJournal(path string, j journal, replace func(string, string) error) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".daily-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(map[string]any{"journal": j, "checksum": fingerprint(j)})
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return replace(f.Name(), path)
}

func date(t time.Time) string { return t.In(time.Local).Format(time.DateOnly) }

func (j *journal) refresh(c schedcheck.Config, o options, from time.Time) (int, error) {
	logPath := filepath.Join(c.Folder(), "runlog.jsonl")
	var log []schedcheck.Logged
	bad := map[string]int{}
	if o.claude != "" {
		raw, e := j.readHistory(logPath, &j.Log, o.now)
		if e != nil {
			return 0, e
		}
		log, bad, j.Unknown, j.LogIssues = dailyLog(raw, j.LogIssues, o.now)
		j.Dated = 0
		for _, n := range bad {
			j.Dated += n
		}
	}
	names := tasks(c)
	if o.claude == "" {
		names = names[len(names)-1:]
	} else if o.codex == "" {
		names = names[:len(names)-1]
	}
	cache, runs, lost, n, e := j.gather(o, names, from.AddDate(0, 0, -1), c)
	if e != nil {
		return 0, e
	}
	j.ScanDay = date(o.now)
	rows := summaries(names, runs, log, lost, bad)
	// The first comparison uses this period's schedules, even after a switch.
	j.FirstPrevious = make([]int, len(names))
	for i, name := range names {
		if r := rows[dayKey{date(from.AddDate(0, 0, -1)), name}]; r != nil {
			j.FirstPrevious[i] = r.Runs
		}
	}
	saved := map[string]digest{}
	for _, d := range j.Days {
		saved[d.Date] = d
	}
	j.Cache = cache
	previous := j.Days
	j.Days = nil
	cutoff := date(o.now.AddDate(0, 0, -7))

	for _, d := range previous {
		if d.Date < date(from) {
			j.Days = append(j.Days, d)
		}
	}
	for at := from; date(at) < date(o.now); at = at.AddDate(0, 0, 1) {
		old, exists := saved[date(at)]
		if exists && old.Date < cutoff {
			j.Days = append(j.Days, old)
			continue
		}
		d := digest{Date: date(at), BadLog: bad[date(at)]}
		if exists && j.Log != nil && d.Date <= j.Log.Frozen {
			d.BadLog = old.BadLog
		}
		var lines []string
		for i, name := range names {
			key := dayKey{date(at), name}
			row := rows[key]
			if row == nil {
				row = emptyRow(key, i)
				if name == schedcheck.CodexTask || d.BadLog == 0 {
					row.Failed = new(int)
					row.Tokens = new(schedcheck.Tokens)
					row.Weighted = new(float64)
				}
			}
			// Anchor the comparison to the actual published series at the freeze boundary.
			prev := rows[dayKey{date(at.AddDate(0, 0, -1)), name}]
			if at.After(from) {
				prev = &j.Days[len(j.Days)-1].Rows[i]
			}
			if prev != nil && row.WaitLeast != nil {
				row.Changed = row.reviewDue(*prev, j.CodexGaps)
			}
			row.Gaps = j.ClaudeGaps
			history := j.Log
			if name == schedcheck.CodexTask {
				row.Gaps = j.CodexGaps
				history = j.Ledger
			}
			if row.Gaps > 0 {
				row.Unreadable += row.Gaps
				row.Tokens, row.Weighted, row.PerWork, row.Failed = nil, nil, nil, nil
			}
			if exists && history != nil && d.Date <= history.Frozen {
				row = &old.Rows[i]
			}
			d.Rows = append(d.Rows, *row)
			d.Changed = d.Changed || row.Changed
			lines = append(lines, row.line())
		}
		label := d.reviewLabel()
		header := fmt.Sprintf("### %s %s（当日のログ読取不能 %d）", d.Date, label, d.BadLog)
		if len(lines) > 9 {
			lines = append(lines[:8], strings.Join(lines[8:], " ／ "))
		}
		d.Markdown = header + "\n" + strings.Join(lines, "\n")
		d.Revision = fingerprint(d)
		d.Posted = old.Posted
		d.Corrected = d.Posted != "" && d.Posted != d.Revision
		j.Days = append(j.Days, d)
	}
	return n, nil
}

func (r dailyRow) reviewDue(prev dailyRow, codexGaps int) bool {
	if r.Agent == "Codex" && r.Work == 0 && (r.Unreadable > 0 || codexGaps > 0 || prev.Unreadable > 0) {
		return false
	}
	return r.ChangedFrom(prev.DayTotal)
}

// Keep the published wording in the revision hash for earlier dates.
func (d digest) reviewLabel() string {
	if d.Date < "2026-12-30" {
		if d.Changed {
			return "変化あり"
		}
		return "変化なし"
	}
	var work, rate, unreadable bool
	unknown := 0
	for _, r := range d.Rows {
		work = work || r.Work > 0
		rate = rate || (r.Changed && r.Work == 0)
		unknown += r.Unknown
		unreadable = unreadable || r.Unreadable > 0
	}
	var parts []string
	if work {
		parts = append(parts, "作業あり（開始記録、完了は未確認）")
	}
	if rate {
		parts = append(parts, "待機率の変化あり（確認分）")
	}
	if len(parts) == 0 {
		parts = append(parts, "評価条件に該当せず")
	}
	if unknown > 0 {
		parts = append(parts, fmt.Sprintf("結果不明%d回", unknown))
	}
	if unreadable {
		parts = append(parts, "読取不能あり")
	}
	return strings.Join(parts, "・")
}
