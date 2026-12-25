package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The command the scheduler runs, with stand-ins for both AIs.
func TestTickLog(t *testing.T) {
	id, _, cases, folder := scheduledFixture(t)
	relayFixture(t, id, cases, folder)
	last := func() (row struct {
		Action, Why, Case, Error string
		Skipped                  []string
	}) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(folder, "tick.log"))
		check(t, err)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		check(t, json.Unmarshal([]byte(lines[len(lines)-1]), &row))
		return
	}
	relays := func() int {
		logs, _ := filepath.Glob(filepath.Join(cases, id, "relay", "*", "events.jsonl"))
		return len(logs)
	}
	tick := func() error { return run([]string{"autopilot", "tick", "--log"}, io.Discard) }

	putFile(t, filepath.Join(folder, "STOP"), "")
	if err := tick(); err != nil || last().Action != "none" || last().Why != "stop" || relays() != 0 {
		t.Fatal(err, last())
	}
	check(t, os.Remove(filepath.Join(folder, "STOP")))
	hold := filepath.Join(folder, "holds", id+".json")
	putFile(t, hold, "{}")
	if err := tick(); err != nil || last().Action != "none" || len(last().Skipped) != 1 || relays() != 0 {
		t.Fatal(err, last())
	}
	check(t, os.Remove(hold))
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "20261226-000000-aaaa")
	if tick() == nil || relays() != 0 {
		t.Fatal("nested")
	}
	check(t, os.Unsetenv("AI_ORG_AUTOPILOT_RUN"))
	if err := tick(); err != nil || last().Action != "ran" || last().Why != "done" || last().Case != id || relays() != 1 {
		t.Fatal(err, last())
	}
	if _, err := os.Stat(filepath.Join(folder, "LOCK")); err == nil {
		t.Fatal("LOCK left")
	}
	putFile(t, filepath.Join(folder, "schedule.json"), "broken")
	if err := tick(); err == nil || last().Action != "error" || last().Error == "" || relays() != 1 {
		t.Fatal(err, last())
	}
}

// Nothing but the process holding the reservation starts a relay, even one that
// copies its environment and arguments.
func TestRelayRunRefused(t *testing.T) {
	id, other, cases, folder := scheduledFixture(t)
	const name = "20261226-000000-aaaa"
	exe, err := os.Executable()
	check(t, err)
	t.Setenv("AI_ORG_TEST_AI", t.TempDir())
	t.Setenv("AI_ORG_CONFIG", "")
	t.Setenv("AI_ORG_RELAY_CLAUDE", exe)
	t.Setenv("AI_ORG_RELAY_CODEX", exe)
	result := filepath.Join(folder, "results", name+".json")
	check(t, os.MkdirAll(filepath.Dir(result), 0700))
	const reserved, wrong = "予約からだけ", "予約と違います"
	for _, x := range []struct {
		env, lock, id, result, want string
		pid                         int
	}{
		{name, "", id, result, reserved, 0},
		{"", name, id, result, reserved, os.Getpid()},
		{name, "20261226-000000-bbbb", id, result, reserved, os.Getpid()},
		{name, name, id, result, reserved, os.Getppid()},
		{name, name, other, result, wrong, os.Getpid()},
		{name, name, id, result + "x", wrong, os.Getpid()},
		{name, name, id, result, "引数が不正", os.Getpid()}, // Accepted, and then without a task.
	} {
		lock := filepath.Join(folder, "LOCK")
		os.Remove(lock)
		if x.lock != "" {
			putFile(t, lock, `{"run_id":"`+x.lock+`","pid":`+strconv.Itoa(x.pid)+`,"case":"`+id+`"}`)
		}
		c := exec.Command(exe, "relay", "run", "--case", x.id, "--project", cases, "--result-file", x.result)
		c.Env = append(os.Environ(), "AI_ORG_AUTOPILOT_RUN="+x.env)
		if out, err := c.CombinedOutput(); err == nil || !strings.Contains(string(out), x.want) {
			t.Error(x, err, string(out))
		}
	}
}
