package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSettlementMatrix(t *testing.T) {
	at := time.Date(2026, 12, 29, 23, 50, 0, 0, time.Local)
	now := at.Add(15 * time.Minute)
	for _, n := range []string{"wait", "stop", "decision"} {
		nonwork := entry{Model: "Codex", Session: other, Case: id, At: at, Event: n}
		wantN := "HOLD"
		if n == "wait" {
			nonwork.Reason = "busy"
			wantN = "WAIT"
		}
		start := entry{Model: "Codex", Session: other, Case: id, At: at.Add(8 * time.Minute), Event: "start", Item: "P2"}
		end := start
		end.Event = "end"
		for _, state := range []string{"moving", "quiet", "cut", "damaged"} {
			for _, daily := range []bool{false, true} {
				for _, tc := range []struct {
					name string
					rows []entry
					want string
				}{
					{"none", nil, ""},
					{"N", []entry{nonwork}, wantN},
					{"NS", []entry{nonwork, start}, "GO"},
					{"S", []entry{start}, "GO"},
					{"SE", []entry{start, end}, "GO"},
					{"old", nil, "GO"},
					{"lateOld", []entry{nonwork}, wantN},
				} {
					s := schedcheck.Session{Actual: schedcheck.Actual{Task: schedcheck.CodexTask, At: at, Session: other, Running: state == "moving" || state == "cut"}, End: end.At}
					if daily {
						s.Session = fingerprint(other)
					}
					want := tc.want
					if state == "cut" {
						s.Cutoff = end.At.Add(time.Minute)
					}
					if state == "damaged" {
						s.Cutoff = at
						s.Session = ""
						want = ""
					}
					if state == "moving" && want != "GO" {
						want = ""
					}
					l := ledgerData{}
					if tc.rows != nil {
						l.groups = map[string][]entry{other: tc.rows}
					}
					if tc.name == "old" || tc.name == "lateOld" {
						stamp := start.At
						if tc.name == "lateOld" {
							stamp = stamp.Add(time.Second)
						}
						l.legacy = []schedcheck.Work{{Item: "old", Start: stamp}}
					}
					runs := []schedcheck.Session{s}
					l.settle(runs, daily)
					got := runs[0]
					d := schedcheck.Summarize(runs, nil, time.Local).Days[0]
					c := schedcheck.Compare(schedcheck.Evidence{Tasks: []string{s.Task}, Since: at, Now: now, Runs: []schedcheck.Actual{got.Actual}})[0]
					moving := state == "moving" && want == ""
					if got.Outcome != want || (d.Unknown == 1) != (want == "") || (c.Running == 1) != moving || (want == "" && (c.Passed || len(c.Pairs) > 0 || (!moving && c.NotShown != 1))) {
						t.Errorf("%s %s %s daily=%v got %q want %q running=%d notShown=%d", state, n, tc.name, daily, got.Outcome, want, c.Running, c.NotShown)
					}
				}
			}
		}
	}
}

func TestMovingDailyPending(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 20, 0, 0, time.Local)
	at := now.Add(-22 * time.Minute)
	root := t.TempDir()
	c := schedcheck.Config{Data: root, Local: root, RootCase: id, ChildCase: id, CodexHold: target, Thread: target}
	if err := json.Unmarshal([]byte(`{"schedules":[{"name":"first","cron":"* * * * *"}]}`), &c); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(root, "config")
	raw, _ := json.Marshal(c)
	put(t, cfg, string(raw), now)
	var lines bytes.Buffer
	for i, k := range []string{other, target} {
		stamp := at.AddDate(0, 0, -i)
		modified := stamp
		if i == 0 {
			modified = now
		}
		put(t, filepath.Join(root, "sessions", k+".jsonl"), codexLog(k, target, stamp), modified)
		json.NewEncoder(&lines).Encode(entry{Model: "Codex", Session: k, Case: id, At: stamp, Event: "wait", Reason: "busy"})
	}
	put(t, filepath.Join(filepath.Dir(c.Folder()), ledgerName), lines.String(), now)
	out := filepath.Join(root, "out")
	var b bytes.Buffer
	if err := dailyCommand([]string{"daily", "-out", out, "-config", cfg, "-from", date(at.AddDate(0, 0, -1)), "-codex", root, "-codex-task", target}, &b, now); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "daily.json"))
	var j struct{ Journal journal }
	if err != nil || json.Unmarshal(raw, &j) != nil {
		t.Fatal("journal")
	}
	r := j.Journal.Days[1].Rows[0]
	b.Reset()
	if err := dailyCommand([]string{"pending", "-out", out}, &b, now); err != nil || r.Unknown != 1 || r.Wait != 0 || r.Changed || b.Len() != 0 {
		t.Fatalf("unknown=%d wait=%d changed=%v pending=%q err=%v", r.Unknown, r.Wait, r.Changed, b.String(), err)
	}
}

