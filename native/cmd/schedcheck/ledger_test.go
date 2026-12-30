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
	call(false, "start", "-item", "P2")
	prepareOwner(t, c.Data)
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
		call(true, "start", "-item", "P2-48〜50")
		call(true, "end", "-item", "P2-48〜50")
		check(1, 1)
	}
	put(t, session, codexLog(other, target, at)+userStart(at.Add(time.Second)), at)
	put(t, path, legacy, at)
	call(false, "stop")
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

func userStart(at time.Time) string {
	return fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"task_started","turn_attribution":{"turn_trigger":"composer"}}}`+"\n", at.Format(time.RFC3339Nano))
}

func TestRunSequences(t *testing.T) {
	at := time.Now()
	base := schedcheck.Session{Actual: schedcheck.Actual{Task: schedcheck.CodexTask, Session: other, At: at}, End: at.Add(time.Hour)}
	events := map[byte]string{'S': "start", 'E': "end", 'W': "wait", 'H': "stop", 'D': "decision"}
	want := map[string]string{"S": "GO", "SE": "GO", "W": "WAIT", "H": "HOLD", "D": "HOLD"}
	for _, prefix := range []string{"W", "H", "D"} {
		want[prefix+"S"] = "GO"
		want[prefix+"SE"] = "GO"
	}
	var visit func(string, []entry)
	visit = func(key string, rows []entry) {
		runs := []schedcheck.Session{base}
		l := ledgerData{groups: map[string][]entry{other: rows}}
		l.settle(runs, false)
		if runs[0].Outcome != want[key] || sequence(rows) != (want[key] != "") {
			t.Errorf("%s: %s", key, runs[0].Outcome)
		}
		if len(key) == 3 {
			return
		}
		for k, event := range events {
			e := entry{Model: "Codex", Session: other, Case: id, At: at.Add(time.Duration(len(key)) * time.Second), Event: event}
			switch k {
			case 'S', 'E':
				e.Item = "P2"
			case 'W':
				e.Reason = "busy"
			}
			visit(key+string(k), append(rows, e))
		}
	}
	visit("", nil)
	for _, event := range []string{"wait", "stop", "decision"} {
		e := entry{Model: "Codex", Session: other, Case: id, At: at, Event: event}
		if event == "wait" {
			e.Reason = "busy"
		}
		for _, delay := range []time.Duration{0, 2 * time.Minute, 2*time.Minute + 1} {
			e.At = at.Add(delay)
			runs := []schedcheck.Session{base}
			l := ledgerData{groups: map[string][]entry{other: {e}}}
			l.settle(runs, false)
			if (runs[0].Outcome != "") != (delay <= 2*time.Minute) {
				t.Error(event, delay)
			}
			runs = []schedcheck.Session{base, {Actual: schedcheck.Actual{At: at}, End: base.End}}
			l.legacy = []schedcheck.Work{{Item: "old", Start: at}}
			l.settle(runs, false)
			if runs[0].Outcome != "" {
				t.Error("ambiguous legacy", event)
			}
		}
	}
}

func TestSecondTurn(t *testing.T) {
	at := time.Now()
	cut := at.Add(time.Minute)
	log := codexLog(other, target, at)
	for _, suffix := range []string{userStart(at.Add(-1)), userStart(cut) + userStart(at), strings.Split(log, "\n")[0] + "\n"} {
		a, by, _, err := schedcheck.CodexRun(strings.NewReader(log + suffix))
		if err != nil || by != "?" || a.Session != other {
			t.Error("ambiguous", by, err)
		}
	}
	a, by, _, err := schedcheck.CodexRun(strings.NewReader(log + userStart(cut)))
	if err != nil || by != target {
		t.Fatal(by, err)
	}
	for _, delta := range []time.Duration{-1, 0, 1} {
		for _, legacy := range []bool{false, true} {
			stamp := cut.Add(delta)
			runs := []schedcheck.Session{{Actual: a, End: cut.Add(time.Hour)}}
			l := ledgerData{}
			if legacy {
				l.legacy = []schedcheck.Work{{Item: "old", Start: stamp}}
			} else {
				l.groups = map[string][]entry{other: {{Model: "Codex", Session: other, Case: id, Event: "start", At: stamp, Item: "P2"}}}
			}
			l.settle(runs, false)
			if (runs[0].Outcome == "GO") != (delta < 0) {
				t.Error(delta, legacy)
			}
		}
	}
}

func TestLedgerBoundaryCache(t *testing.T) {
	at := time.Now()
	cut := at.Add(time.Minute)
	path := filepath.Join(t.TempDir(), "run.jsonl")
	put(t, path, codexLog(other, target, at)+userStart(cut), at)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	files := []copyFile{{path, info, false}}
	opts := options{codexTask: target}
	v, _ := readCopies(files, "", opts, observation{})
	v.Run.Cutoff = time.Time{}
	v.TurnsChecked = false
	v.Version = "3:" + strings.SplitN(v.Version, ":", 2)[1]
	v, n := readCopies(files, "", opts, v)
	if n != 1 || !v.TurnsChecked || !v.Run.Cutoff.Equal(cut) {
		t.Fatal("stale turn")
	}
	v, n = readCopies(files, "", opts, v)
	if n != 0 || !v.Run.Cutoff.Equal(cut) {
		t.Fatal("cache")
	}
	v.Run.End = cut.Add(time.Hour)
	wait := entry{Model: "Codex", Event: "wait", Session: other, At: at, Case: id, Reason: "busy"}
	start := entry{Model: "Codex", Event: "start", Session: other, At: cut, Case: id, Item: "P2"}
	for _, x := range []struct {
		rows []entry
		want string
	}{
		{[]entry{wait, start}, "WAIT"}, {[]entry{start, wait}, ""}, {[]entry{start}, ""},
	} {
		runs := []schedcheck.Session{v.Run}
		l := ledgerData{groups: map[string][]entry{other: x.rows}, legacy: []schedcheck.Work{{Item: "manual", Start: cut}}}
		if l.settle(runs, true) != 0 || runs[0].Outcome != x.want {
			t.Error(x, runs)
		}
	}
	var l ledgerData
	for _, bad := range []string{`{"model":5,"event":"start"}`, `{"model":"Codex","event":5}`} {
		if l.add([]byte(bad)) == nil {
			t.Error(bad)
		}
	}
	l.groups = map[string][]entry{other: {wait, start}}
	if l.settle(nil, true) != 2 || l.settle(nil, false) != 2 {
		t.Error("missing ID count")
	}
}

func TestResumeDuration(t *testing.T) {
	at := time.Now().Round(0)
	path := filepath.Join(t.TempDir(), ledgerName)
	put(t, path, `{"model":"Codex","event":"end","item":"old","at":"2026-01-01T00:00:00Z"}`+"\n", at)
	wait := entry{Model: "Codex", Event: "wait", Session: other, At: at, Case: id, Reason: "busy"}
	start := entry{Model: "Codex", Event: "start", Session: other, At: at.Add(time.Minute), Case: "case-11111111111111111111111111111111", Item: "P2"}
	end := start
	end.Event = "end"
	end.At = end.At.Add(time.Minute)
	for _, e := range []entry{wait, start, end} {
		if err := appendEntry(path, e, at); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte(`"minutes":1`)) {
		t.Fatal("wrong work duration", err)
	}
}

func TestLegacyOverlap(t *testing.T) {
	at := time.Now()
	work := []schedcheck.Work{{Item: "first", Start: at}, {Item: "second", Start: at.Add(time.Second)}}
	for _, parallel := range []bool{false, true} {
		runs := []schedcheck.Session{{Actual: schedcheck.Actual{Task: schedcheck.CodexTask, At: at}, End: at.Add(time.Minute)}}
		if parallel {
			runs = append(runs, schedcheck.Session{Actual: schedcheck.Actual{At: work[1].Start}, End: runs[0].End})
		}
		schedcheck.Settle(runs, work)
		if runs[0].Outcome != "" {
			t.Error("multiple possible starts", parallel)
		}
	}
}
