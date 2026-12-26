package main

import (
	"ai-org/native/extensions/autopilot"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUsageGate(t *testing.T) {
	_, _, cases, folder := scheduledFixture(t)
	t.Setenv("CODEX_HOME", t.TempDir()) // No record can be read.
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "")
	r, e := os.OpenRoot(folder)
	check(t, e)
	defer r.Close()
	files := func() string {
		var all strings.Builder
		for _, dir := range []string{folder, cases} {
			check(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, e error) error {
				if e != nil || d.IsDir() {
					return e
				}
				b, e := os.ReadFile(p)
				all.WriteString(p + "\n" + string(b) + "\n")
				return e
			}))
		}
		return all.String()
	}
	runs := 0
	tick := func() (autopilot.Decision, error) {
		return simulateTick(t.Context(), r, cases, func(string, string, int) bool { return true }, func(context.Context, string, string, int) error { runs++; return nil })
	}
	set := func(agent string, used string, reset time.Time) error {
		return autopilotCommand([]string{"usage", "set", "--agent", agent, "--window", "5h", "--used", used, "--resets-at", reset.Format(time.RFC3339)}, io.Discard)
	}
	reset := time.Now().Add(time.Hour).Truncate(time.Second)
	check(t, set("claude-code", "95", reset))
	before := files()
	d, e := tick()
	if e != nil || d.Action != "none" || d.Why != "usage" || d.Until != reset.Format(time.RFC3339) || d.Case != "" || runs != 0 {
		t.Fatal(d, e, runs)
	}
	var out bytes.Buffer
	check(t, dryRunQueueCommand(r, cases, nil, &out))
	if !autopilot.ValidPreview(out.Bytes()) || !strings.Contains(out.String(), `"why":"usage"`) {
		t.Fatal(out.String())
	}
	if files() != before {
		t.Fatal("waiting changed a file")
	}

	// A stop comes first, and a leftover run is settled without any usage left.
	stop, lock := filepath.Join(folder, "STOP"), filepath.Join(folder, "LOCK")
	putFile(t, stop, "{}")
	if d, e = tick(); e != nil || d.Why != "stop" {
		t.Fatal(d, e)
	}
	check(t, os.Remove(stop))
	id := ""
	var schedule struct{ Entries []struct{ Case string } }
	raw, e := os.ReadFile(filepath.Join(folder, "schedule.json"))
	check(t, e)
	check(t, json.Unmarshal(raw, &schedule))
	id = schedule.Entries[0].Case
	putFile(t, lock, `{"pid":0,"started":1,"run_id":"r1","case":"`+id+`","day":"2026-01-02"}`)
	if d, e = tick(); e != nil || d.Action != "recovered" || runs != 0 {
		t.Fatal(d, e, runs)
	}
	check(t, os.Remove(filepath.Join(folder, "holds", id+".json")))

	// A damaged record is an error of its own and starts nothing.
	agents := filepath.Join(folder, "agents.json")
	good, e := os.ReadFile(agents)
	check(t, e)
	check(t, os.WriteFile(agents, []byte("{"), 0600))
	if d, e = tick(); e == nil || d.Why != "" || runs != 0 || !strings.Contains(e.Error(), "agents.json") {
		t.Fatal(d, e, runs)
	}

	// After the reset the next turn starts by itself.
	past := bytes.ReplaceAll(good, []byte(reset.Format(time.RFC3339)), []byte(time.Now().Add(-time.Minute).Format(time.RFC3339)))
	var c map[string]any
	check(t, json.Unmarshal(past, &c))
	c["usage"].([]any)[0].(map[string]any)["read_at"] = time.Now().Add(-time.Hour).Format(time.RFC3339)
	past, e = json.Marshal(c)
	check(t, e)
	check(t, os.WriteFile(agents, past, 0600))
	if d, e = tick(); e != nil || d.Action != "ran" || runs != 1 {
		t.Fatal(d, e, runs)
	}

	// The log of the Codex CLI is read at that moment.
	home := os.Getenv("CODEX_HOME")
	stamp := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339Nano) }
	putFile(t, filepath.Join(home, "auth.json"), "{}")
	old := time.Now().Add(-time.Hour)
	check(t, os.Chtimes(filepath.Join(home, "auth.json"), old, old))
	putFile(t, filepath.Join(home, "sessions", "2026", "01", "02", "log.jsonl"), fmt.Sprintf(`{"type":"session_meta","payload":{"timestamp":%q}}`, stamp(-10*time.Minute))+"\n"+
		fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"window_minutes":10080,"resets_at":%d},"secondary":null}}}`, stamp(-time.Minute), reset.Unix())+"\n")
	if d, e = tick(); e != nil || d.Why != "usage" || d.Until != reset.Format(time.RFC3339) || runs != 1 {
		t.Fatal(d, e, runs)
	}

	for _, bad := range [][]string{{"gemini", "5"}, {"codex", "101"}, {"codex", "x"}} {
		if set(bad[0], bad[1], reset) == nil {
			t.Fatal(bad)
		}
	}
	if set("codex", "5", time.Now().Add(-time.Hour)) == nil {
		t.Fatal("past reset")
	}
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "run")
	if set("codex", "5", reset) == nil {
		t.Fatal("changed from inside a run")
	}
}
