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
{"type":"assistant","sessionId":"s1","timestamp":"2026-12-28T01:00:05Z","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":%q}}]}}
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
	} {
		a, ok, err := ClaudeRun(strings.NewReader(conversation(x.first, x.command, x.result)))
		if err != nil || !ok || a.Task != one || a.Session != "s1" || a.Outcome != x.outcome || a.Item != x.item {
			t.Fatalf("%+v: %+v %v %v", x, a, ok, err)
		}
	}
	if _, _, err := ClaudeRun(strings.NewReader("{broken\n" + conversation(start, begin, `"GO {}"`))); err == nil {
		t.Fatal("a broken line proves nothing")
	}
	good := conversation(start, begin, `"GO {}"`)
	for _, x := range [][2]string{
		{`"timestamp":"2026-12-28T01:00:05Z",`, ""}, // The turn command without its time.
		{`"2026-12-28T01:00:05Z"`, "null"},
		{`"2026-12-28T01:00:05Z"`, `"x"`},
		{`"2026-12-28T01:00:05Z"`, `"2025-12-28T01:00:05Z"`}, // Long before the conversation began.
		{`"timestamp":"2026-12-28T01:00:00Z",`, ""},
		{`"2026-12-28T01:00:00Z"`, `"x"`},
		{`"user","sessionId":"s1","timestamp":"2026-12-28T01:00:00Z"`, `"user","timestamp":"2026-12-28T01:00:00Z"`},
	} {
		text := strings.Replace(good, x[0], x[1], 1)
		if _, _, err := ClaudeRun(strings.NewReader(text)); text == good || err == nil {
			t.Fatal("a run without its time or name must not vanish", x)
		}
	}
	if _, ok, _ := ClaudeRun(strings.NewReader(conversation("see "+start, begin, `"GO {}"`))); ok {
		t.Fatal("a conversation of the user is no scheduled run")
	}
}

