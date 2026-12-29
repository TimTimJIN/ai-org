package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	id     = "case-00000000000000000000000000000000"
	target = "a595a5a5-65d5-4170-a048-13020ede00d1"
	other  = "11111111-65d5-4170-a048-13020ede00d1"
)

func put(t *testing.T, path, text string, at time.Time) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(text), 0600), os.Chtimes(path, at, at)); err != nil {
		t.Fatal(err)
	}
}

func claudeLog(session string, at time.Time, result string) string {
	stamp := at.UTC().Format(time.RFC3339Nano)
	return fmt.Sprintf(`{"type":"user","sessionId":%[1]q,"timestamp":%[2]q,"message":{"content":"<scheduled-task name=\"first\" file=\"x\">"}}
{"type":"assistant","sessionId":%[1]q,"timestamp":%[2]q,"message":{"id":%[1]q,"model":"m","usage":{"input_tokens":1,"cache_read_input_tokens":2,"cache_creation_input_tokens":3,"output_tokens":4},"content":[{"type":"tool_use","id":"t","name":"Bash","input":{"command":"turn.exe --config c begin x first"}}]}}
{"type":"user","sessionId":%[1]q,"timestamp":%[2]q,"message":{"content":[{"type":"tool_result","tool_use_id":"t","content":%[3]q}]}}
`, session, stamp, result)
}

func codexLog(session, automation string, at time.Time) string {
	stamp := at.UTC().Format(time.RFC3339Nano)
	return fmt.Sprintf(`{"type":"session_meta","timestamp":%[2]q,"payload":{"id":%[1]q}}
{"type":"event_msg","timestamp":%[2]q,"payload":{"type":"task_started","turn_attribution":{"turn_trigger":"automation_cron_scheduled"}}}
{"type":"response_item","timestamp":%[2]q,"payload":{"type":"function_call_output","name":"automation_run","namespace":"agent","output":"Automation ID: %[3]s"}}
`, session, stamp, automation)
}

