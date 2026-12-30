package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLedgerUpgrade(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local)
	at := now.AddDate(0, 0, -1)
	c := schedcheck.Config{Data: root, Local: root, RootCase: id, ChildCase: id, CodexHold: target, Thread: target}
	if err := json.Unmarshal([]byte(`{"schedules":[{"name":"first","cron":"* * * * *"}]}`), &c); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(root, "config")
	raw, _ := json.Marshal(c)
	put(t, cfg, string(raw), now)
	home := filepath.Join(root, "codex")
	out := filepath.Join(root, "out")
	path := filepath.Join(out, "daily.json")
	ledger := filepath.Join(filepath.Dir(c.Folder()), "phase2-codex-runs.jsonl")
	legacy := fmt.Sprintf(`{"model":"Codex","event":"start","at":%q,"item":"old"}`+"\n", at.AddDate(0, 0, -1).Format(time.RFC3339))
	put(t, ledger, legacy, at)
	put(t, filepath.Join(home, "sessions", "old.jsonl"), codexLog("old", target, at.AddDate(0, 0, -1)), at)
	put(t, filepath.Join(home, "sessions", "run-"+other+".jsonl"), codexLog(other, target, at), at)
	args := []string{"daily", "-out", out, "-config", cfg, "-from", date(at.AddDate(0, 0, -1)), "-codex", home, "-codex-task", target}
	read := func() journal {
		var b bytes.Buffer
		if err := dailyCommand(args, &b, now); err != nil {
			t.Fatal(err)
		}
		data, e := os.ReadFile(path)
		var j struct{ Journal journal }
		if e != nil || json.Unmarshal(data, &j) != nil || bytes.Contains(data, []byte(other)) {
			t.Fatal("journal")
		}
		return j.Journal
	}
	j := read()
	if j.Days[0].Rows[0].Work != 1 {
		t.Fatal("legacy")
	}
	for k, v := range j.Cache {
		v.Run.Session = ""
		v.Version = "3:" + strings.SplitN(v.Version, ":", 2)[1]
		j.Cache[k] = v
	}
	if err := saveJournal(path, j, os.Rename); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"model":"Codex","event":"wait","session_id":%q,"at":%q,"case":%q,"reason":"busy"}`+"\n", other, at.Format(time.RFC3339), id)
	put(t, ledger, legacy+line, at)
	next := read()
	if next.Source != j.Source || next.Days[0].Revision != j.Days[0].Revision || next.Days[1].Rows[0].Wait != 1 {
		t.Fatal("upgrade lost wait or changed history")
	}
	put(t, ledger, legacy+line+line, at)
	if read().Days[1].Rows[0].Unknown != 1 {
		t.Fatal("duplicate")
	}
}

func TestRecordAndReport(t *testing.T) {
	now := time.Now()
	at := now.Add(-4*time.Hour - 5*time.Minute + 10*time.Second)
	c, o := world(t, now)
	c.CodexHold, c.Thread = target, target
	if err := json.Unmarshal([]byte(`{"schedules":[{"name":"first","cron":"* * * * *"}]}`), &c); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(o.codex, "config")
	raw, _ := json.Marshal(c)
	put(t, cfg, string(raw), at)
	path := filepath.Join(filepath.Dir(c.Folder()), ledgerName)
	legacy := fmt.Sprintf(`{"model":"Codex","event":"start","item":"old","at":%q}`+"\n", at.Add(-time.Hour).Format(time.RFC3339))
	put(t, path, legacy, at)
	session := filepath.Join(o.codex, "sessions", "run-"+other+".jsonl")
	put(t, session, codexLog(other, target, at), at)
	put(t, filepath.Join(o.codex, "sessions", "parallel.jsonl"), codexLog(target, target, at), at)
	t.Setenv("CODEX_THREAD_ID", other)
	t.Setenv("CODEX_SESSION_ID", other)
	call := func(ok bool, args ...string) {
		t.Helper()
		before, _ := os.ReadFile(path)
		err := record(append([]string{"-config", cfg, "-codex", o.codex, "-codex-task", target, "-case", id, "-event"}, args...), at)
		after, _ := os.ReadFile(path)
		if (err == nil) != ok || !ok && !bytes.Equal(before, after) || ok && !bytes.HasPrefix(after, before) {
			t.Fatalf("%v: %v", args, err)
		}
	}
	t.Setenv("CODEX_THREAD_ID", target)
	call(false, "wait", "-reason", "busy")
	t.Setenv("CODEX_THREAD_ID", other)
	call(false, "wait", "-reason", "private text")
	call(false, "end", "-item", "P2")
	lock, err := lockDaily(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	call(false, "stop")
	lock.Close()
	for _, tail := range []string{"{", "{}\n", strings.TrimSpace(legacy), "{\n"} {
		put(t, path, legacy+tail, at)
		call(false, "stop")
	}
	put(t, path, legacy, at)
	call(true, "start", "-item", "P2")
	call(false, "start", "-item", "P2")
	call(false, "wait", "-reason", "busy")
	call(false, "end", "-item", "P3")
	call(true, "end", "-item", "P2")
	call(false, "end", "-item", "P2")
	check := func(work, unknown int) {
		t.Helper()
		if x := made(t, c, o).Compared[1]; x.Runs != 2 || x.GoRuns != work || x.NotShown != unknown {
			t.Fatalf("%+v", x)
		}
	}
	check(1, 1)
	data, _ := os.ReadFile(path)
	put(t, path, string(data)+string(data[len(legacy):]), at)
	check(0, 2)
	for _, bad := range []string{"", "bogus", "11111111-1111-1111-1111-111111111111"} {
		put(t, path, strings.ReplaceAll(string(data), other, bad), at)
		check(0, 2)
	}
	for _, event := range []string{"stop", "decision", "wait"} {
		put(t, path, legacy, at)
		if event == "wait" {
			call(true, event, "-reason", "busy")
		} else {
			call(true, event)
		}
		check(0, 1)
		want := schedcheck.Hold
		if event == "wait" {
			want = schedcheck.Wait
		}
		if made(t, c, o).Compared[1].Pairs["UNKNOWN>"+want] != 1 {
			t.Fatal(event)
		}
	}
	put(t, session, codexLog(other, target, at)+codexLog(other, target, at), at)
	put(t, path, legacy, at)
	call(false, "stop")
}

func TestIdentifiedConflicts(t *testing.T) {
	at := time.Now()
	s := schedcheck.Session{Actual: schedcheck.Actual{Task: schedcheck.CodexTask, Session: other, At: at}, End: at.Add(time.Minute)}
	a := entry{Model: "Codex", Session: other, At: at, Case: id, Event: "start", Item: "P2"}
	b := a
	b.Event = "end"
	mismatch := b
	mismatch.Case = "case-11111111111111111111111111111111"
	late := b
	late.At = s.End.Add(time.Second)
	early := a
	early.At = at.Add(-time.Second)
	for _, rows := range [][]entry{{a, mismatch}, {b}, {a, late}, {early}, {a, a}, {a, b, b}} {
		runs := []schedcheck.Session{s}
		ledgerData{groups: map[string][]entry{other: rows}}.settle(runs, false)
		if runs[0].Outcome != "" {
			t.Fatal(rows)
		}
	}
	single := []schedcheck.Session{s}
	ledgerData{legacy: []schedcheck.Work{{Item: "legacy", Start: at}}, groups: map[string][]entry{other: {a}}}.settle(single, false)
	if single[0].Outcome != "" {
		t.Fatal("old and new both claimed session")
	}
	runs := []schedcheck.Session{s, s}
	ledgerData{groups: map[string][]entry{other: {a}}}.settle(runs, false)
	if runs[0].Outcome != "" || runs[1].Outcome != "" {
		t.Fatal("repeated session")
	}
}