// Whatever is not surely another conversation must be an error, not a silence.
func TestClaudeRunHidesNothing(t *testing.T) {
	line := func(kind, more, content string) string {
		return fmt.Sprintf(`{"type":%s,"sessionId":"s1","timestamp":"2026-12-28T01:00:00Z"%s,"message":{"content":%s}}`+"\n", kind, more, content)
	}
	user, assistant := `"user"`, `"assistant"`
	head := line(user, "", `"<scheduled-task name=\"ai-org-next-case\" file=\"x\">"`)
	use := func(id, name, input string) string {
		return line(assistant, "", fmt.Sprintf(`[{"type":"tool_use","id":%s,"name":%s,"input":%s}]`, id, name, input))
	}
	answer := func(id, text string) string {
		return line(user, "", fmt.Sprintf(`[{"type":"tool_result","tool_use_id":%s,"content":%q}]`, id, text))
	}
	const command = `{"command":"turn.exe begin x ai-org-next-case"}`
	begin, found := use(`"a"`, `"Bash"`, command), answer(`"a"`, `GO {"item":"P1"}`)
	second := use(`"b"`, `"Bash"`, command) + answer(`"b"`, "REST x")
	for _, x := range []struct{ name, log string }{
		{"empty file", ""},
		{"no message", `{"type":"mode"}` + "\n"},
		{"null start", line(user, "", "null") + begin + found},
		{"start without its content", `{"type":"user","sessionId":"s1","timestamp":"2026-12-28T01:00:00Z"}` + "\n" + begin + found},
		{"number as start", line(user, "", "5") + begin + found},
		{"empty start", line(user, "", `""`) + begin + found},
		{"empty blocks", line(user, "", "[]") + begin + found},
		{"null block", line(user, "", "[null]") + begin + found},
		{"null text", line(user, "", `[{"type":"text","text":null}]`) + begin + found},
		{"empty text", line(user, "", `[{"type":"text","text":""}]`) + begin + found},
		{"blank text", line(user, "", `" \n"`) + begin + found},
		{"empty text with a picture", line(user, "", `[{"type":"text","text":""},{"type":"image"}]`) + begin + found},
		{"schedule after a space", line(user, "", `" <scheduled-task name=\"ai-org-next-case\">"`) + begin + found},
		{"empty command", head + use(`"a"`, `"Bash"`, `{"command":""}`) + found + second},
		{"blank command with another result", head + use(`"a"`, `"Bash"`, `{"command":" "}`) + answer(`"a"`, "x") + second},
		{"begin in a form that nobody knows", head + use(`"a"`, `"PowerShell"`, `{"command":"& $t --config c begin x first"}`) + answer(`"a"`, "x") + second},
		{"another command gave a turn", head + use(`"a"`, `"Bash"`, `{"command":"./next.sh"}`) + answer(`"a"`, "CRON x\nGO {}") + second},
		{"block without its kind", line(user, "", `[{"text":"x"}]`) + begin + found},
		{"start is lost", begin + found},
		{"start of an unknown kind", line("null", "", `"x"`) + begin + found},
		{"schedule without a name", line(user, "", `"<scheduled-task file=\"x\">"`) + begin + found},
		{"begin without its ID", head + use("null", `"Bash"`, command) + found + second},
		{"begin without its tool", head + use(`"a"`, "null", command) + found + second},
		{"begin without its command", head + use(`"a"`, `"Bash"`, `{"command":null}`) + found + second},
		{"begin without its input", head + use(`"a"`, `"PowerShell"`, "null") + found + second},
		{"null content before a begin", head + line(assistant, "", "null") + second},
		{"null block before a begin", head + line(assistant, "", "[null]") + second},
		{"line without its kind before a begin", head + line("null", "", "[]") + second},
		{"result without its ID", head + begin + answer("null", `GO {}`) + second},
	} {
		if a, ok, err := ClaudeRun(strings.NewReader(x.log)); err == nil {
			t.Errorf("%s: %+v %v", x.name, a, ok)
		}
	}
	for _, x := range []struct {
		name, log, outcome string
		ok                 bool
	}{
		{"the first begin counts", head + begin + found + second, Go, true},
		{"no begin", head + use(`"a"`, `"Bash"`, `{"command":"ls"}`) + answer(`"a"`, "x"), "", true},
		{"single quotes", head + use(`"a"`, `"PowerShell"`, `{"command":"& 'C:/t/turn.exe' --config c begin x first"}`) + found + second, Go, true},
		{"several lines", head + use(`"a"`, `"Bash"`, `{"command":"C:/t/turn.exe --config c \\\n begin x first"}`) + found + second, Go, true},
		{"the first begin has no result", head + begin + second, "", true},
		{"another tool with another command", head + use(`"c"`, `"x"`, `{"command":["y"]}`) + begin + found, Go, true},
		{"text of the user", line(user, "", `"x"`) + begin + found, "", false},
		{"picture of the user", line(user, "", `[{"type":"image"}]`) + begin + found, "", false},
		{"side conversation", line(user, `,"isSidechain":true`, "null"), "", false},
	} {
		a, ok, err := ClaudeRun(strings.NewReader(x.log))
		if err != nil || ok != x.ok || a.Outcome != x.outcome {
			t.Errorf("%s: %+v %v %v", x.name, a, ok, err)
		}
	}
}

const target = "a595a5a5-65d5-4170-a048-13020ede00d1"

func codexLog(trigger, id string) string {
	return fmt.Sprintf(`{"type":"session_meta","timestamp":"2026-12-28T01:00:00Z","payload":{"id":"c1"}}
{"type":"event_msg","timestamp":"2026-12-28T01:00:01Z","payload":{"type":"task_started","turn_attribution":{"turn_trigger":%q}}}
{"type":"response_item","timestamp":"2026-12-28T01:00:01Z","payload":{"type":"message","content":[{"text":"Automation ID: 00000000-0000-0000-0000-000000000000"}]}}
{"type":"response_item","timestamp":"2026-12-28T01:00:01Z","payload":{"type":"function_call_output","name":"automation_run","namespace":"agent","output":%q}}
`, trigger, id)
}

