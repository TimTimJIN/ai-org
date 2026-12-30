package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	for _, test := range []string{"delete", "empty", "archive", "log", "ledger", "bad", "append", "correct", "period", "freeze", "truncate"} {
		t.Run(test, func(t *testing.T) {
			root := t.TempDir()
			now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.Local)
			at := now.AddDate(0, 0, -2)
			c := schedcheck.Config{Data: root, Local: root, RootCase: id, ChildCase: id, CodexHold: target, Thread: target}
			if e := json.Unmarshal([]byte(`{"schedules":[{"name":"first","cron":"* * * * *"}]}`), &c); e != nil {
				t.Fatal(e)
			}
			cfg := filepath.Join(root, "config")
			raw, _ := json.Marshal(c)
			put(t, cfg, string(raw), now)
			src := filepath.Join(root, "projects")
			file := filepath.Join(src, "one.jsonl")
			body := claudeLog("one", at, `GO {"item":"x"}`)
			put(t, file, body, at)
			log := filepath.Join(c.Folder(), "runlog.jsonl")
			line := `{"start":"2026-12-28 01:00","item":"x","summary":"ok"}` + "\n"
			put(t, log, line, at)
			ledger := filepath.Join(filepath.Dir(c.Folder()), "phase2-codex-runs.jsonl")
			put(t, ledger, "{}\n", at)
			home := filepath.Join(root, "codex")
			session := filepath.Join(home, "sessions", "run.jsonl")
			put(t, session, codexLog("run", target, at), at)
			out := filepath.Join(root, "out")
			args := []string{"daily", "-out", out, "-config", cfg, "-from", date(at), "-claude", src, "-codex", home, "-codex-task", target}
			var b bytes.Buffer
			call := func(a ...string) []digest {
				t.Helper()
				b.Reset()
				if e := dailyCommand(a, &b, now); e != nil {
					t.Fatal(e)
				}
				var j struct{ Journal journal }
				data, e := os.ReadFile(filepath.Join(out, "daily.json"))
				if e != nil || json.Unmarshal(data, &j) != nil {
					t.Fatal("journal")
				}
				return j.Journal.Days
			}
			old := call(args...)[0]
			if old.Rows[0].Work != 1 || old.Rows[1].Runs != 1 {
				t.Fatal(old)
			}
			mark := []string{"posted", "-out", out, "-date", old.Date, "-revision", old.Revision}
			call(mark...)
			late := func() { put(t, filepath.Join(src, "late.jsonl"), claudeLog("late", at, "PAUSE x"), at) }
			switch test {
			case "delete", "empty":
				if e := os.Remove(file); e != nil {
					t.Fatal(e)
				}
				if test == "delete" {
					put(t, filepath.Join(src, "today.jsonl"), claudeLog("today", now, "PAUSE x"), now)
					if call(args...)[0].Revision != old.Revision {
						t.Fatal("lost deleted run")
					}
					return
				}
			case "archive":
				put(t, filepath.Join(home, "archived_sessions", "run.jsonl.zst"), "packed", now)
				if e := os.Remove(session); e != nil {
					t.Fatal(e)
				}
				if r := call(args...)[0].Rows[1]; r.Runs != 1 || r.Unreadable != 1 {
					t.Fatal(r)
				}
				put(t, session, codexLog("run", target, at), at)
				if call(args...)[0].Rows[1].Runs != 1 {
					t.Fatal("duplicate")
				}
				return
			case "log":
				put(t, log, strings.Replace(line, "ok", "no", 1), now)
			case "ledger":
				put(t, ledger, "", now)
			case "truncate":
				put(t, file, "{}", now)
			case "bad":
				put(t, log, line+"{\n"+`{"start":"2026-12-29 02:00","item":42}`, now)
				days := call(args...)
				if days[0].Revision != old.Revision || days[1].BadLog != 1 || !strings.Contains(b.String(), "日付あり 1・日付不明 1") {
					t.Fatal("log scope", b.String())
				}
				return
			case "append":
				// Deterministically append between the initial stat and the bounded read.
				info, e := os.Stat(file)
				if e != nil {
					t.Fatal(e)
				}
				put(t, file, body+"{}\n", now)
				v, e := readObservation(file, info, true, "first", options{now: now}, observation{}, "completed")
				if e != nil || v.Version != "" || !v.BadAt.Equal(at) || v.Run.Outcome != schedcheck.Go {
					t.Fatal(v, e)
				}
				put(t, file, body+"{", now)
				d := call(args...)[0]
				if d.Rows[0].Work != 1 || d.Rows[0].Unreadable != 1 {
					t.Fatal(d)
				}
				call(args...)
				if !strings.Contains(b.String(), "再読込 1") {
					t.Fatal(b.String())
				}
				return
			case "correct":
				late()
				d := call(args...)[0]
				call("corrections", "-out", out)
				if !strings.Contains(b.String(), d.Date+" "+d.Revision) {
					t.Fatal("missing correction")
				}
				mark[0] = "corrected"
				if dailyCommand(mark, &b, now) == nil {
					t.Fatal("stale")
				}
				mark[6] = d.Revision
				if call(mark...)[0].Corrected || dailyCommand(mark, &b, now) == nil {
					t.Fatal("receipt")
				}
				return
			case "period":
				args[6] = date(now)
				put(t, cfg, strings.Replace(string(raw), "first", "second", 1), now)
				if dailyCommand(args, &b, now) == nil {
					t.Fatal("implicit reset")
				}
				call(append(args, "-new-period")...)
				now = now.AddDate(0, 0, 1)
				days := call(args...)
				if len(days) != 3 || days[0].Posted != old.Revision || days[0].Revision != old.Revision {
					t.Fatal("lost history")
				}
				return
			case "freeze":
				now = now.AddDate(0, 0, 6)
				late()
				if call(args...)[0].Revision != old.Revision {
					t.Fatal("old day changed")
				}
				return
			}
			if dailyCommand(args, &b, now) == nil {
				t.Fatal("accepted lost evidence")
			}
		})
	}
}
