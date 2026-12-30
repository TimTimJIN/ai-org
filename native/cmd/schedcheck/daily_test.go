package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDailyLifecycle(t *testing.T) {
	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.Local)
	root := t.TempDir()
	out := filepath.Join(root, "out")
	cfg := filepath.Join(root, "config")
	src := filepath.Join(root, "projects")
	c := schedcheck.Config{Data: root, Local: root, RootCase: id, ChildCase: id, CodexHold: target, Thread: target}
	if e := json.Unmarshal([]byte(`{"schedules":[{"name":"first","cron":"* * * * *"}]}`), &c); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(c)
	put(t, cfg, string(raw), now)
	log := filepath.Join(c.Folder(), "runlog.jsonl")
	put(t, log, `{"start":"2026-12-26 23:59","item":"private-name","summary":"失敗 test"}`, now)
	write := func(name string, at time.Time, result string) {
		put(t, filepath.Join(src, name+".jsonl"), claudeLog(name, at, result), at)
	}
	start := time.Date(2026, 12, 27, 0, 0, 0, 0, time.Local)
	write("private-session", start.Add(-time.Second), `GO {"item":"private-name"}`)
	write("s2", start, "PAUSE x")
	write("today", start.AddDate(0, 0, 3), `GO {"item":"today"}`)
	args := []string{"daily", "-out", out, "-config", cfg, "-from", "2026-12-26", "-claude", src}
	call := func(a ...string) string {
		t.Helper()
		var b bytes.Buffer
		if e := dailyCommand(a, &b, now); e != nil {
			t.Fatal(e)
		}
		return b.String()
	}
	path := filepath.Join(out, "daily.json")
	read := func() []digest {
		t.Helper()
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(string(b), "private-") || strings.Contains(string(b), "projects") {
			t.Fatal("private data")
		}
		var state struct{ Journal journal }
		if e = json.Unmarshal(b, &state); e != nil {
			t.Fatal(e)
		}
		return state.Journal.Days
	}
	end := now
	now = start.Add(time.Hour)
	call(args...)
	days := read()
	if len(days) != 1 || days[0].Rows[0].Work != 1 || days[0].Rows[0].Failed == nil || *days[0].Rows[0].Failed != 1 {
		t.Fatal(days)
	}
	now = end
	if !strings.Contains(call(args...), "再読込 0") {
		t.Fatal("cache miss")
	}
	days = read()
	if len(days) != 4 || days[1].Rows[0].Hold != 1 || !days[1].Changed || days[2].Changed || days[3].Date != "2026-12-29" {
		t.Fatal(days)
	}
	pending := []string{"pending", "-out", out}
	if strings.Contains(call(pending...), "2026-12-29") {
		t.Fatal("empty day pending")
	}
	mark := []string{"posted", "-out", out, "-date", days[0].Date, "-revision", days[0].Revision}
	call(mark...)
	if dailyCommand(mark, io.Discard, now) == nil {
		t.Fatal("double post")
	}
	write("late", start.Add(-time.Minute), "PAUSE x")
	put(t, filepath.Join(src, "broken.jsonl"), "{", start.AddDate(0, 0, 2))
	call(args...)
	days = read()
	if !days[0].Corrected || strings.Contains(call(pending...), days[0].Date) || days[3].Rows[0].Unreadable != 1 {
		t.Fatal(days)
	}
	if !strings.Contains(call("markdown", "-out", out, "-date", days[3].Date), "変化なし") {
		t.Fatal("missing label")
	}
	old := filepath.Join(src, "private-session.jsonl")
	if e := os.Rename(old, old+".zst"); e != nil {
		t.Fatal(e)
	}
	call(args...)
	r := read()[0].Rows[0]
	if r.Work != 1 || r.Unreadable != 0 || r.Tokens == nil || read()[0].Revision != days[0].Revision {
		t.Fatal(r)
	}
	if dailyCommand(args, io.Discard, start) == nil {
		t.Fatal("clock rollback")
	}
	before, _ := os.ReadFile(path)
	if e := os.Remove(log); e != nil {
		t.Fatal(e)
	}
	if dailyCommand(args, io.Discard, now) == nil {
		t.Fatal("missing log")
	}
	if e := saveJournal(path, journal{}, func(string, string) error { return errors.New("interrupted") }); e == nil {
		t.Fatal("replace")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("lost previous journal")
	}
	lock, e := lockDaily(filepath.Join(out, "daily.lock"))
	if e != nil {
		t.Fatal(e)
	}
	defer lock.Close()
	if dailyCommand(pending, io.Discard, now) == nil {
		t.Fatal("lock bypassed")
	}
}