func TestCodexRun(t *testing.T) {
	for _, x := range []struct{ trigger, output, by string }{
		{"automation_cron_scheduled", "Automation: x\nAutomation ID: " + target + "\nAutomation memory: y", target},
		{"automation_cron_scheduled", "x", "?"},
		{"automation_cron_scheduled", "Automation ID: " + strings.Repeat("-", 36), "?"},
		{"automation_cron_scheduled", "Automation ID: " + strings.ReplaceAll(target, "-", "0"), "?"},
		{"automation_cron_scheduled", "Automation ID: " + target + "\nAutomation ID: 00000000-0000-0000-0000-000000000000", "?"},
		{"", "x", "?"}, // Nobody knows what started it.
		{"composer", "x", ""},
	} {
		a, by, _, err := CodexRun(strings.NewReader(codexLog(x.trigger, x.output)))
		if err != nil || by != x.by || a.Session != "c1" || a.Outcome != "" {
			t.Fatal(x, a, by, err)
		}
	}
	for _, bad := range []string{"", "{x\n"} {
		if _, _, _, err := CodexRun(strings.NewReader(bad)); err == nil {
			t.Fatal("no record")
		}
	}
	good := codexLog("automation_cron_scheduled", "Automation ID: "+target)
	for _, x := range [][2]string{
		{`"session_meta","timestamp":"2026-12-28T01:00:00Z"`, `"session_meta"`},
		{`"timestamp":"2026-12-28T01:00:00Z"`, `"timestamp":"x"`},
		{`"turn_attribution":{`, `"turn_attribution":5,"x":{`},
	} {
		text := strings.Replace(good, x[0], x[1], 1)
		if _, _, _, err := CodexRun(strings.NewReader(text)); text == good || err == nil {
			t.Fatal(x)
		}
	}
	if _, by, _, err := CodexRun(strings.NewReader(good[:strings.Index(good, "\n")+1])); by != "?" || err != nil {
		t.Fatal("no start is shown", by, err)
	}
	work, err := Ledger(strings.NewReader(`{"item":"P2-1","model":"Codex","event":"start","at":"2026-12-28T10:00:00+09:00"}
{"item":"P2-1","model":"Codex","event":"end","at":"2026-12-28T10:01:00+09:00"}
{"item":"P2-2","model":"Claude","event":"start","at":"2026-12-28T10:00:00+09:00"}
`))
	if err != nil || len(work) != 1 || work[0].Item != "P2-1" {
		t.Fatal(work, err)
	}
	if _, err := Ledger(strings.NewReader("{x\n")); err == nil {
		t.Fatal("broken ledger")
	}
}