// world has nine days of a schedule that ran every two hours.
func world(t *testing.T, now time.Time) (schedcheck.Config, options) {
	t.Helper()
	root := t.TempDir()
	c := schedcheck.Config{Data: filepath.Join(root, "data"), Local: filepath.Join(root, "local"), RootCase: id, ChildCase: id}
	if err := json.Unmarshal([]byte(`{"schedules":[{"name":"first"}]}`), &c); err != nil {
		t.Fatal(err)
	}
	o := options{log: filepath.Join(root, "log.jsonl"), claude: filepath.Join(root, "claude"), codex: filepath.Join(root, "codex"), codexTask: target, days: 7, now: now}
	var log bytes.Buffer
	for i := range 108 {
		at := now.Add(-time.Duration(i)*2*time.Hour - 5*time.Minute)
		v := schedcheck.Verdict{Task: "first", Verdict: schedcheck.Go, Launch: true}
		result := `GO {"item":"P1"}`
		if i%2 == 0 {
			until := at.Add(20 * time.Minute)
			v = schedcheck.Verdict{Task: "first", Verdict: schedcheck.Wait, Until: &until, Recheck: &until}
			result = "REST 2026-12-28T18:53:03+09:00 x"
		}
		line, _ := json.Marshal(schedcheck.Record{At: at, Verdicts: []schedcheck.Verdict{v, {Task: schedcheck.CodexTask, Verdict: schedcheck.Unknown, Launch: true}}})
		log.Write(append(line, '\n'))
		name := fmt.Sprint("s", i)
		put(t, filepath.Join(o.claude, name+".jsonl"), claudeLog(name, at.Add(10*time.Second), result), at.Add(10*time.Second))
	}
	put(t, o.log, log.String(), now)
	put(t, filepath.Join(filepath.Dir(c.Folder()), "phase2-codex-runs.jsonl"), "", now)
	if err := os.MkdirAll(filepath.Join(o.codex, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	return c, o
}

func made(t *testing.T, c schedcheck.Config, o options) (r result) {
	t.Helper()
	var out bytes.Buffer
	if err := errors.Join(report(c, o, &out), json.Unmarshal(out.Bytes(), &r)); err != nil {
		t.Fatal(err)
	}
	return
}

func TestPeriodsAreSeparate(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	for _, days := range []int{1, 7} {
		o.days = days
		r := made(t, c, o)
		if x := r.Compared[0]; !x.Passed || x.Runs != 108 || x.SpanHours < 200 {
			t.Fatalf("days %d must not shorten the comparison: %+v", days, x)
		}
		if n := len(r.Daily.Days); n > days {
			t.Fatalf("%d days in the totals of %d", n, days)
		}
	}
	o.since = now.Add(-100 * time.Hour)
	if x := made(t, c, o).Compared[0]; x.Passed || x.SpanHours > 100 {
		t.Fatalf("%+v", x)
	}
}

func TestLostEvidence(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	broken := filepath.Join(o.claude, "s50.jsonl")
	put(t, broken, "{x\n", now.Add(-100*time.Hour))
	if x := made(t, c, o).Compared[0]; x.Passed || x.Unreadable != 1 {
		t.Fatalf("unreadable run: %+v", x)
	}
	put(t, broken, "", now)
	raw, _ := os.ReadFile(o.log)
	lines := bytes.SplitAfter(raw, []byte("\n"))
	// The first lines are the latest ones: the check stopped two runs ago.
	put(t, o.log, string(bytes.Join(lines[2:], nil)), now)
	if r := made(t, c, o); r.Compared[0].Passed || r.Compared[0].Missing != 2 || r.Health.Working {
		t.Fatalf("%+v %+v", r.Health, r.Compared[0])
	}
}

// A broken file from before the first prediction changes the daily totals only.
func TestUnreadablePeriods(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	old, late := filepath.Join(o.claude, "old.jsonl"), filepath.Join(o.claude, "late.jsonl")
	put(t, old, "{x\n", now.Add(-19*24*time.Hour))
	for _, days := range []int{1, 7, 30} {
		o.days = days
		r := made(t, c, o)
		if x := r.Compared[0]; !x.Passed || x.Unreadable != 0 || (r.UnreadableDaily["first"] == 1) != (days == 30) {
			t.Fatalf("days %d: %+v %v", days, x, r.UnreadableDaily)
		}
	}
	put(t, late, "{x\n", now.Add(-8*24*time.Hour))
	for _, days := range []int{1, 7, 30} {
		o.days = days
		if x := made(t, c, o).Compared[0]; x.Passed || x.Unreadable != 1 {
			t.Fatalf("days %d: %+v", days, x)
		}
	}
}

// The review: the time of a file may be older than what it holds.
func TestOldFilesWithNewRuns(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	at := now.Add(-100*time.Hour - 5*time.Minute + 10*time.Second)
	old := now.Add(-90 * 24 * time.Hour)
	good := claudeLog("s50", at, `GO {"item":"P1"}`)
	for _, days := range []int{1, 60} {
		o.days = days
		put(t, filepath.Join(o.claude, "s50.jsonl"), good, old)
		if x := made(t, c, o).Compared[0]; x.Passed || x.Missed != 1 {
			t.Errorf("days %d: %+v", days, x)
		}
		put(t, filepath.Join(o.claude, "s50.jsonl"), good+"{x\n", old)
		if x := made(t, c, o).Compared[0]; x.Passed || x.Unreadable != 1 {
			t.Errorf("days %d, broken: %+v", days, x)
		}
	}
	codex := filepath.Join(o.codex, "sessions", "a.jsonl")
	put(t, codex, codexLog("a", target, at), old)
	if x := made(t, c, o).Compared[1]; x.Runs != 1 {
		t.Errorf("%+v", x)
	}
	// Codex compresses its old conversations.
	os.Remove(codex)
	put(t, codex+".zst", "x", at)
	if x := made(t, c, o).Compared[1]; x.Unreadable != 1 {
		t.Errorf("%+v", x)
	}
	put(t, codex+".zst", "x", old)
	if x := made(t, c, o).Compared[1]; x.Unreadable != 0 {
		t.Errorf("%+v", x)
	}
}

// The review: the decoder takes more forms of the key than the one that is usual.
func TestNewestReadsEveryFormOfTheKey(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	at, old := now.Add(-100*time.Hour-5*time.Minute+10*time.Second), now.Add(-90*24*time.Hour)
	good := claudeLog("s50", at, `GO {"item":"P1"}`)
	for _, key := range []string{`"time\u0073tamp"`, `"Timestamp"`, `"TIMESTAMP"`, `"\u0054imestam\u0050"`, `"time\u017ftamp"`, `"timeſtamp"`, "\"timestamp\" \t"} {
		var one struct{ Timestamp string }
		if json.Unmarshal([]byte("{"+key+`:"x"}`), &one) != nil || one.Timestamp != "x" {
			t.Fatalf("the decoder does not take %s", key)
		}
		text := strings.ReplaceAll(good, `"timestamp"`, key)
		put(t, filepath.Join(o.claude, "s50.jsonl"), text, old)
		if x := made(t, c, o).Compared[0]; x.Passed || x.Missed != 1 {
			t.Errorf("%s: %+v", key, x)
		}
		put(t, filepath.Join(o.claude, "s50.jsonl"), text+"{x\n", old)
		if x := made(t, c, o).Compared[0]; x.Passed || x.Unreadable != 1 {
			t.Errorf("%s, broken: %+v", key, x)
		}
	}
	path := filepath.Join(o.claude, "s50.jsonl")
	put(t, path, `{"timestamp":"`+strings.Replace(at.UTC().Format(time.RFC3339), "-", `\u002d`, 1)+`"`, old)
	info, _ := os.Stat(path)
	if got := newest(path, info, now, now); !got.Equal(at.Truncate(time.Second)) {
		t.Errorf("an escape in the time: %v", got)
	}
}

// The review: the rest of a broken line must not hide the time behind it.
func TestNewestAfterABrokenTime(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	at, old := now.Add(-100*time.Hour-5*time.Minute+10*time.Second), now.Add(-90*24*time.Hour)
	whole := fmt.Sprintf(`{"timestamp":%q}`, at.UTC().Format(time.RFC3339Nano))
	path := filepath.Join(o.claude, "s50.jsonl")
	for _, text := range []string{
		`{"timestamp":"` + "\n" + whole, `{"timestamp":"` + whole, `{"timestamp":"2026-12` + whole, `{"timestamp":"\` + "\n" + whole, `{"timestamp":"\` + whole,
		`{"timestamp":` + "\n" + whole[1:], `{"timestamp":` + whole[1:], `{"timestamp":` + whole, `{"timestamp"` + "\r\n" + whole, `{"x":"` + whole, `{"times` + whole,
	} {
		put(t, path, text+"\n", old)
		info, _ := os.Stat(path)
		if got := newest(path, info, now, now); !got.Equal(at) {
			t.Errorf("%q: %v", text, got)
		}
		if x := made(t, c, o).Compared[0]; x.Passed || x.Unreadable != 1 {
			t.Errorf("%q: %+v", text, x)
		}
	}
}

// The review: nobody knows what a call without a result would have shown.
func TestWaitWithACallThatNeverAnswers(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	at := now.Add(-5*time.Minute + 10*time.Second)
	stamp := at.UTC().Format(time.RFC3339Nano)
	text := claudeLog("s0", at, "REST 2026-12-28T18:53:03+09:00 x") + fmt.Sprintf(`{"type":"assistant","sessionId":"s0","timestamp":%q,"message":{"content":[{"type":"tool_use","id":"n","name":"x","input":{}}]}}`+"\n", stamp)
	path := filepath.Join(o.claude, "s0.jsonl")
	put(t, path, text, now.Add(-9*time.Minute))
	if x := made(t, c, o).Compared[0]; x.Passed || x.Running != 1 || x.Unreadable != 0 {
		t.Errorf("%+v", x)
	}
	put(t, path, text, now.Add(-11*time.Minute))
	if x := made(t, c, o).Compared[0]; x.Passed || x.Running != 0 || x.Unreadable != 1 {
		t.Errorf("%+v", x)
	}
	put(t, path, text+fmt.Sprintf(`{"type":"user","sessionId":"s0","timestamp":%q,"message":{"content":[{"type":"tool_result","tool_use_id":"n","content":"x"}]}}`+"\n", stamp), now.Add(-11*time.Minute))
	if x := made(t, c, o).Compared[0]; !x.Passed {
		t.Errorf("%+v", x)
	}
}

func TestRunWithoutTime(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	at := now.Add(-50 * time.Hour)
	text := claudeLog("lost", at, `GO {"item":"P1"}`)
	lines := strings.SplitAfter(text, "\n")
	lines[1] = strings.Replace(lines[1], `"timestamp"`, `"was"`, 1)
	put(t, filepath.Join(o.claude, "lost.jsonl"), strings.Join(lines, ""), at)
	if x := made(t, c, o).Compared[0]; x.Passed || x.Unreadable != 1 {
		t.Fatalf("%+v", x)
	}
}

// A wait was predicted for this run, but it found work.
func TestRunWithoutStartIsNotDropped(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	at := now.Add(-100*time.Hour - 5*time.Minute + 10*time.Second)
	text := claudeLog("s50", at, `GO {"item":"P1"}`)
	put(t, filepath.Join(o.claude, "s50.jsonl"), text, at)
	if x := made(t, c, o).Compared[0]; x.Passed || x.Missed != 1 {
		t.Fatalf("%+v", x)
	}
	lines := strings.SplitAfter(text, "\n")
	lines[0] = lines[0][:strings.Index(lines[0], `"message"`)] + `"message":{"content":null}}` + "\n"
	put(t, filepath.Join(o.claude, "s50.jsonl"), strings.Join(lines, ""), at)
	if x := made(t, c, o).Compared[0]; x.Passed || x.Unreadable != 1 {
		t.Fatalf("%+v", x)
	}
}

// The check began to work only after a run of the demanded period.
func TestRunBeforeTheFirstPrediction(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	at := now.Add(-220 * time.Hour)
	put(t, filepath.Join(o.claude, "early.jsonl"), claudeLog("early", at, `GO {"item":"P1"}`), at)
	if x := made(t, c, o).Compared[0]; !x.Passed {
		t.Fatalf("without -since the first prediction is the start: %+v", x)
	}
	o.since = now.Add(-230 * time.Hour)
	for _, days := range []int{1, 30} {
		o.days = days
		if x := made(t, c, o).Compared[0]; x.Passed || x.Missing != 1 || x.Runs != 109 {
			t.Fatalf("days %d: %+v", days, x)
		}
	}
	put(t, filepath.Join(o.claude, "early.jsonl"), "{x\n", at)
	if x := made(t, c, o).Compared[0]; x.Passed || x.Unreadable != 1 {
		t.Fatalf("%+v", x)
	}
	put(t, o.log, "", now)
	if x := made(t, c, o).Compared[0]; x.Passed || x.Missing != 108 {
		t.Fatalf("no prediction at all: %+v", x)
	}
}

func TestPredictionWithoutTime(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	raw, _ := os.ReadFile(o.log)
	put(t, o.log, string(raw)+"null\n", now)
	o.since = now.Add(-200 * time.Hour)
	if r := made(t, c, o); r.Compared[0].Passed || r.Health.Invalid != 1 {
		t.Fatalf("%+v", r.Health)
	}
}

// A conversation that moved in the last ten minutes may still show its outcome,
// so nothing passes before that.
func TestUnsettledRunsHoldTheResult(t *testing.T) {
	t.Parallel()
	now := time.Now()
	good := claudeLog("new", now.Add(-5*time.Second), `GO {"item":"P1"}`)
	lines := strings.SplitAfter(good, "\n")
	for name, text := range map[string]string{"broken": "{x\n", "empty": "", "half a line": good[:len(good)-9], "no outcome yet": lines[0] + lines[1]} {
		c, o := world(t, now)
		path := filepath.Join(o.claude, "new.jsonl")
		put(t, path, text, now.Add(-9*time.Minute))
		if x := made(t, c, o).Compared[0]; x.Passed || x.Running != 1 || x.Unreadable != 0 {
			t.Errorf("%s: %+v", name, x)
		}
		// One from before the comparison does not matter.
		o.since = now.Add(-time.Second)
		if x := made(t, c, o).Compared[0]; x.Running != 0 {
			t.Errorf("%s: %+v", name, x)
		}
	}
	c, o := world(t, now)
	at := now.Add(-time.Minute)
	put(t, filepath.Join(o.codex, "sessions", "a.jsonl"), codexLog("a", "?", at), at)
	if x := made(t, c, o).Compared[1]; x.Running != 1 || x.Unreadable != 0 {
		t.Fatalf("%+v", x)
	}
}

// Each of these made a wrong pass possible: 40 runs with work are needed.
func TestDoubtfulEvidenceNeverPasses(t *testing.T) {
	t.Parallel()
	now := time.Now()
	at := now.Add(-102*time.Hour - 5*time.Minute) // A run with work and its prediction.
	for _, x := range []struct {
		name   string
		change func(log string, c options) string
	}{
		{"launch is missing in a wait", func(log string, o options) string {
			return strings.Replace(log, `"verdict":"WAIT","reason":"",`, `"verdict":"WAIT","reason":"","x":`, 1)
		}},
		{"launch is null in a wait", func(log string, o options) string {
			i := strings.Index(log, `"verdict":"WAIT"`)
			return log[:i] + strings.Replace(log[i:], `"launch":false`, `"launch":null`, 1)
		}},
		{"broken work", func(log string, o options) string {
			put(t, filepath.Join(o.claude, "s51.jsonl"), claudeLog("s51", at.Add(time.Second), "GO {broken"), at)
			return log
		}},
		{"start of a run is lost", func(log string, o options) string {
			text := claudeLog("lost", at, `GO {"item":"P1"}`)
			put(t, filepath.Join(o.claude, "lost.jsonl"), strings.SplitAfter(text, "\n")[2], at)
			return log
		}},
		{"right prediction only after the launch", func(log string, o options) string {
			until := at.Add(20 * time.Minute)
			lines := strings.SplitAfter(log, "\n")
			first := schedcheck.Verdict{Task: "first", Verdict: schedcheck.Wait, Until: &until, Recheck: &until}
			rest := schedcheck.Verdict{Task: schedcheck.CodexTask, Verdict: schedcheck.Unknown, Launch: true}
			early, _ := json.Marshal(schedcheck.Record{At: at.Add(-time.Minute), Verdicts: []schedcheck.Verdict{first, rest}})
			text := claudeLog("s51", at.Add(-30*time.Second), `GO {"item":"P1"}`)
			i := strings.Index(text, "\n")
			text = text[:i] + strings.ReplaceAll(text[i:], at.Add(-30*time.Second).UTC().Format(time.RFC3339Nano), at.Add(10*time.Second).UTC().Format(time.RFC3339Nano))
			put(t, filepath.Join(o.claude, "s51.jsonl"), text, at)
			return strings.Join(lines, "") + string(early) + "\n"
		}},
	} {
		c, o := world(t, now)
		raw, _ := os.ReadFile(o.log)
		text := x.change(string(raw), o)
		put(t, o.log, text, now)
		if r := made(t, c, o); r.Compared[0].Passed {
			t.Errorf("%s: %+v", x.name, r.Compared[0])
		}
	}
}

func TestOnlyTheNamedAutomation(t *testing.T) {
	t.Parallel()
	now := time.Now()
	c, o := world(t, now)
	at := now.Add(-3 * time.Hour)
	put(t, filepath.Join(o.codex, "sessions", "a.jsonl"), codexLog("a", target, at), at)
	put(t, filepath.Join(o.codex, "sessions", "b.jsonl"), codexLog("b", other, at), at)
	ledger := fmt.Sprintf("{\"item\":\"P1\",\"model\":\"Codex\",\"event\":\"start\",\"at\":%q}\n", at.Format(time.RFC3339Nano))
	put(t, filepath.Join(filepath.Dir(c.Folder()), "phase2-codex-runs.jsonl"), ledger, now)
	// Both ran at the start in the ledger, so it belongs to neither.
	if x := made(t, c, o).Compared[1]; x.Runs != 1 || x.NotShown != 1 || x.GoRuns != 0 || x.Passed {
		t.Fatalf("%+v", x)
	}
	put(t, filepath.Join(o.codex, "sessions", "c.jsonl"), codexLog("c", "?", at), at)
	if x := made(t, c, o).Compared[1]; x.Unreadable != 1 {
		t.Fatalf("an unnamed automation may be the one: %+v", x)
	}
	// A scheduled start inside an old conversation may be a run of the comparison.
	put(t, filepath.Join(o.codex, "sessions", "e.jsonl"), codexLog("e", other, now.Add(-90*24*time.Hour))+codexLog("e", target, at), at)
	if x := made(t, c, o).Compared[1]; x.Unreadable != 2 {
		t.Fatalf("%+v", x)
	}
	os.Remove(filepath.Join(o.codex, "sessions", "e.jsonl"))
	// An old conversation that was used again did not start in the comparison.
	put(t, filepath.Join(o.codex, "sessions", "d.jsonl"), codexLog("d", "?", now.Add(-90*24*time.Hour)), at)
	if x := made(t, c, o).Compared[1]; x.Unreadable != 1 {
		t.Fatalf("%+v", x)
	}
}

func TestHealthAndArguments(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	config, log := filepath.Join(root, "c.json"), filepath.Join(root, "log.jsonl")
	raw, _ := json.Marshal(map[string]any{"data": root, "local": root, "root_case": id, "child_case": id, "codex_hold": target, "thread": target, "schedules": []any{map[string]any{"name": "first", "cron": "* * * * *"}}})
	put(t, config, string(raw), time.Now())
	var out bytes.Buffer
	if run([]string{"health", "-config", config, "-log", log}, &out) == nil || !strings.Contains(out.String(), `"working":false`) {
		t.Fatal("no prediction yet")
	}
	if err := run([]string{"check", "-config", config, "-log", log, "-quiet"}, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"health", "-config", config, "-log", log}, &out); err != nil {
		t.Fatal(err, out.String())
	}
	for _, bad := range [][]string{nil, {"x", "-config", config}, {"report", "-config", config, "-codex", root}, {"report", "-config", config, "-codex", root, "-codex-task", "x"}, {"report", "-config", config, "-days", "0"}, {"report", "-config", config, "-since", "x"}} {
		if run(bad, &out) == nil {
			t.Fatal(bad)
		}
	}
}