func TestDailyUnknownAndOverlap(t *testing.T) {
	at := time.Date(2026, 12, 25, 23, 59, 0, 0, time.Local)
	a := schedcheck.Session{Actual: schedcheck.Actual{At: at, Task: "first", Item: "x", Outcome: schedcheck.Go}, End: at.Add(5 * time.Minute)}
	b := a
	b.At = at.Add(time.Minute)
	u := schedcheck.Session{Actual: schedcheck.Actual{At: b.At, Task: "first"}}
	rows := summaries([]string{"first"}, []schedcheck.Session{a, b, u}, nil, nil, nil)
	r := rows[dayKey{date(b.At), "first"}]
	if r.Runs != 2 || r.Unknown != 1 || r.Overlaps != 1 || r.Wait != 0 || *r.WaitLeast != 0 || *r.WaitMost != 0.5 || r.Failed != nil || r.Tokens != nil {
		t.Fatal(r)
	}
}

func TestCodexReviewDue(t *testing.T) {
	row := func(work, unknown, bad int) dailyRow {
		lo, hi := float64(100-work-unknown)/100, float64(100-work)/100
		return dailyRow{DayTotal: schedcheck.DayTotal{Agent: "Codex", Runs: 100, Work: work, Unknown: unknown, WaitLeast: &lo, WaitMost: &hi}, Unreadable: bad}
	}
	prev := row(10, 0, 0)
	for _, tc := range []struct {
		name             string
		today, yesterday dailyRow
		gaps             int
		want             bool
	}{
		{"exactly five points", row(0, 5, 0), prev, 0, true},
		{"four points", row(0, 6, 0), prev, 0, false},
		{"above five", row(0, 4, 0), prev, 0, true},
		{"overlap", row(0, 12, 0), prev, 0, false},
		{"today unreadable", row(0, 0, 1), prev, 0, false},
		{"yesterday unreadable", row(0, 0, 0), row(10, 0, 1), 0, false},
		{"scan gap", row(0, 0, 0), prev, 1, false},
		{"work despite gap", row(1, 99, 1), prev, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.today.reviewDue(tc.yesterday, tc.gaps); got != tc.want {
				t.Fatalf("reviewDue=%v", got)
			}
		})
	}
}

func TestReviewReasonsAndLedgerWarnings(t *testing.T) {
	d := digest{Date: "2026-12-30", Changed: true, Rows: []dailyRow{{DayTotal: schedcheck.DayTotal{Work: 1, Unknown: 9, Changed: true}}}}
	if got := d.reviewLabel(); !strings.Contains(got, "作業あり（開始記録、完了は未確認）") || !strings.Contains(got, "結果不明9回") || strings.Contains(got, "変化あり") {
		t.Fatal(got)
	}
	d.Rows = append(d.Rows, dailyRow{DayTotal: schedcheck.DayTotal{Changed: true}})
	if got := d.reviewLabel(); !strings.Contains(got, "待機率の変化あり") || !strings.Contains(got, "作業あり") {
		t.Fatal(got)
	}
	d.Date = "2026-12-29"
	if got := d.reviewLabel(); got != "変化あり" {
		t.Fatal(got)
	}
	var b bytes.Buffer
	j := journal{ScanDay: d.Date, Unmatched: 2, UnreadableRows: 3}
	j.warnings(&b, time.Now())
	if !strings.Contains(b.String(), "台帳行 会話不一致 2・会話読取不能 3") {
		t.Fatal(b.String())
	}
}
