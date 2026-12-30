package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	for _, test := range []string{"missingSessions", "damagedOpen", "firstZero", "badStart", "walk", "damage", "larger", "otherPartial", "warnings", "interval", "delete", "empty", "archive", "log", "ledger", "bad", "append", "correct", "period", "freeze", "truncate", "other", "sub", "prefix", "conflict", "brokenLedger", "rollback", "hold", "unrelatedTail", "directory", "zero", "packedOther", "delay", "partialArchive", "logRollback", "noDays", "wait", "move", "mixedLedger"} {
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
			next := func() digest {
				put(t, filepath.Join(src, "next.jsonl"), claudeLog("next", now, "PAUSE x"), now)
				now = now.AddDate(0, 0, 1)
				days := call(args...)
				if len(days) != 3 || days[2].Rows[0].Hold != 1 || days[2].Date != date(now.AddDate(0, 0, -1)) {
					t.Fatal("missing next day")
				}
				return days[0]
			}
			switch test {
			case "firstZero":
				args[6] = date(at.AddDate(0, 0, 1))
				args[2] = filepath.Join(root, "later")
				if e := dailyCommand(args, &b, now); e != nil {
					t.Fatal(e)
				}
				msg := listWarnings(t, "pending", args[2], now)
				if strings.Count(msg, "前日1回") != 2 {
					t.Fatal(msg)
				}
				return
			case "badStart":
				put(t, ledger, "{}\n"+`{"event":"start","model":"Codex","item":"x"}`, at)
				if r := call(args...)[0].Rows[1]; r.Unknown != 1 || !strings.Contains(b.String(), "台帳不正行 1") {
					t.Fatal(b.String())
				}
				return
			case "damagedOpen":
				branch := claudeLog("one", at, "PAUSE x")
				put(t, file, branch, now)
				call(args...)
				if e := os.Remove(file); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(file, 0700); e != nil {
					t.Fatal(e)
				}
				call(args...)
				if e := os.Remove(file); e != nil {
					t.Fatal(e)
				}
				put(t, file, branch, now)
				if r := call(args...)[0].Rows[0]; r.Work != 1 || r.Unreadable != 1 {
					t.Fatal("lost damage after failed open")
				}
				return
			case "missingSessions":
				if e := os.Rename(filepath.Dir(session), filepath.Join(home, "archived_sessions")); e != nil {
					t.Fatal(e)
				}
				if dailyCommand(args, &b, now) == nil {
					t.Fatal("archive hid missing sessions")
				}
				return
			case "walk":
				original := walkConversations
				defer func() { walkConversations = original }()
				hidden := func(root string, fn fs.WalkDirFunc) error {
					if root == src {
						if e := fn(filepath.Join(root, "gone"), nil, fs.ErrNotExist); e != nil {
							return e
						}
						if e := fn(filepath.Join(root, "hidden"), nil, fs.ErrPermission); e != nil {
							return e
						}
						if now.Sub(at) >= 7*24*time.Hour {
							return nil
						}
					}
					return original(root, fn)
				}
				check := func() {
					for _, d := range call(args...) {
						if d.Rows[0].Unreadable != 1 || d.Rows[0].Tokens != nil || d.Rows[1].Unreadable != 0 {
							t.Fatal("unmarked directory loss", d.Markdown)
						}
					}
					if !strings.Contains(b.String(), "読めなかった範囲 Claude 1") {
						t.Fatal(b.String())
					}
				}
				walkConversations = hidden
				check()
				walkConversations = original
				if call(args...)[0].Revision != old.Revision {
					t.Fatal("did not recover")
				}
				now = at.AddDate(0, 0, 7)
				walkConversations = hidden
				check()
				now = now.AddDate(0, 0, 1)
				walkConversations = original
				if days := call(args...); days[0].Rows[0].Unreadable != 1 || days[1].Rows[0].Unreadable != 0 {
					t.Fatal("freeze")
				}
				return
			case "damage", "larger":
				branch := claudeLog("one", at, "PAUSE x")
				path := file
				if test == "larger" {
					path = filepath.Join(src, "copy", "one.jsonl")
					branch += strings.Repeat(" ", 1024)
				}
				put(t, path, branch, now)
				call(args...)
				if test == "damage" {
					put(t, path, branch+"\n", now)
				}
				if r := call(args...)[0].Rows[0]; r.Work != 1 || r.Unreadable != 1 {
					t.Fatal("lost original", r)
				}
				if test == "larger" {
					if e := os.Remove(path); e != nil {
						t.Fatal(e)
					}
				} else {
					put(t, file, body+"\n", now)
				}
				if r := call(args...)[0].Rows[0]; r.Work != 1 || r.Unreadable != 0 {
					t.Fatal("restoration", r)
				}
				return
			case "otherPartial":
				put(t, filepath.Join(src, "other.jsonl"), strings.ReplaceAll(body, "first", "another")+"{", at)
				if call(args...)[0].Rows[0].Unreadable != 0 {
					t.Fatal("unrelated partial")
				}
				return
			case "interval":
				info, e := os.Stat(session)
				if e != nil {
					t.Fatal(e)
				}
				prev, e := readObservation(session, info, false, "first", options{codexTask: target}, observation{}, "1")
				if e != nil {
					t.Fatal(e)
				}
				later := at.Add(time.Hour)
				put(t, session, codexLog("branch", target, at)+fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":50,"cached_input_tokens":20,"output_tokens":3}}}}`, later.Format(time.RFC3339))+"\n", at)
				info, e = os.Stat(session)
				if e != nil {
					t.Fatal(e)
				}
				v, e := readObservation(session, info, false, "first", options{codexTask: target}, prev, "2")
				if e != nil || v.Run.End.Before(later) || v.BadAt.IsZero() {
					t.Fatal("overlap lost", e, v)
				}
				return
			case "warnings":
				original := walkConversations
				defer func() { walkConversations = original }()
				walkConversations = func(root string, fn fs.WalkDirFunc) error {
					if root == src {
						if e := fn(filepath.Join(root, "hidden"), nil, fs.ErrPermission); e != nil {
							return e
						}
					}
					return original(root, fn)
				}
				put(t, ledger, "{}\n{\n", at)
				put(t, log, "broken\n", at)
				call(args...)
				for _, cmd := range []string{"pending", "corrections"} {
					msg := listWarnings(t, cmd, out, now)
					for _, want := range []string{"固定", "台帳不正行", "ログ不正行", "0回", "読めなかった範囲"} {
						if !strings.Contains(msg, want) {
							t.Error(cmd, want, msg)
						}
					}
				}
				walkConversations = original
				now = now.AddDate(0, 0, 8)
				call(args...)
				if msg := listWarnings(t, "corrections", out, now); msg != "" {
					t.Fatal("expired warnings", msg)
				}
				return
			case "delay":
				for _, cmd := range []string{"pending", "corrections", "markdown"} {
					a := []string{cmd, "-out", out}
					if cmd == "markdown" {
						a = append(a, "-date", old.Date)
					}
					for _, lag := range []int{0, 1, 4} {
						when := now.AddDate(0, 0, lag)
						e := dailyCommand(a, &b, when)
						if lag == 0 && e != nil || lag > 0 && (e == nil || !strings.Contains(e.Error(), "2026-12-29") || !strings.Contains(e.Error(), fmt.Sprintf("%d日", lag))) {
							t.Errorf("%s lag %d: %v", cmd, lag, e)
						}
					}
					if e := dailyCommand(a, &b, now.Add(23*time.Hour+19*time.Minute)); e != nil {
						t.Fatal(e)
					}
				}
				return
			case "zero":
				if !strings.Contains(call(args...)[1].Markdown, "失敗0 読取不能0 読/作/入/出 0/0/0/0") {
					t.Fatal("zero")
				}
				return
			case "other", "packedOther":
				other := filepath.Join(home, "sessions", "other.jsonl")
				text := codexLog("other", "11111111-1111-1111-1111-111111111111", at)
				put(t, other, text+"\n", at)
				before := call(args...)[0]
				if test == "other" {
					put(t, other, text, now)
				} else if e := os.Rename(other, other+".zst"); e != nil {
					t.Fatal(e)
				}
				if next().Revision != before.Revision {
					t.Fatal("ordinary conversation changed revision")
				}
				return
			case "sub":
				for _, parent := range []string{"a", "b"} {
					put(t, filepath.Join(src, parent, "subagents", "agent.jsonl"), claudeLog(parent, at, "PAUSE "+parent), at)
				}
				if next().Revision != old.Revision {
					t.Fatal("counted sidechain")
				}
				return
			case "prefix", "conflict":
				copy := body + "\n"
				want := 0
				if test == "conflict" {
					copy = claudeLog("one", at, "PAUSE x")
					want = 1
				}
				put(t, filepath.Join(src, "other", "one.jsonl"), copy, at)
				if r := next().Rows[0]; r.Runs != 1 || r.Unreadable != want || r.Work != 1 {
					t.Fatal(r)
				}
				return
			case "brokenLedger":
				put(t, ledger, "{}\n{\n", at)
				late()
				if d := next(); d.Rows[0].Runs != 2 || d.Rows[1].Unknown != 1 || !strings.Contains(b.String(), "台帳不正行 1") {
					t.Fatal("ledger isolation")
				}
				return
			case "rollback":
				put(t, ledger, "{}\n{}\n", at)
				call(args...)
				put(t, ledger, "{}\n", now)
				if next().Revision != old.Revision || !strings.Contains(b.String(), "台帳差替") {
					t.Fatal("ledger rollback")
				}
				call(args...)
				return
			case "partialArchive":
				put(t, session, codexLog("run", target, at)+"{", now)
				call(args...)
				if e := os.Rename(session, session+".zst"); e != nil {
					t.Fatal(e)
				}
				if r := next().Rows[1]; r.Runs != 1 || r.Unreadable != 1 {
					t.Fatal(r)
				}
				return
			case "move":
				put(t, filepath.Join(src, "moved", "one.jsonl"), body, now)
				put(t, filepath.Join(home, "archived_sessions", "run.jsonl"), codexLog("run", target, at), now)
				for _, path := range []string{file, session} {
					if e := os.Remove(path); e != nil {
						t.Fatal(e)
					}
				}
				if next().Revision != old.Revision {
					t.Fatal("move")
				}
				return
			case "noDays":
				args[2] = filepath.Join(root, "fresh")
				args[6] = date(now)
				call(args...)
				pending := []string{"pending", "-out", args[2]}
				call(pending...)
				now = now.AddDate(0, 0, 1)
				if e := dailyCommand(pending, &b, now); e == nil || !strings.Contains(e.Error(), "未保存") || !strings.Contains(e.Error(), "1日遅れ") {
					t.Fatal(e)
				}
				return
			case "logRollback":
				put(t, log, line+line, now)
				before := call(args...)[0]
				put(t, log, line, now)
				if next().Revision != before.Revision || !strings.Contains(b.String(), "ログ差替") {
					t.Fatal("log rollback")
				}
				if call(args...)[0].Revision != before.Revision {
					t.Fatal("thawed after rollback")
				}
				return
			case "mixedLedger":
				put(t, ledger, "{}\n{\n"+fmt.Sprintf(`{"model":"Codex","event":"start","item":"x","at":%q}`, at.Format(time.RFC3339)), now)
				if d := next(); d.Rows[1].Work != 1 || d.Rows[0].Work != 1 {
					t.Fatal("lost valid starts")
				}
				return
			case "hold", "wait":
				f := filepath.Join(src, "hold.jsonl")
				result := "PAUSE x"
				if test == "wait" {
					result = "WAIT 利用枠 80%"
				}
				put(t, f, claudeLog("hold", at, result), at)
				if r := call(args...)[0].Rows[0]; r.Wait+r.Hold != 1 {
					t.Fatal("fixture")
				}
				put(t, f, "{", now)
				if r := next().Rows[0]; r.Wait != 0 || r.Hold != 0 || r.Unknown != 1 || r.Unreadable != 1 {
					t.Fatal(r)
				}
				return
			case "unrelatedTail":
				f := filepath.Join(src, "user.jsonl")
				put(t, f, "{\"type\":\"user\",\"sessionId\":\"u\",\"timestamp\":\"2026-12-28T00:00:00Z\",\"message\":{\"content\":\"hello\"}}\n", at)
				call(args...)
				put(t, f, "{\"type\":\"user\",\"sessionId\":\"u\",\"timestamp\":\"2026-12-28T00:00:00Z\",\"message\":{\"content\":\"hello\"}}\n{", at)
				if next().Revision != old.Revision {
					t.Fatal("unrelated tail")
				}
				return
			case "directory":
				if e := os.Remove(file); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(file, 0700); e != nil {
					t.Fatal(e)
				}
				if r := next().Rows[0]; r.Unreadable != 1 || r.Work != 1 {
					t.Fatal(r)
				}
				return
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
				if r := call(args...)[0].Rows[1]; r.Runs != 1 || r.Unreadable != 0 || call(args...)[0].Revision != old.Revision {
					t.Fatal(r)
				}
				put(t, session, codexLog("run", target, at), at)
				if call(args...)[0].Rows[1].Runs != 1 {
					t.Fatal("duplicate")
				}
				return
			case "log":
				put(t, log, strings.Replace(line, "ok", "失敗 x", 1), now)
				if next().Revision != old.Revision || !strings.Contains(b.String(), "ログ差替") {
					t.Fatal("log replaced")
				}
				if call(args...)[0].Revision != old.Revision {
					t.Fatal("thawed")
				}
				return
			case "ledger":
				put(t, ledger, "", now)
			case "truncate":
				put(t, file, "{}", now)
				if r := next().Rows[0]; r.Work != 1 || r.Unreadable != 1 {
					t.Fatal(r)
				}
				call(args...)
				if !strings.Contains(b.String(), "再読込 0") {
					t.Fatal("mark")
				}
				return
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
				call("pending", "-out", out)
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

func TestDailyReportParity(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	next := at.AddDate(0, 0, 1)
	now := next.AddDate(0, 0, 1)
	c := schedcheck.Config{Data: root, Local: root, RootCase: id, ChildCase: id, CodexHold: target, Thread: target}
	if err := json.Unmarshal([]byte(`{"schedules":[{"name":"first","cron":"* * * * *"}]}`), &c); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(root, "config")
	raw, _ := json.Marshal(c)
	put(t, cfg, string(raw), at)
	o := options{claude: filepath.Join(root, "projects"), codex: filepath.Join(root, "codex"), codexTask: target, now: now, days: 3}
	sessions := filepath.Join(o.codex, "sessions")
	ledger := filepath.Join(filepath.Dir(c.Folder()), "phase2-codex-runs.jsonl")
	put(t, ledger, "{}\n", at)
	put(t, filepath.Join(c.Folder(), "runlog.jsonl"), `{"start":"2026-12-28 10:00","item":"x","summary":"ok"}`, at)
	read := func(dir string, when time.Time) []digest {
		t.Helper()
		out := filepath.Join(root, dir)
		args := []string{"daily", "-out", out, "-config", cfg, "-from", date(at), "-claude", o.claude, "-codex", o.codex, "-codex-task", target}
		if err := dailyCommand(args, &bytes.Buffer{}, when); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(out, "daily.json"))
		if err != nil {
			t.Fatal(err)
		}
		var state struct{ Journal journal }
		if err := json.Unmarshal(b, &state); err != nil {
			t.Fatal(err)
		}
		return state.Journal.Days
	}
	token := func(when time.Time) string {
		return fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":50,"cached_input_tokens":20,"output_tokens":3}}}}`+"\n", when.Format(time.RFC3339))
	}
	user := filepath.Join(sessions, "user.jsonl")
	start := fmt.Sprintf(`{"type":"session_meta","timestamp":%[1]q,"payload":{"id":"user"}}
{"type":"event_msg","timestamp":%[1]q,"payload":{"type":"task_started","turn_attribution":{"turn_trigger":"user"}}}
`, at.Format(time.RFC3339))
	put(t, user, start, at)
	put(t, filepath.Join(o.claude, "work.jsonl"), claudeLog("work", at, `GO {"item":"x"}`), at)
	read("incremental", next.Add(-time.Hour))
	put(t, filepath.Join(o.claude, "wait.jsonl"), claudeLog("wait", next, "REST 2026-12-29T18:53:03+09:00 x"), next)
	put(t, filepath.Join(o.claude, "hold.jsonl"), claudeLog("hold", next, "PAUSE x"), next)
	put(t, filepath.Join(sessions, "run.jsonl"), codexLog("run", target, next)+token(next), next)
	put(t, ledger, "{}\n"+fmt.Sprintf(`{"model":"Codex","event":"start","item":"x","at":%q}`+"\n", next.Format(time.RFC3339)), next)
	before := read("incremental", now)
	if before[1].Rows[1].Work != 1 {
		t.Fatal(before)
	}
	put(t, user, start, now)
	if row := read("incremental", now)[1].Rows[1]; row.Unknown != 1 {
		t.Fatal(row)
	}
	for _, total := range made(t, c, o).Daily.Days {
		if total.Agent == "Codex" && total.Unknown != 1 {
			t.Fatal(total)
		}
	}
	put(t, user, start+token(next.Add(time.Minute)), next)
	reportDays := made(t, c, o).Daily
	for _, dir := range []string{"incremental", "once"} {
		days := read(dir, now)
		if len(days) != 2 || len(reportDays.Days) != 3 {
			t.Fatal(days, reportDays)
		}
		if zero := days[0].Rows[1]; zero.Runs != 0 || zero.Tokens == nil || *zero.Tokens != (schedcheck.Tokens{}) {
			t.Fatal(zero)
		}
		for _, want := range reportDays.Days {
			var wait, hold int
			for _, group := range reportDays.Outcomes {
				if group.Day == want.Day && group.Agent == want.Agent {
					switch group.Name {
					case schedcheck.Wait:
						wait += group.Runs
					case schedcheck.Hold:
						hold += group.Runs
					}
				}
			}
			i, j := 0, 0
			if want.Day == date(next) {
				i = 1
			}
			if want.Agent == "Codex" {
				j = 1
				if want.Unknown != 1 {
					t.Fatal(want)
				}
			}
			got := days[i].Rows[j]
			if got.Day != want.Day || got.Agent != want.Agent || got.Runs != want.Runs || got.Work != want.Work || got.Wait != wait || got.Hold != hold || got.Unknown != want.Unknown || got.Tokens == nil || *got.Tokens != want.Tokens {
				t.Errorf("%s daily %+v report %+v wait=%d hold=%d", dir, got, want, wait, hold)
			}
		}
	}
	// A larger divergent copy may have an earlier end, even on a cold read.
	duplicate := filepath.Join(o.codex, "archived_sessions", "user.jsonl")
	put(t, duplicate, codexLog("branch", other, at)+strings.Repeat(" ", 512), next)
	if row := read("copies", now)[1].Rows[1]; row.Unknown != 1 || row.Unreadable != 0 {
		t.Fatal(row)
	}
	if err := os.Remove(duplicate); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"truncate", "branch", "empty", "pack", "delete"} {
		switch change {
		case "truncate":
			put(t, user, start, next)
		case "branch":
			put(t, user, codexLog("branch", other, at.Add(time.Minute)), next)
		case "empty":
			put(t, user, "", next)
		case "pack":
			if err := os.Rename(user, user+".zst"); err != nil {
				t.Fatal(err)
			}
		case "delete":
			if err := os.Remove(user + ".zst"); err != nil {
				t.Fatal(err)
			}
		}
		if row := read("incremental", now)[1].Rows[1]; row.Unknown != 1 || row.Unreadable != 0 {
			t.Errorf("%s: %+v", change, row)
		}
	}
}

func listWarnings(t *testing.T, cmd, out string, now time.Time) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stderr")
	f, e := os.Create(path)
	if e != nil {
		t.Fatal(e)
	}
	orig := os.Stderr
	os.Stderr = f
	defer func() { os.Stderr = orig; f.Close() }()
	var b bytes.Buffer
	if e = dailyCommand([]string{cmd, "-out", out}, &b, now); e != nil || b.Len() != 0 {
		t.Fatal(e, b.String())
	}
	msg, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return string(msg)
}
