package schedcheck

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func conversation(first, command, result string) string {
	return fmt.Sprintf(`{"type":"mode"}
{"type":"user","sessionId":"s1","timestamp":"2026-12-28T01:00:00Z","message":{"content":%q}}
{"type":"assistant","sessionId":"s1","timestamp":"2026-12-28T01:00:05Z","message":{"content":[{"type":"tool_use","id":"t1","input":{"command":%q}}]}}
{"type":"user","sessionId":"s1","timestamp":"2026-12-28T01:00:06Z","message":{"content":[{"type":"tool_result","tool_use_id":"t0","content":"GO {}"},{"type":"tool_result","tool_use_id":"t1","content":%s}]}}
`, first, command, result)
}

func TestClaudeRun(t *testing.T) {
	start, begin := `<scheduled-task name="ai-org-next-case" file="x">`, `"C:/t/turn.exe" --config "c" begin "x" ai-org-next-case`
	for _, x := range []struct{ first, command, result, outcome, item string }{
		{start, begin, `"CRON ai-org-next-case */5 * * * *\nGO {\"item\":\"P2-1\"}\n"`, Go, "P2-1"},
		{start, begin, `[{"type":"text","text":"REST 2026-12-28T18:53:03+09:00 x"}]`, Wait, ""},
		{start, begin, `"WAIT x"`, Wait, ""},
		{start, begin, `"PAUSE x"`, Hold, ""},
		{start, begin, `"ERROR x"`, "", ""},
		{start, "ls", `"GO {}"`, "", ""},
	} {
		a, ok, err := ClaudeRun(strings.NewReader(conversation(x.first, x.command, x.result) + `{"half`))
		if err != nil || !ok || a.Task != one || a.Session != "s1" || a.Outcome != x.outcome || a.Item != x.item {
			t.Fatalf("%+v: %+v %v %v", x, a, ok, err)
		}
	}
	if _, ok, _ := ClaudeRun(strings.NewReader(conversation("see "+start, begin, `"GO {}"`))); ok {
		t.Fatal("a conversation of the user is no scheduled run")
	}
}

func TestCodexRun(t *testing.T) {
	log := `{"type":"session_meta","timestamp":"2026-12-28T01:00:00Z","payload":{"id":"c1"}}
{"type":"event_msg","timestamp":"2026-12-28T01:00:01Z","payload":{"type":"task_started","turn_attribution":{"turn_trigger":"%s"}}}
`
	if a, ok, err := CodexRun(strings.NewReader(fmt.Sprintf(log, "automation_cron_scheduled"))); err != nil || !ok || a.Session != "c1" || a.Task != CodexTask {
		t.Fatal(a, ok, err)
	}
	if _, ok, _ := CodexRun(strings.NewReader(fmt.Sprintf(log, "user"))); ok {
		t.Fatal("not scheduled")
	}
	work, err := Ledger(strings.NewReader(`{"item":"P2-1","model":"Codex","event":"start","at":"2026-12-28T10:00:00+09:00"}
{"item":"P2-1","model":"Codex","event":"end","at":"2026-12-28T10:01:00+09:00"}
{"item":"P2-2","model":"Claude","event":"start","at":"2026-12-28T10:00:00+09:00"}
`))
	if err != nil || len(work) != 1 || work[0].Item != "P2-1" {
		t.Fatal(work, err)
	}
}

func shadow(gos, waits int, every time.Duration) (records []Record, runs []Actual) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range gos + waits {
		kind := Go
		if i >= gos {
			kind = Wait
		}
		records = append(records, Record{At: at, Verdicts: []Verdict{{Task: one, Verdict: kind}}})
		runs = append(runs, Actual{Task: one, Outcome: kind, At: at.Add(10 * time.Second)})
		at = at.Add(every)
	}
	return
}

func TestCompare(t *testing.T) {
	check := func(name string, want bool, change func([]Record, []Actual) ([]Record, []Actual)) {
		t.Helper()
		records, runs := change(shadow(40, 60, 2*time.Hour))
		got := Compare(records, runs)
		if len(got) != 1 || got[0].Passed != want {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	check("all met", true, func(p []Record, a []Actual) ([]Record, []Actual) { return p, a })
	check("39 with work", false, func(p []Record, a []Actual) ([]Record, []Actual) { return p[1:], a[1:] })
	check("missed work", false, func(p []Record, a []Actual) ([]Record, []Actual) { p[3].Verdicts[0].Verdict = Wait; return p, a })
	check("hold instead of work", false, func(p []Record, a []Actual) ([]Record, []Actual) { p[3].Verdicts[0].Verdict = Hold; return p, a })
	check("5% unknown", true, func(p []Record, a []Actual) ([]Record, []Actual) {
		for i := range 5 {
			p[50+i].Verdicts[0].Verdict = Unknown
		}
		return p, a
	})
	check("6% unknown", false, func(p []Record, a []Actual) ([]Record, []Actual) {
		for i := range 6 {
			p[50+i].Verdicts[0].Verdict = Unknown
		}
		return p, a
	})
	// A check that stopped working shows as runs without a prediction.
	check("check broken", false, func(p []Record, a []Actual) ([]Record, []Actual) { return p[:90], a })
	check("waits said to be work", false, func(p []Record, a []Actual) ([]Record, []Actual) {
		for i := range 13 {
			p[50+i].Verdicts[0].Verdict = Go
		}
		return p, a
	})
	check("outcome not shown", false, func(p []Record, a []Actual) ([]Record, []Actual) { a[70].Outcome = ""; return p, a })
	records, runs := shadow(40, 60, time.Hour)
	if got := Compare(records, runs); got[0].Passed {
		t.Fatal("less than 7 days")
	}
	if Compare(nil, runs) != nil {
		t.Fatal("no prediction, no result")
	}
}

func TestSummarize(t *testing.T) {
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	run := func(task, outcome, item string, start, length time.Duration, n int64) Session {
		return Session{Actual{Task: task, Outcome: outcome, Item: item, At: at.Add(start)}, at.Add(start + length), Tokens{n, 2 * n, 3 * n, 4 * n}}
	}
	d := Summarize([]Session{
		run(one, Go, "P1", 0, time.Hour, 10), run(two, Go, "P1", 30*time.Minute, time.Hour, 10),
		run(one, Wait, "", 2*time.Hour, time.Minute, 1), run(one, "", "", 3*time.Hour, 0, 1),
		run(CodexTask, Wait, "", 0, time.Minute, 5),
	}, []Logged{{"P1", "失敗：x", at}, {"P1", "待ち：x", at}, {"P9", "失敗：x", at}}, time.UTC)
	c := d.Days[0]
	if len(d.Days) != 2 || c.Runs != 4 || c.Work != 2 || *c.WaitRate < 0.33 || *c.WaitRate > 0.34 || c.Tokens != (Tokens{22, 44, 66, 88}) || !c.Changed {
		t.Fatalf("%+v", d.Days)
	}
	if x := d.Days[1]; x.PerWork != nil || x.Changed || x.Agent != "Codex" {
		t.Fatalf("%+v", x)
	}
	if g := d.Items; len(g) != 1 || g[0].Runs != 2 || g[0].Overlaps != 1 || g[0].Failed != 1 || g[0].Waited != 1 || g[0].Minutes != 120 {
		t.Fatalf("%+v", g)
	}
}