func TestLedgerPresence(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local)
	from := now.Add(-36 * time.Hour)
	c, o := world(t, now)
	o.since = from
	o.days = 2
	put(t, filepath.Join(o.codex, "sessions", "rollout-"+target+".jsonl.zst"), "packed", from)
	var b bytes.Buffer
	for _, k := range []string{target, other} {
		for _, at := range []time.Time{from.Add(-1), from, now, now.Add(1)} {
			if err := json.NewEncoder(&b).Encode(entry{Model: "Codex", Session: k, Case: id, Event: "wait", Reason: "busy", At: at}); err != nil {
				t.Fatal(err)
			}
		}
	}
	put(t, filepath.Join(filepath.Dir(c.Folder()), ledgerName), b.String(), now)
	r := made(t, c, o)
	if r.Unmatched != 2 || r.UnreadableRows != 2 || r.Compared[1].Unreadable != 3 {
		t.Fatal(r.Unmatched, r.UnreadableRows, r.Compared[1])
	}
	o.claude = ""
	var j journal
	_, _, _, _, err := j.gather(o, []string{schedcheck.CodexTask}, from.AddDate(0, 0, -1), c)
	if err != nil || j.Unmatched != 2 || j.UnreadableRows != 2 {
		t.Fatal(err, j.Unmatched, j.UnreadableRows)
	}
}

func TestMovingBlocksPass(t *testing.T) {
	now := time.Now()
	task := schedcheck.CodexTask
	e := schedcheck.Evidence{Tasks: []string{task}, Now: now, Health: schedcheck.Health{Working: true}}
	for i := 42; i >= 0; i-- {
		at := now.Add(-time.Duration(i)*5*time.Hour - 5*time.Minute)
		outcome := "GO"
		if i < 2 {
			outcome = "WAIT"
		}
		e.Records = append(e.Records, schedcheck.Record{At: at.Add(-time.Second), Verdicts: []schedcheck.Verdict{{Task: task, Verdict: outcome, Launch: true}}})
		if i > 0 {
			e.Runs = append(e.Runs, schedcheck.Actual{Task: task, Session: fmt.Sprint(i), At: at, Outcome: outcome, Shown: at})
		}
	}
	if c := schedcheck.Compare(e)[0]; !c.Passed {
		t.Fatal(c.Open)
	}
	at := now.Add(-5 * time.Minute)
	runs := []schedcheck.Session{{Actual: schedcheck.Actual{Task: task, At: at, Session: other, Running: true}, End: at}}
	l := ledgerData{groups: map[string][]entry{other: {{Model: "Codex", Session: other, Case: id, At: at, Event: "wait", Reason: "busy"}}}}
	l.settle(runs, false)
	e.Runs = append(e.Runs, runs[0].Actual)
	if c := schedcheck.Compare(e)[0]; c.Passed || c.Running != 1 || c.Pairs["WAIT>WAIT"] != 1 {
		t.Fatal(c)
	}
}

func TestFutureLedgerEvidence(t *testing.T) {
	now := time.Now()
	at := now.Add(-time.Hour)
	later := now.Add(time.Minute)
	start := entry{Model: "Codex", Case: id, Session: other, Event: "start", Item: "P2", At: later}
	for _, kind := range []string{"identified", "old", "cutoff", "unreadable"} {
		s := schedcheck.Session{Actual: schedcheck.Actual{Task: schedcheck.CodexTask, Session: other, At: at}, End: later}
		l := ledgerData{window: &ledgerWindow{from: at, now: now}, groups: map[string][]entry{other: {start}}}
		switch kind {
		case "old":
			l.groups = nil
			l.legacy = []schedcheck.Work{{Item: "old", Start: later}}
		case "cutoff":
			s.Cutoff = later
			s.Running = true
			l.groups[other][0] = entry{Model: "Codex", Case: id, Session: other, Event: "stop", At: at}
		case "unreadable":
			l.window.unreadable = map[string]bool{other: true}
			l.groups[other][0].At = at
		}
		runs := []schedcheck.Session{s}
		l.settle(runs, false)
		if runs[0].Outcome != "" {
			t.Error(kind, runs[0].Outcome)
		}
	}
}

func TestScheduledCopyStillMoving(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	at := now.Add(-time.Hour)
	var files []copyFile
	for i, mod := range []time.Time{now, at} {
		path := filepath.Join(root, fmt.Sprint(i), "run.jsonl")
		put(t, path, codexLog(other, target, at), mod)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, copyFile{path, info, false})
	}
	v, _ := readCopies(files, "", options{now: now, codexTask: target}, observation{})
	if v.Modified == nil || now.Sub(*v.Modified) >= quietTime || v.Run.Task != schedcheck.CodexTask {
		t.Fatal("moving scheduled copy ignored")
	}
}