func codexStart(trigger, stamp string) string {
	return fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"task_started","turn_attribution":{"turn_trigger":%q}}}`+"\n", stamp, trigger)
}

func codexOutput(text string, stamp ...string) string {
	return fmt.Sprintf(`{"type":"response_item","timestamp":%q,"payload":{"type":"function_call_output","name":"automation_run","namespace":"agent","output":%q}}`+"\n", append(stamp, "2026-12-28T01:00:02Z")[0], text)
}

// Only the exact form of a scheduled conversation names its automation.
func TestCodexRunNamesOneAutomation(t *testing.T) {
	const meta, cron = `{"type":"session_meta","timestamp":"2026-12-28T01:00:00Z","payload":{"id":"c1"}}` + "\n", "automation_cron_scheduled"
	const early, late, named = "2026-12-28T01:00:01Z", "2026-12-29T01:00:00Z", "2026-12-28T01:00:02Z"
	id, foreign := codexOutput("Automation ID: "+target), codexOutput("Automation ID: 00000000-0000-0000-0000-000000000000")
	filler := strings.Repeat(`{"type":"response_item","payload":{"type":"message"}}`+"\n", 300)
	start := codexStart(cron, early)
	for _, x := range []struct{ name, log, by, doubt string }{
		{"scheduled", start + id, target, ""},
		{"scheduled, then used by the user", start + id + codexStart("composer", late), target, ""},
		{"user", codexStart("composer", early), "", ""},
		{"heartbeat in a conversation of the user", codexStart("composer", early) + codexStart("automation_heartbeat_scheduled", late) + codexOutput("x"), "", ""},
		{"no start", "", "?", "2026-12-28T01:00:00Z"},
		{"start without its kind", codexStart("", early) + id, "?", named},
		{"no start but a name", id, "?", "2026-12-28T01:00:02Z"},
		{"no name", start, "?", early},
		{"two names on two lines", start + id + foreign, "?", named},
		{"two names, far apart", start + id + filler + foreign, "?", named},
		{"names in a conversation of the user, the last one late", codexStart("composer", early) + id + codexOutput("Automation ID: 00000000-0000-0000-0000-000000000000", late), "?", late},
		{"times out of order", codexStart("composer", early) + codexOutput("Automation ID: "+target, late) + foreign, "?", late},
		{"starts out of order", codexStart(cron, late) + codexStart("", early), "?", late},
		{"output of an unknown kind", start + strings.Replace(id, `"function_call_output"`, "null", 1) + id, "?", named},
		{"a later start without its kind", start + id + filler + codexStart("", late), "?", late},
		{"the same automation twice", start + id + codexStart(cron, late) + codexOutput("Automation ID: "+target, late), "?", late},
		{"scheduled inside a conversation of the user", codexStart("composer", early) + codexStart(cron, late) + codexOutput("Automation ID: "+target, late), "?", late},
		{"a name in a conversation of the user", codexStart("composer", early) + id, "?", "2026-12-28T01:00:02Z"},
		{"second output without a name", start + id + codexOutput("x"), "?", named},
	} {
		a, by, doubt, err := CodexRun(strings.NewReader(meta + x.log))
		want, _ := time.Parse(time.RFC3339, x.doubt)
		if err != nil || by != x.by || !doubt.Equal(want) || a.At.Format(time.RFC3339) != "2026-12-28T01:00:00Z" {
			t.Errorf("%s: %q %v %+v %v", x.name, by, doubt, a, err)
		}
	}
	if _, _, _, err := CodexRun(strings.NewReader(meta + start + codexOutput("x", "0001-01-01T00:00:00Z"))); err == nil {
		t.Fatal("an output without its time")
	}
	if _, _, _, err := CodexRun(strings.NewReader(meta + codexStart(cron, "0001-01-01T00:00:00Z") + id)); err == nil {
		t.Fatal("a start without its time")
	}
}

func TestSettle(t *testing.T) {
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	part := func(task string, from, to int) Session {
		return Session{Actual: Actual{Task: task, At: at.Add(time.Duration(from) * time.Minute)}, End: at.Add(time.Duration(to) * time.Minute)}
	}
	all := []Session{part(CodexTask, 0, 5), part(CodexTask, 10, 15), part("", 12, 40), part("", 50, 55), part(CodexTask, 60, 65), part("", 70, 80), part(CodexTask, 75, 85), part(CodexTask, 78, 90)}
	Settle(all, []Work{{"P1", at.Add(time.Minute)}, {"P2", at.Add(13 * time.Minute)}, {"P3", at.Add(52 * time.Minute)}, {"P4", at.Add(2 * time.Hour)}, {"P5", at.Add(76 * time.Minute)}, {"P6", at.Add(82 * time.Minute)}})
	if all[0].Outcome != Go || all[0].Item != "P1" {
		t.Fatal("the only conversation at that time")
	}
	for _, s := range all[1:] {
		if s.Outcome != "" {
			t.Fatalf("neither a shared time nor silence shows an outcome: %+v", s)
		}
	}
}

func said(kind string, at time.Time) Verdict {
	v := Verdict{Task: one, Verdict: kind, Launch: kind == Go || kind == Unknown}
	if kind == Wait {
		until := at.Add(20 * time.Minute)
		v.Until, v.Recheck = &until, &until
	}
	return v
}

// shadow makes runs with a right prediction each. The last one is just before now.
func shadow(gos, waits int, every time.Duration) (records []Record, runs []Actual, now time.Time) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range gos + waits {
		kind := Go
		if i >= gos {
			kind = Wait
		}
		records = append(records, Record{At: at, Verdicts: []Verdict{said(kind, at)}})
		runs = append(runs, Actual{Task: one, Session: fmt.Sprint(i), Outcome: kind, At: at.Add(10 * time.Second)})
		now = at.Add(time.Minute)
		at = at.Add(every)
	}
	return
}

func judge(records []Record, runs []Actual, now time.Time, unreadable int) Compared {
	good, h := Examine(records, 0, []string{one}, now)
	return Compare(Evidence{Tasks: []string{one}, Records: good, Health: h, Runs: runs, Unreadable: map[string]int{one: unreadable}, Now: now})[0]
}

func TestCompare(t *testing.T) {
	type world struct {
		p   []Record
		a   []Actual
		now time.Time
		bad int
	}
	set := func(w *world, i int, kind string) { w.p[i].Verdicts[0] = said(kind, w.p[i].At) }
	for _, x := range []struct {
		name   string
		pass   bool
		open   string // The only thing that is open.
		change func(*world)
	}{
		{"all met", true, "", func(w *world) {}},
		{"5% unknown", true, "", func(w *world) {
			for i := range 5 {
				set(w, 50+i, Unknown)
			}
		}},
		{"6% unknown", false, "不明が5%超", func(w *world) {
			for i := range 6 {
				set(w, 50+i, Unknown)
			}
		}},
		{"39 with work", false, "実GO 39/40件", func(w *world) { w.p, w.a = w.p[1:], w.a[1:] }},
		{"missed work", false, "見逃し1件", func(w *world) { set(w, 3, Wait) }},
		{"hold instead of work", false, "見逃し1件", func(w *world) { set(w, 3, Hold) }},
		{"work withheld from the second schedule", false, "起動見送り1件", func(w *world) {
			w.p[3].Verdicts[0].Launch, w.p[3].Verdicts[0].Reason = false, "second_needs_two"
		}},
		{"waits said to be work", false, "待機検出が8割未満", func(w *world) {
			for i := range 13 {
				set(w, 50+i, Go)
			}
		}},
		{"one run without a prediction", false, "予測のない回1件", func(w *world) { w.p = append(w.p[:50:50], w.p[51:]...) }},
		{"prediction too old", false, "予測のない回1件", func(w *world) { w.a[50].At = w.a[50].At.Add(3 * time.Minute) }},
		{"wait ended before the run", false, "予測のない回1件", func(w *world) {
			end := w.p[50].At.Add(5 * time.Second)
			w.p[50].Verdicts[0].Until, w.p[50].Verdicts[0].Recheck = &end, &end
		}},
		{"one prediction for two runs", false, "予測のない回1件", func(w *world) {
			extra := w.a[50]
			extra.Session, extra.At = "extra", extra.At.Add(time.Second)
			w.a = append(w.a, extra)
		}},
		{"outcome not shown", false, "結果の分からない回1件", func(w *world) { w.a[70].Outcome = "" }},
		{"still running", true, "", func(w *world) {
			w.a = append(w.a, Actual{Task: one, Session: "now", Running: true, At: w.now})
		}},
		{"same conversation twice", false, "重複した実績1件", func(w *world) { w.a = append(w.a, w.a[60]) }},
		{"unreadable run", false, "読めない実績1件", func(w *world) { w.bad = 1 }},
		{"no run for a day", false, "最後の照合から24時間", func(w *world) {
			w.now = w.now.Add(25 * time.Hour)
			at := w.now.Add(-time.Minute)
			w.p = append(w.p, Record{At: at, Verdicts: []Verdict{said(Go, at)}})
		}},
		{"check silent", false, "予測が1時間以上止まっている", func(w *world) { w.now = w.now.Add(2 * time.Hour) }},
		{"invalid prediction", false, "無効な予測1件", func(w *world) {
			at := w.p[50].At.Add(time.Minute)
			w.p = append(w.p, Record{At: at, Verdicts: []Verdict{{Task: one, Verdict: Wait}}})
		}},
		{"prediction from the future", false, "無効な予測1件", func(w *world) {
			at := w.now.Add(time.Hour)
			w.p = append(w.p, Record{At: at, Verdicts: []Verdict{said(Go, at)}})
		}},
		{"same prediction twice", false, "重複した予測1件", func(w *world) { w.p = append(w.p, w.p[60]) }},
	} {
		w := world{}
		w.p, w.a, w.now = shadow(40, 60, 2*time.Hour)
		x.change(&w)
		c := judge(w.p, w.a, w.now, w.bad)
		if c.Passed != x.pass {
			t.Fatalf("%s: %+v", x.name, c)
		}
		if !x.pass && !strings.Contains(strings.Join(c.Open, "\n"), x.open) {
			t.Fatalf("%s: %v", x.name, c.Open)
		}
	}
	if c := judge(shadowAll(40, 60, time.Hour)); c.Passed || c.Open[0] != "7日未満" {
		t.Fatalf("%+v", c)
	}
	if c := judge(nil, nil, time.Now(), 0); c.Passed {
		t.Fatal("no evidence")
	}
}

func shadowAll(gos, waits int, every time.Duration) ([]Record, []Actual, time.Time, int) {
	p, a, now := shadow(gos, waits, every)
	return p, a, now, 0
}

// The first review of Codex: 200 hours in steps of 5, 40 runs with work that
// were all held back, and one right wait.
func TestWithheldWorkNeverPasses(t *testing.T) {
	p, a, now := shadow(40, 1, 5*time.Hour)
	if c := judge(p, a, now, 0); !c.Passed {
		t.Fatalf("the same runs with launch must pass: %+v", c)
	}
	for i := range 40 {
		p[i].Verdicts[0].Launch, p[i].Verdicts[0].Reason = false, "second_needs_two"
	}
	if c := judge(p, a, now, 0); c.Passed || c.Withheld != 40 || c.Missed != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestRunWithoutTimeNeverPasses(t *testing.T) {
	records, runs, now := shadow(needGo, 60, 2*time.Hour)
	if c := judge(records, runs, now, 0); !c.Passed {
		t.Fatalf("%+v", c)
	}
	if c := judge(records, append(runs, Actual{Task: one, Session: "x", Outcome: Go}), now, 0); c.Passed || c.Unreadable != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestExamineFailedChecks(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var p []Record
	for i := range 3 {
		if _, h := Examine(p, 0, []string{one}, at.Add(time.Hour)); i > 0 && !h.Working {
			t.Fatalf("%d: %+v", i, h)
		}
		when := at.Add(time.Duration(i) * time.Minute)
		p = append(p, Record{At: when, Error: "unreadable", Verdicts: []Verdict{said(Unknown, when)}})
	}
	if _, h := Examine(p, 0, []string{one}, at.Add(time.Hour)); h.Working || h.Errors != 3 {
		t.Fatalf("%+v", h)
	}
	if _, h := Examine(p[:1], 1, []string{one}, at.Add(time.Hour)); h.Working {
		t.Fatal("unreadable line")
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
	if len(d.Days) != 2 || c.Runs != 4 || c.Work != 2 || c.Unknown != 1 || *c.WaitLeast != 0.25 || *c.WaitMost != 0.5 || c.Tokens != (Tokens{22, 44, 66, 88}) || !c.Changed {
		t.Fatalf("%+v", d.Days)
	}
	if x := d.Days[1]; x.PerWork != nil || x.Changed || x.Agent != "Codex" {
		t.Fatalf("%+v", x)
	}
	if g := d.Items; len(g) != 1 || g[0].Runs != 2 || g[0].Overlaps != 1 || g[0].Failed != 1 || g[0].Waited != 1 || g[0].Minutes != 120 {
		t.Fatalf("%+v", g)
	}
}
